//go:build windows

package updater

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// InstallOptions 描述一次自更新安装。
type InstallOptions struct {
	NewExe     string // 已下载并通过校验的新可执行文件
	DataDir    string // 数据目录（助手写日志与就绪标记）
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

// ApplySelf 启动内嵌更新助手（当前 exe 自身，带 --apply-update 参数），
// 由助手等待当前进程退出后完成备份、替换、启动与看门狗回滚。
// 调用方在 ApplySelf 返回成功后应尽快退出当前进程。
func ApplySelf(opts InstallOptions) error {
	if opts.NewExe == "" {
		return errors.New("缺少更新文件")
	}
	if _, err := os.Stat(opts.NewExe); err != nil {
		return fmt.Errorf("更新文件不存在：%w", err)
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
	exe = filepath.Clean(exe)
	args := []string{
		"--apply-update",
		"--new-exe", opts.NewExe,
		"--data-dir", opts.DataDir,
		"--version", opts.Version,
		"--sha256", strings.ToLower(strings.TrimSpace(opts.SHA256)),
		"--pid", strconv.Itoa(os.Getpid()),
	}
	if opts.StartProxy {
		args = append(args, "--start-proxy")
	}
	if opts.NoStart {
		args = append(args, "--no-start")
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动更新助手失败：%w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

// RunApplyHelper 是更新助手进程的主入口（由 ApplySelf 以 --apply-update 启动）。
// 流程：等待旧进程退出 -> 备份旧 exe 为 .bak -> 放入新 exe 并校验 ->
// 启动新版本并等待就绪标记（看门狗 30 秒）-> 失败则回滚到 .bak 并重启旧版。
func RunApplyHelper(args []string) int {
	fs := flag.NewFlagSet("apply-update", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	_ = fs.Bool("apply-update", false, "")
	newExe := fs.String("new-exe", "", "")
	dataDir := fs.String("data-dir", "", "")
	version := fs.String("version", "", "")
	wantSHA := fs.String("sha256", "", "")
	pid := fs.Int("pid", 0, "")
	startProxy := fs.Bool("start-proxy", false, "")
	noStart := fs.Bool("no-start", false, "")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	logDir := *dataDir
	if logDir == "" {
		logDir = os.TempDir()
	}
	logPath := filepath.Join(logDir, "update.log")
	logf := func(format string, a ...any) {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return
		}
		defer f.Close()
		fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
	}

	logf("更新助手启动：目标版本 %s，新文件 %s，旧进程 %d", *version, *newExe, *pid)
	if *newExe == "" {
		logf("缺少 --new-exe")
		return 1
	}
	if *pid > 0 {
		waitProcessExit(uint32(*pid), 30*time.Second)
		logf("旧进程已退出")
	}

	exe, err := os.Executable()
	if err != nil {
		logf("获取当前程序路径失败：%v", err)
		return 1
	}
	exe = filepath.Clean(exe)
	// 助手从旧 exe 启动，os.Executable 即被替换的目标路径。
	if err := VerifyFile(*newExe, *wantSHA); err != nil {
		logf("新版本文件校验失败：%v", err)
		return 1
	}

	bak := exe + ".bak"
	_ = os.Remove(bak)
	if err := os.Rename(exe, bak); err != nil {
		logf("备份旧版本失败：%v", err)
		return 1
	}
	logf("已备份旧版本：%s", bak)

	if err := copyFile(*newExe, exe, 0o755); err != nil {
		logf("写入新版本失败：%v，回滚", err)
		rollback(exe, bak, *startProxy, logf)
		return 1
	}
	if err := VerifyFile(exe, *wantSHA); err != nil {
		logf("新版本落盘校验失败：%v，回滚", err)
		rollback(exe, bak, *startProxy, logf)
		return 1
	}
	logf("新版本已就位：%s", exe)

	if *noStart {
		logf("完成（不启动新版本）")
		return 0
	}

	// 清理旧的就绪标记，启动新版本后由新版写入自己的版本号。
	ready := ReadyMarkerPath(*dataDir)
	_ = os.Remove(ready)
	startArgs := []string{}
	if *startProxy {
		startArgs = append(startArgs, "--start-proxy")
	}
	newProc, err := startProcess(exe, startArgs)
	if err != nil {
		logf("启动新版本失败：%v，回滚", err)
		rollback(exe, bak, *startProxy, logf)
		return 1
	}
	logf("已启动新版本（pid %d），等待就绪标记", newProc.pid)

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if markerVersion(ready) == *version {
			logf("新版本已就绪（%s），更新完成", *version)
			return 0
		}
		if !processAlive(newProc.pid) {
			logf("新版本进程提前退出")
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	logf("新版本未能在 30 秒内就绪，开始回滚")
	killProcess(newProc.pid)
	rollback(exe, bak, *startProxy, logf)
	return 1
}

func rollback(exe, bak string, startProxy bool, logf func(string, ...any)) {
	// 等待新进程释放 exe 文件句柄后再删除。
	for i := 0; i < 20; i++ {
		if err := os.Remove(exe); err == nil || os.IsNotExist(err) {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err := os.Rename(bak, exe); err != nil {
		logf("回滚失败：无法恢复 %s：%v", bak, err)
		return
	}
	logf("已回滚到旧版本：%s", exe)
	args := []string{}
	if startProxy {
		args = append(args, "--start-proxy")
	}
	if p, err := startProcess(exe, args); err != nil {
		logf("回滚后启动旧版本失败：%v", err)
	} else {
		logf("已重启旧版本（pid %d）", p.pid)
	}
}

type startedProc struct{ pid int }

func startProcess(exe string, args []string) (startedProc, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		return startedProc{}, err
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()
	return startedProc{pid: pid}, nil
}

// waitProcessExit 等待指定进程退出（最多 timeout）。
func waitProcessExit(pid uint32, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return // 进程已退出或无权限，直接继续
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(timeout.Milliseconds()))
}

// processAlive 判断进程是否仍在运行。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259 // STILL_ACTIVE
}

func killProcess(pid int) {
	if pid <= 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.TerminateProcess(h, 1)
	_, _ = windows.WaitForSingleObject(h, 3000)
}

// ReadyMarkerPath 返回更新就绪标记文件路径（新版启动成功后写入版本号）。
func ReadyMarkerPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "update_ready")
}

// WriteReadyMarker 由新版本启动时调用，写入就绪标记供更新助手确认启动成功。
func WriteReadyMarker(dataDir, version string) error {
	p := ReadyMarkerPath(dataDir)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(version+"\n"), 0o644)
}

func markerVersion(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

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
