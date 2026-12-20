//go:build !windows && !linux

package main

// openInFileManager 其它平台未实现。
func openInFileManager(dir string) error { return nil }
