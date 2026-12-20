//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// autostartFile 返回 XDG 自启动 .desktop 文件路径（~/.config/autostart/cuntrubo.desktop）。
func autostartFile() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", "cuntrubo.desktop"), nil
}

// setAutoLaunch 开关开机自启动（写入/删除 XDG autostart 条目）。
// silent 为真时在 Exec 后附加 --silent，使开机启动时静默进入托盘。
func setAutoLaunch(enabled, silent bool) error {
	path, err := autostartFile()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("移除开机自启动失败: %w", err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	exec := `"` + strings.ReplaceAll(exe, `"`, `\"`) + `"`
	if silent {
		exec += " --silent"
	}
	content := "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=cuntrubo\n" +
		"Comment=cuntrubo proxy client\n" +
		"Exec=" + exec + "\n" +
		"Terminal=false\n" +
		"X-GNOME-Autostart-enabled=true\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("写入开机自启动失败: %w", err)
	}
	return nil
}
