//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func startServiceProcess(command *exec.Cmd) (func(), error) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return func() {}, command.Start()
}

func requestGracefulStop(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}
