//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// pidAlive 在 Unix 上通过 signal 0 探测进程是否存在。
func pidAlive(p *os.Process) bool {
	err := p.Signal(syscall.Signal(0))
	return err == nil
}

func setDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// terminateProcess 在 Unix 上发送 SIGTERM。
func terminateProcess(p *os.Process) {
	_ = p.Signal(syscall.SIGTERM)
}
