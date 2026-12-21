//go:build windows

package gitproxy

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// prepareCmd 隐藏 git 子进程的控制台窗口，避免 GUI 程序切换 Git 代理时闪出黑窗。
func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
}
