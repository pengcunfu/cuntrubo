//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"strings"
)

const regPath = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// setSystemProxy 通过注册表设置 Windows 系统代理，并广播设置变更。
func setSystemProxy(addr string) error {
	cmds := [][]string{
		{"add", regPath, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "1", "/f"},
		{"add", regPath, "/v", "ProxyServer", "/t", "REG_SZ", "/d", addr, "/f"},
		// 绕过本地地址，避免本机服务被代理
		{"add", regPath, "/v", "ProxyOverride", "/t", "REG_SZ", "/d", "localhost;127.*;10.*;172.16.*;172.17.*;172.18.*;172.19.*;172.20.*;172.21.*;172.22.*;172.23.*;172.24.*;172.25.*;172.26.*;172.27.*;172.28.*;172.29.*;172.30.*;172.31.*;192.168.*;<local>", "/f"},
	}
	for _, args := range cmds {
		if out, err := exec.Command("reg", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("reg %s 失败: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	notifyInetSettingsChanged()
	return nil
}

// clearSystemProxy 关闭 Windows 系统代理。
func clearSystemProxy() error {
	if out, err := exec.Command("reg", "add", regPath, "/v", "ProxyEnable", "/t", "REG_DWORD", "/d", "0", "/f").CombinedOutput(); err != nil {
		return fmt.Errorf("关闭系统代理失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	notifyInetSettingsChanged()
	return nil
}

func notifyInetSettingsChanged() {
	// 通知 WinINet 设置已变更，使新设置立即生效（powershell 简短调用即可）
	_ = exec.Command("powershell", "-NoProfile", "-Command", `Add-Type -Namespace Win32 -Name NativeMethods -MemberDefinition '[DllImport("wininet.dll", SetLastError = true)] public static extern bool InternetSetOption(IntPtr hInternet, int dwOption, IntPtr lpBuffer, int dwBufferLength);'; [Win32.NativeMethods]::InternetSetOption([IntPtr]::Zero, 39, [IntPtr]::Zero, 0); [Win32.NativeMethods]::InternetSetOption([IntPtr]::Zero, 37, [IntPtr]::Zero, 0)`).Run()
}
