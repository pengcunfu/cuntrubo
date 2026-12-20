//go:build !windows && !linux

package main

// 其它平台不提供系统代理支持（仅 macOS 暂未实现）。
func setSystemProxy(addr string) error { return nil }
func clearSystemProxy() error         { return nil }
