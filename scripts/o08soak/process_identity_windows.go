//go:build windows

package main

import (
	"errors"
	"time"

	"golang.org/x/sys/windows"
)

func processStartedAt(pid int) (time.Time, error) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	wait, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		return time.Time{}, err
	}
	if wait != uint32(windows.WAIT_TIMEOUT) {
		return time.Time{}, errors.New("process has exited")
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return time.Time{}, err
	}
	return time.Unix(0, creation.Nanoseconds()).UTC(), nil
}
