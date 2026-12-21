//go:build windows

package main

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	// inetSettingsKey 是当前用户的 WinINet 代理设置注册表项。
	inetSettingsKey = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

	// proxyOverride 绕过本地与内网地址，避免本机服务被代理。
	proxyOverride = "localhost;127.*;10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;<local>"

	internetOptionSettingsChanged = 39
	internetOptionRefresh         = 37
)

// setSystemProxy 通过注册表设置 Windows 系统代理，并通知 WinINet 设置已变更。
// 直接操作注册表与调用 WinINet API，不启动子进程（避免 GUI 程序弹出黑窗口）。
func setSystemProxy(addr string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, inetSettingsKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开系统代理注册表项失败: %w", err)
	}
	defer k.Close()
	if err := k.SetDWordValue("ProxyEnable", 1); err != nil {
		return fmt.Errorf("启用系统代理失败: %w", err)
	}
	if err := k.SetStringValue("ProxyServer", addr); err != nil {
		return fmt.Errorf("写入代理地址失败: %w", err)
	}
	if err := k.SetStringValue("ProxyOverride", proxyOverride); err != nil {
		return fmt.Errorf("写入代理绕过列表失败: %w", err)
	}
	notifyInetSettingsChanged()
	return nil
}

// clearSystemProxy 关闭 Windows 系统代理。
func clearSystemProxy() error {
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsKey, registry.SET_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("打开系统代理注册表项失败: %w", err)
	}
	defer k.Close()
	if err := k.SetDWordValue("ProxyEnable", 0); err != nil {
		return fmt.Errorf("关闭系统代理失败: %w", err)
	}
	notifyInetSettingsChanged()
	return nil
}

var (
	wininetDLL             = windows.NewLazySystemDLL("wininet.dll")
	procInternetSetOptionW = wininetDLL.NewProc("InternetSetOptionW")
)

// notifyInetSettingsChanged 通知 WinINet 设置已变更，使新设置立即生效。
func notifyInetSettingsChanged() {
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionSettingsChanged, 0, 0)
	_, _, _ = procInternetSetOptionW.Call(0, internetOptionRefresh, 0, 0)
}
