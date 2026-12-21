//go:build linux

package main

import (
	"os/exec"
	"path/filepath"
)

// openInFileManager 在 Linux 上用 xdg-open 打开目录。
func openInFileManager(dir string) error {
	return exec.Command("xdg-open", dir).Start()
}

// revealInFileManager 在 Linux 上用 xdg-open 打开文件所在目录。
func revealInFileManager(path string) error {
	return exec.Command("xdg-open", filepath.Dir(path)).Start()
}
