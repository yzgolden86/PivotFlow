//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func startBackgroundCommand(command *exec.Cmd) error {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return command.Start()
}

func processJobMembership(pid int) (*bool, error) {
	return nil, nil
}
