//go:build windows

package main

import (
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestO08ProcessIdentityRejectsExitedProcessWithOpenHandle(t *testing.T) {
	command := exec.Command(os.Args[0], "-test.run=^TestO08BackgroundProcessHelper$")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(command.Process.Pid))
	if err != nil {
		_ = command.Process.Kill()
		_ = command.Wait()
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	if started, err := processStartedAt(command.Process.Pid); err == nil {
		t.Fatalf("exited process still supplied a live identity: %v", started)
	}
}
