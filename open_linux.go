//go:build linux

package main

import "os/exec"

// openInFileManager 在 Linux 上用 xdg-open 打开目录。
func openInFileManager(dir string) error {
	return exec.Command("xdg-open", dir).Start()
}
