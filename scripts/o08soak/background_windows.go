//go:build windows

package main

import (
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func startBackgroundCommand(command *exec.Cmd) error {
	command.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_BREAKAWAY_FROM_JOB | windows.CREATE_NEW_CONSOLE,
		HideWindow:    true,
	}
	return command.Start()
}

func processJobMembership(pid int) (*bool, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return nil, err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	var inJob int32
	query := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
	if ok, _, err := query.Call(uintptr(handle), 0, uintptr(unsafe.Pointer(&inJob))); ok == 0 {
		return nil, err
	}
	return new(inJob != 0), nil
}
