//go:build windows

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestO08BackgroundProcessHelper(t *testing.T) {
	path := os.Getenv("O08_BACKGROUND_TEST_HEARTBEAT")
	switch os.Getenv("O08_BACKGROUND_TEST_ROLE") {
	case "console-parent":
		for _, role := range []string{"console-control", "console-child"} {
			command := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
			command.Env = append(os.Environ(), "O08_BACKGROUND_TEST_ROLE="+role)
			command.Stdout, command.Stderr = os.Stdout, os.Stderr
			if role == "console-control" {
				configureChildProcess(command)
				if err := command.Run(); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if err := startBackgroundCommand(command); err != nil {
				t.Fatal(err)
			}
			if err := command.Wait(); err != nil {
				t.Fatal(err)
			}
		}
	case "console-control", "console-child":
		var processes [32]uint32
		list := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")
		count, _, err := list.Call(uintptr(unsafe.Pointer(&processes[0])), uintptr(len(processes)))
		if count == 0 || count > uintptr(len(processes)) {
			t.Fatalf("read console process list: count=%d err=%v", count, err)
		}
		shared := false
		for _, processID := range processes[:count] {
			if processID == uint32(os.Getppid()) {
				shared = true
			}
		}
		if shared != (os.Getenv("O08_BACKGROUND_TEST_ROLE") == "console-control") {
			t.Fatalf("launcher console shared=%t parent=%d processes=%v", shared, os.Getppid(), processes[:count])
		}
	case "child":
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			_ = os.WriteFile(path, []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0600)
			time.Sleep(50 * time.Millisecond)
		}
		os.Exit(0)
	case "service-owner":
		command := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
		command.Env = append(os.Environ(), "O08_BACKGROUND_TEST_ROLE=child")
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		service, err := startManagedService(command, os.Stdout, os.Stderr)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+".pid", []byte(strconv.Itoa(service.pid)), 0600); err != nil {
			t.Fatal(err)
		}
		<-service.done
	case "parent":
		command := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
		command.Env = append(os.Environ(), "O08_BACKGROUND_TEST_ROLE=child")
		command.Stdout, command.Stderr = io.Discard, io.Discard
		if err := startBackgroundCommand(command); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		_ = os.WriteFile(path+".pid", []byte(strconv.Itoa(command.Process.Pid)), 0600)
		_ = command.Wait()
		os.Exit(0)
	}
}

func TestO08ServiceExitsOnAbruptRunnerTermination(test *testing.T) {
	path := filepath.Join(test.TempDir(), "heartbeat")
	owner := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
	owner.Env = append(os.Environ(), "O08_BACKGROUND_TEST_ROLE=service-owner", "O08_BACKGROUND_TEST_HEARTBEAT="+path)
	owner.Stdout, owner.Stderr = os.Stdout, os.Stderr
	if err := owner.Start(); err != nil {
		test.Fatal(err)
	}
	defer func() {
		if owner.ProcessState == nil {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	}()
	var childPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		payload, _ := os.ReadFile(path + ".pid")
		childPID, _ = strconv.Atoi(string(payload))
		if _, err := os.Stat(path); err == nil && childPID > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if childPID == 0 {
		test.Fatal("no managed child")
	}
	child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(childPID))
	if err != nil {
		test.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(child) }()
	defer func() { _ = windows.TerminateProcess(child, 1) }()
	if result, err := windows.WaitForSingleObject(child, 0); err != nil || result != uint32(windows.WAIT_TIMEOUT) {
		test.Fatalf("child not running: wait=%d err=%v", result, err)
	}
	if err := owner.Process.Kill(); err != nil {
		test.Fatal(err)
	}
	_ = owner.Wait()
	if result, err := windows.WaitForSingleObject(child, 3000); err != nil || result != windows.WAIT_OBJECT_0 {
		test.Fatalf("service survived forced runner exit: wait=%d err=%v", result, err)
	}
}

func TestO08BackgroundOwnsSeparateConsole(t *testing.T) {
	command := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
	command.Env = append(os.Environ(), "O08_BACKGROUND_TEST_ROLE=console-parent")
	configureChildProcess(command)
	command.SysProcAttr.CreationFlags = windows.CREATE_NEW_CONSOLE
	command.SysProcAttr.HideWindow = true
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("console isolation: %v\n%s", err, output)
	}
}

func TestO08BackgroundSurvivesLauncherJobTermination(t *testing.T) {
	path := filepath.Join(t.TempDir(), "heartbeat")
	command := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
	command.Env = append(os.Environ(), "O08_BACKGROUND_TEST_ROLE=parent", "O08_BACKGROUND_TEST_HEARTBEAT="+path)
	command.Stdout, command.Stderr = io.Discard, io.Discard
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(job) }()
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		t.Fatal(err)
	}
	configureChildProcess(command)
	command.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	parent, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, uint32(command.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(parent) }()
	if err := windows.AssignProcessToJobObject(job, parent); err != nil {
		t.Fatal(err)
	}
	resume := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")
	if status, _, _ := resume.Call(uintptr(parent)); status != 0 {
		t.Fatalf("resume parent: %v", windows.NTStatus(status))
	}
	deadline := time.Now().Add(5 * time.Second)
	var childPID int
	for time.Now().Before(deadline) {
		payload, _ := os.ReadFile(path + ".pid")
		childPID, _ = strconv.Atoi(string(payload))
		if childPID > 0 {
			if _, err := os.Stat(path); err == nil {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if childPID == 0 {
		t.Fatal("background child did not start")
	}
	defer func() {
		if child, err := os.FindProcess(childPID); err == nil {
			_ = child.Kill()
		}
	}()
	if err := windows.TerminateJobObject(job, 1); err != nil {
		t.Fatal(err)
	}
	terminatedAt := time.Now()
	for time.Now().Before(terminatedAt.Add(3 * time.Second)) {
		payload, _ := os.ReadFile(path)
		heartbeat, _ := time.Parse(time.RFC3339Nano, string(payload))
		if heartbeat.After(terminatedAt.Add(100 * time.Millisecond)) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("background heartbeat stopped when the launcher's kill-on-close job terminated")
}
