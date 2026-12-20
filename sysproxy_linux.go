//go:build linux

package main

import (
	"fmt"
	"os/exec"
	"strings"
)

// setSystemProxy 在 Linux 桌面环境（GNOME/KDE 等遵循 gsettings 的环境）设置系统代理。
func setSystemProxy(addr string) error {
	host, port := splitAddr(addr)
	if host == "" {
		host = "127.0.0.1"
	}
	if err := gsettings("set", "org.gnome.system.proxy", "mode", "manual"); err != nil {
		return err
	}
	if err := gsettings("set", "org.gnome.system.proxy.http", "host", host); err != nil {
		return err
	}
	if err := gsettings("set", "org.gnome.system.proxy.http", "port", port); err != nil {
		return err
	}
	if err := gsettings("set", "org.gnome.system.proxy.https", "host", host); err != nil {
		return err
	}
	if err := gsettings("set", "org.gnome.system.proxy.https", "port", port); err != nil {
		return err
	}
	_ = gsettings("set", "org.gnome.system.proxy", "ignore-hosts", "['localhost', '127.0.0.0/8', '10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16']")
	_ = gsettings("set", "org.gnome.system.proxy", "mode", "manual")
	return nil
}

// clearSystemProxy 在 Linux 上恢复为无代理。
func clearSystemProxy() error {
	return gsettings("set", "org.gnome.system.proxy", "mode", "none")
}

func gsettings(args ...string) error {
	if _, err := exec.LookPath("gsettings"); err != nil {
		return fmt.Errorf("未找到 gsettings，当前桌面环境不支持自动设置系统代理")
	}
	out, err := exec.Command("gsettings", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("gsettings %s 失败: %v (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func splitAddr(addr string) (string, string) {
	i := strings.LastIndex(addr, ":")
	if i < 0 {
		return addr, ""
	}
	return addr[:i], addr[i+1:]
}
