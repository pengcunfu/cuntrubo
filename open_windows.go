//go:build windows

package main

import (
	"os/exec"
	"path/filepath"
)

// openInFileManager 在 Windows 资源管理器中打开目录。
func openInFileManager(dir string) error {
	return exec.Command("explorer", dir).Start()
}

// revealInFileManager 在 Windows 资源管理器中打开文件所在目录并选中该文件。
func revealInFileManager(path string) error {
	return exec.Command("explorer", "/select,", filepath.Clean(path)).Start()
}
