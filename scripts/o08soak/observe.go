package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func observeProcess(pid int) processObservation {
	if pid <= 0 {
		return processObservation{Unavailable: "service_pid_unavailable"}
	}
	if runtime.GOOS == "windows" {
		return observeProcessWindows(pid)
	}
	observation := processObservation{Unavailable: "process_memory_sampler_unavailable_on_" + runtime.GOOS}
	if runtime.GOOS == "linux" {
		observation = observeProcessLinux(pid)
	}
	if started, err := processStartedAt(pid); err == nil {
		observation.StartTime = &started
	}
	return observation
}

func observeProcessWindows(pid int) processObservation {
	script := `$ErrorActionPreference='Stop'
$p = Get-Process -Id ([int]$env:O08_PID)
[Console]::Out.WriteLine(('{0}|{1}|{2}' -f $p.WorkingSet64, $p.PrivateMemorySize64, $p.StartTime.ToUniversalTime().ToString('o')))`
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	command.Env = append(os.Environ(), "O08_PID="+strconv.Itoa(pid))
	output, err := command.Output()
	if err != nil {
		return processObservation{Unavailable: "windows_process_query_failed: " + commandError(err)}
	}
	parts := strings.Split(strings.TrimSpace(string(output)), "|")
	if len(parts) != 3 {
		return processObservation{Unavailable: "windows_process_query_malformed"}
	}
	workingSet, errWorkingSet := strconv.ParseUint(parts[0], 10, 64)
	private, errPrivate := strconv.ParseUint(parts[1], 10, 64)
	startTime, errStart := time.Parse(time.RFC3339Nano, parts[2])
	if errWorkingSet != nil || errPrivate != nil || errStart != nil {
		return processObservation{Unavailable: "windows_process_query_value_invalid"}
	}
	return processObservation{WorkingSetBytes: &workingSet, PrivateBytes: &private, StartTime: &startTime}
}

func observeProcessLinux(pid int) processObservation {
	status, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return processObservation{Unavailable: "proc_status_unavailable: " + commandError(err)}
	}
	var workingSet uint64
	found := false
	for _, line := range strings.Split(string(status), "\n") {
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kilobytes, parseErr := strconv.ParseUint(fields[1], 10, 64)
		if parseErr == nil {
			workingSet = kilobytes * 1024
			found = true
		}
	}
	if !found {
		return processObservation{Unavailable: "proc_vmrss_unavailable"}
	}
	return processObservation{WorkingSetBytes: &workingSet}
}

func observeVolume(path string) volumeObservation {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return volumeObservation{Available: false, Error: "absolute_path_unavailable"}
	}
	if runtime.GOOS == "windows" {
		volume := filepath.VolumeName(absolute)
		if volume == "" {
			return volumeObservation{Available: false, Error: "windows_volume_unavailable"}
		}
		volume += `\`
		script := `$ErrorActionPreference='Stop'
$d = [IO.DriveInfo]::new($env:O08_VOLUME)
[Console]::Out.WriteLine($d.AvailableFreeSpace)`
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		command := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
		command.Env = append(os.Environ(), "O08_VOLUME="+volume)
		output, queryErr := command.Output()
		if queryErr != nil {
			return volumeObservation{Available: false, Error: "windows_volume_query_failed: " + commandError(queryErr)}
		}
		free, parseErr := strconv.ParseInt(strings.TrimSpace(string(output)), 10, 64)
		if parseErr != nil {
			return volumeObservation{Available: false, Error: "windows_volume_value_invalid"}
		}
		return volumeObservation{Available: true, FreeBytes: &free, Source: "windows_driveinfo_available_free_space"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "df", "-Pk", absolute)
	output, queryErr := command.Output()
	if queryErr != nil {
		return volumeObservation{Available: false, Error: "df_query_failed: " + commandError(queryErr)}
	}
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 4 || fields[0] == "Filesystem" {
			continue
		}
		kilobytes, parseErr := strconv.ParseInt(fields[3], 10, 64)
		if parseErr != nil {
			continue
		}
		free := kilobytes * 1024
		return volumeObservation{Available: true, FreeBytes: &free, Source: "df_available_kbytes"}
	}
	return volumeObservation{Available: false, Error: "df_value_unavailable"}
}

func commandError(err error) string {
	if err == nil {
		return ""
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		text := strings.TrimSpace(string(exit.Stderr))
		if text == "" {
			return fmt.Sprintf("exit_%d", exit.ExitCode())
		}
		return fmt.Sprintf("exit_%d: %s", exit.ExitCode(), truncate(text, 300))
	}
	return truncate(err.Error(), 300)
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
