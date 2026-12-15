//go:build windows

package main

import (
	"errors"
	"io"
	"os/exec"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestProcessTreeKillTerminatesDescendants(t *testing.T) {
	command := exec.Command("cmd.exe", "/c", "ping", "-n", "30", "127.0.0.1")
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	tree, err := startCommandTree(command)
	if err != nil {
		t.Fatal(err)
	}
	finished := false
	t.Cleanup(func() {
		if !finished {
			_ = tree.kill()
			_ = command.Wait()
			_ = tree.close()
		}
	})

	childPID := waitForChildProcess(command.Process.Pid, 5*time.Second)
	if childPID == 0 {
		t.Fatal("ping.exe child process was not observed")
	}
	if err := tree.kill(); err != nil {
		t.Fatal(err)
	}
	var exitError *exec.ExitError
	if err := command.Wait(); err != nil && !errors.As(err, &exitError) {
		t.Fatalf("wait for terminated command: %v", err)
	}
	finished = true
	defer func() { _ = tree.close() }()

	deadline := time.Now().Add(5 * time.Second)
	for processAlive(childPID) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if processAlive(childPID) {
		t.Fatalf("descendant process %d survived job termination", childPID)
	}
}

func waitForChildProcess(parentPID int, timeout time.Duration) uint32 {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if childPID := childProcessID(uint32(parentPID)); childPID != 0 {
			return childPID
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 0
}

func childProcessID(parentPID uint32) uint32 {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = windows.CloseHandle(snapshot) }()
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		return 0
	}
	for {
		if entry.ParentProcessID == parentPID {
			return entry.ProcessID
		}
		if err := windows.Process32Next(snapshot, &entry); err != nil {
			return 0
		}
	}
}

func processAlive(pid uint32) bool {
	handle, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	status, err := windows.WaitForSingleObject(handle, 0)
	return err == nil && status == uint32(windows.WAIT_TIMEOUT)
}
