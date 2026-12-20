//go:build windows

package main

import "os/exec"

// openInFileManager 在 Windows 资源管理器中打开目录。
func openInFileManager(dir string) error {
	return exec.Command("explorer", dir).Start()
}
