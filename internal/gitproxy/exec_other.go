//go:build !windows

package gitproxy

import "os/exec"

// prepareCmd 非 Windows 平台无需额外处理。
func prepareCmd(*exec.Cmd) {}
