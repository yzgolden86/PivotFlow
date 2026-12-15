//go:build !windows

package main

import (
	"os"
	"os/exec"
)

type processTree struct {
	pid int
}

func startCommandTree(command *exec.Cmd) (*processTree, error) {
	if err := command.Start(); err != nil {
		return nil, err
	}
	return &processTree{pid: command.Process.Pid}, nil
}

func (p *processTree) kill() error {
	if p == nil || p.pid <= 0 {
		return nil
	}
	process, err := os.FindProcess(p.pid)
	if err != nil {
		return err
	}
	return process.Kill()
}

func (p *processTree) close() error {
	return nil
}
