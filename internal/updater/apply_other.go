//go:build !windows

package updater

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// InstallOptions 描述一次自更新安装。
type InstallOptions struct {
	NewExe     string // 已下载并通过校验的新可执行文件
	DataDir    string // 数据目录（Windows 助手写日志 / 就绪标记）
	Version    string // 目标版本
	SHA256     string // 目标文件 SHA-256
	StartProxy bool   // 安装后以 --start-proxy 启动（恢复升级前的代理状态）
	NoStart    bool   // 仅替换文件，不启动新程序（CLI 自更新）
}

// IsApplyHelper 判断命令行参数是否请求以更新助手模式运行。
func IsApplyHelper(args []string) bool {
	for _, a := range args {
		if a == "--apply-update" {
			return true
		}
	}
	return false
}

// RunApplyHelper 非 Windows 平台不使用助手进程。
func RunApplyHelper(args []string) int {
	fmt.Fprintln(os.Stderr, "当前平台不使用更新助手")
	return 1
}

// ApplySelf 用已下载的新文件替换当前可执行文件。
// Linux/macOS 上运行中的可执行文件允许被 rename 覆盖，直接就地替换；
// 调用方随后应退出当前进程（NoStart 时）或由外部重新启动。
func ApplySelf(opts InstallOptions) error {
	if opts.NewExe == "" {
		return errors.New("缺少更新文件")
	}
	if opts.SHA256 != "" {
		if err := VerifyFile(opts.NewExe, opts.SHA256); err != nil {
			return err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("获取当前程序路径失败：%w", err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	tmp := exe + ".new"
	if err := copyFile(opts.NewExe, tmp, 0o755); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("写入新版本失败：%w", err)
	}
	if opts.SHA256 != "" {
		if err := VerifyFile(tmp, opts.SHA256); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, exe); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("替换程序文件失败：%w", err)
	}
	if !opts.NoStart && opts.StartProxy {
		// 非 Windows 桌面版不在当前构建范围，代理状态恢复交由用户重新启动。
		_ = strings.TrimSpace("")
	}
	return nil
}

// WriteReadyMarker 写更新就绪标记（非 Windows 平台不需要看门狗，空实现）。
func WriteReadyMarker(dataDir, version string) error { return nil }

// ReadyMarkerPath 返回就绪标记路径。
func ReadyMarkerPath(dataDir string) string { return filepath.Join(dataDir, "update_ready") }

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
