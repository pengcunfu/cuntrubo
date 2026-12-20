//go:build !windows && !linux

package main

import "errors"

// setAutoLaunch 其它平台暂不支持自动写入开机自启动项。
func setAutoLaunch(enabled, silent bool) error {
	return errors.New("当前平台不支持开机自启动")
}
