//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows/registry"
)

const (
	autostartRunKey    = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartValueName = "cuntrubo"
)

// setAutoLaunch 开关开机自启动（写入/删除 HKCU Run 项，指向当前可执行文件）。
// silent 为真时在命令行后附加 --silent，使开机启动时静默进入托盘。
func setAutoLaunch(enabled, silent bool) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开自启动注册表项失败: %w", err)
	}
	defer k.Close()
	if !enabled {
		if err := k.DeleteValue(autostartValueName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return fmt.Errorf("移除开机自启动失败: %w", err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取程序路径失败: %w", err)
	}
	cmd := `"` + exe + `"`
	if silent {
		cmd += " --silent"
	}
	if err := k.SetStringValue(autostartValueName, cmd); err != nil {
		return fmt.Errorf("设置开机自启动失败: %w", err)
	}
	return nil
}
