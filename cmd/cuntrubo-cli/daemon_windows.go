//go:build windows

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// pidAlive 在 Windows 上通过查询进程句柄判断是否存活。
func pidAlive(p *os.Process) bool {
	const processQueryLimitedInformation = 0x1000
	h, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(p.Pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

func setDetach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008, // DETACHED_PROCESS
		HideWindow:    true,
	}
}

// terminateProcess 在 Windows 上无优雅信号，直接结束进程。
func terminateProcess(p *os.Process) {
	_ = p.Kill()
}
