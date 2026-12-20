//go:build windows

package tray

import _ "embed"

// Windows 托盘图标使用多尺寸 ICO（16~256px）。
//
//go:embed icons/icon-on.ico
var iconOn []byte

//go:embed icons/icon-off.ico
var iconOff []byte
