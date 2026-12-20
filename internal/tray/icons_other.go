//go:build !windows

package tray

import _ "embed"

// 非 Windows 平台使用 PNG（Linux StatusNotifierItem / macOS）。
//
//go:embed icons/icon-on.png
var iconOn []byte

//go:embed icons/icon-off.png
var iconOff []byte
