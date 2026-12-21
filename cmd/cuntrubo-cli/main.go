// cuntrubo-cli 是基于 sing-box 引擎的命令行代理客户端，面向 Linux（也支持 Windows）。
// 无子命令时仅启动代理；带子命令时作为管理工具与守护进程交互。
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"cuntrubo/internal/engine"
	"cuntrubo/internal/gitproxy"
	"cuntrubo/internal/updater"
)

const cliVersion = engine.Version

func usage() {
	fmt.Printf(`cuntrubo %s — 基于 sing-box 引擎的代理客户端

用法:
  cuntrubo-cli [run]                   启动代理（前台运行，Ctrl+C 退出）
  cuntrubo-cli run -d                  后台运行（daemon）
  cuntrubo-cli stop                    停止后台代理
  cuntrubo-cli status                  查看运行状态（流量/节点/模式）

  cuntrubo-cli add <链接>              从分享链接添加节点
  cuntrubo-cli sub <订阅URL> [名称]    从订阅地址导入节点（名称默认取主机名）
  cuntrubo-cli subfile <文件> [名称]   从本地文件导入订阅
  cuntrubo-cli list [-a] [--sort speed|delay] [--hide-invalid]  列出节点
  cuntrubo-cli select <序号|ID>        选择节点（自动重载代理）
  cuntrubo-cli remove <序号|ID>        删除节点
  cuntrubo-cli delay [序号|ID]         延迟测试
  cuntrubo-cli speedtest [序号|ID]     延迟 + 下行速度测速
  cuntrubo-cli autoswitch [on|off]     自动切换最佳节点（定时巡检）

  cuntrubo-cli mode [rule|global|direct] 查看/切换路由模式
  cuntrubo-cli listen [addr]           查看/设置混合代理监听地址
  cuntrubo-cli direct [add|remove|reset] 查看/维护直连域名
  cuntrubo-cli smart [on|off]          查看/开关智能分流（国内域名/IP 规则集直连）
  cuntrubo-cli gitproxy [on|off]       查看/开关 Git 全局代理（git config --global http.proxy）
  cuntrubo-cli config                  打印生成的 sing-box 配置（脱敏）
  cuntrubo-cli test                    本地自测：配置校验 + 端口监听检查
  cuntrubo-cli version                 版本
  cuntrubo-cli update [--check] [--force] 检查更新 / 自动更新 CLI

全局选项:
  -d, --data-dir <目录>  数据目录（默认 <文档>/FNSoftware/CunTrubo，可用环境变量 CUNTRUBO_HOME）
`, cliVersion)
}

func main() {
	// 自更新助手模式：以 --apply-update 启动的第二进程，等待当前进程退出后替换自身。
	if updater.IsApplyHelper(os.Args[1:]) {
		os.Exit(updater.RunApplyHelper(os.Args[1:]))
	}
	args, dataDir, err := extractGlobalArgs(os.Args[1:])
	if err != nil {
		fatal(err)
	}
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	store, err := engine.NewStore(dataDir)
	if err != nil {
		fatal(err)
	}

	if len(args) == 0 {
		args = []string{"run"}
	}
	cmd, rest := args[0], args[1:]

	switch cmd {
	case "run", "start":
		cmdRun(store, rest)
	case "stop":
		cmdStop(store)
	case "status":
		cmdStatus(store)
	case "add":
		cmdAdd(store, rest)
	case "sub":
		cmdSub(store, rest, false)
	case "subfile":
		cmdSub(store, rest, true)
	case "list", "ls":
		cmdList(store, rest)
	case "select", "use":
		cmdSelect(store, rest)
	case "remove", "rm", "del":
		cmdRemove(store, rest)
	case "delay", "test-node":
		cmdDelay(store, rest)
	case "speedtest", "speed":
		cmdSpeedTest(store, rest)
	case "autoswitch":
		cmdAutoSwitch(store, rest)
	case "mode":
		cmdMode(store, rest)
	case "listen":
		cmdListen(store, rest)
	case "direct":
		cmdDirect(store, rest)
	case "smart", "smartroute":
		cmdSmart(store, rest)
	case "gitproxy", "git-proxy":
		cmdGitProxy(store, rest)
	case "config":
		cmdConfig(store)
	case "test", "check":
		cmdTest(store)
	case "version", "-v", "--version":
		fmt.Printf("cuntrubo %s\n", cliVersion)
	case "update", "upgrade":
		cmdUpdate(store, rest)
	case "fixkey", "_fixkey":
		cmdFixKey(store)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", cmd)
		usage()
		os.Exit(2)
	}
}

func extractGlobalArgs(args []string) ([]string, string, error) {
	var out []string
	var dataDir string
	// -d 只有在后面跟的值不是子命令时才视为 --data-dir 的简写，
	// 否则 `run -d` / `list -d` 里的 -d 会被误当成数据目录参数。
	subcommands := map[string]bool{
		"run": true, "start": true, "stop": true, "status": true, "add": true,
		"sub": true, "subfile": true, "list": true, "ls": true, "select": true,
		"use": true, "remove": true, "rm": true, "del": true, "delay": true,
		"speedtest": true, "speed": true, "autoswitch": true,
		"test-node": true, "mode": true, "listen": true, "direct": true,
		"gitproxy": true, "git-proxy": true,
		"config": true, "test": true, "check": true, "version": true,
		"update": true, "upgrade": true,
		"-v": true, "--version": true, "help": true, "-h": true, "--help": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-d" || a == "--data-dir" {
			if a == "-d" && (i+1 >= len(args) || subcommands[args[i+1]]) {
				out = append(out, a)
				continue
			}
			if i+1 >= len(args) {
				return nil, "", fmt.Errorf("%s 需要一个目录参数", a)
			}
			dataDir = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(a, "--data-dir=") {
			dataDir = strings.TrimPrefix(a, "--data-dir=")
			continue
		}
		out = append(out, a)
	}
	return out, dataDir, nil
}

func defaultDataDir() string {
	dir, err := engine.DefaultDataDir()
	if err != nil {
		// 与桌面端保持一致：文档目录不可用时退回用户配置目录
		if base, err2 := os.UserConfigDir(); err2 == nil && base != "" {
			dir = filepath.Join(base, "cuntrubo")
		} else {
			home, _ := os.UserHomeDir()
			dir = filepath.Join(home, ".config", "cuntrubo")
		}
	}
	_ = engine.MigrateLegacyDataDir(dir)
	return dir
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "错误: %v\n", err)
	os.Exit(1)
}

func resolveProfile(store *engine.Store, key string) (engine.Profile, error) {
	profiles := store.Sorted()
	if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= len(profiles) {
		return profiles[n-1], nil
	}
	// 按 ID 精确匹配
	if p, ok := store.GetProfile(key); ok {
		return p, nil
	}
	// 按名称匹配
	for _, p := range profiles {
		if p.Name == key {
			return p, nil
		}
	}
	return engine.Profile{}, fmt.Errorf("找不到节点: %s（可用序号、ID 或名称）", key)
}

// ---------- run / stop / status ----------

func cmdRun(store *engine.Store, args []string) {
	daemon := false
	child := false
	for _, a := range args {
		switch a {
		case "-d", "--daemon":
			daemon = true
		case "--child":
			child = true
		default:
			fatal(fmt.Errorf("未知参数: %s", a))
		}
	}
	_ = child

	if daemon {
		// 后台运行：把自身以隐藏参数重新拉起（由 spawnDaemon 统一组装数据目录与 --child）
		exe, err := os.Executable()
		if err != nil {
			fatal(err)
		}
		if err := spawnDaemon(exe, []string{}, store); err != nil {
			fatal(err)
		}
		return
	}

	if !acquireLock(store) {
		fatal(fmt.Errorf("已有实例在运行（移除 %s 可解除）", pidPath(store)))
	}
	defer releaseLock(store)
	_ = os.Remove(controlPath(store))

	eng := engine.NewEngine(store)
	// 日志：sing-box 日志直接输出到 stderr（守护进程下由 daemon.log 收集）；
	// 应用自身的提示（如自动切换）也写到 stderr，便于在 daemon.log 中排查。
	eng.LogOutput = ""
	eng.OnLog = func(e engine.LogEntry) {
		// 只转发应用级提示到 stderr，避免与 sing-box 自身日志重复
		if strings.Contains(e.Msg, "自动切换") {
			fmt.Fprintf(os.Stderr, "%s %s %s\n", e.Time, strings.ToUpper(e.Level), e.Msg)
		}
	}
	if err := eng.Start(); err != nil {
		fatal(err)
	}
	// 启动时若开启了 Git 代理，按当前监听地址写入 git config --global。
	if store.Settings().GitProxy {
		if proxyURL, uerr := gitproxy.URLFromListen(store.Settings().ListenAddr); uerr == nil {
			if gerr := gitproxy.Set(proxyURL); gerr == nil {
				fmt.Printf("Git 代理已设置: git config --global http.proxy = %s\n", proxyURL)
			} else {
				fmt.Fprintf(os.Stderr, "警告: 设置 Git 代理失败: %v\n", gerr)
			}
		}
	}
	fmt.Printf("cuntrubo 已启动，混合代理监听 %s（HTTP/SOCKS5）\n", store.Settings().ListenAddr)
	if st := store.Settings(); st.Selected != "" {
		if p, ok := store.GetProfile(st.Selected); ok {
			fmt.Printf("当前节点: %s\n", p.Name)
		}
	}
	fmt.Printf("环境变量: export https_proxy=http://%s http_proxy=http://%s\n\n", store.Settings().ListenAddr, store.Settings().ListenAddr)

	stopCh := make(chan struct{})
	go controlServer(eng, store, func() {
		select {
		case <-stopCh:
		default:
			close(stopCh)
		}
	})

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
		fmt.Println("\n正在停止...")
	case <-stopCh:
		fmt.Println("收到停止指令，正在停止...")
	}
	if err := eng.Stop(); err != nil {
		fmt.Fprintf(os.Stderr, "停止时出错: %v\n", err)
	}
	if store.Settings().GitProxy {
		if gerr := gitproxy.Clear(); gerr == nil {
			fmt.Println("Git 代理已清除")
		}
	}
	releaseLock(store)
}

func cmdStop(store *engine.Store) {
	if !isRunning(store) {
		fmt.Println("代理未在运行")
		return
	}
	pid := readPID(store)
	// 先尝试通过控制端口优雅退出
	if sendControl(store, "stop") {
		if waitStopped(store, 5*time.Second) {
			fmt.Println("已停止")
			return
		}
	}
	if pid > 0 {
		if proc, err := os.FindProcess(pid); err == nil {
			terminateProcess(proc)
		}
	}
	if waitStopped(store, 5*time.Second) {
		fmt.Println("已停止")
		return
	}
	fmt.Fprintln(os.Stderr, "停止超时，请手动处理")
	os.Exit(1)
}

func waitStopped(store *engine.Store, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !isRunning(store) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return !isRunning(store)
}

func cmdStatus(store *engine.Store) {
	s := store.Settings()
	fmt.Printf("数据目录: %s\n", store.Dir())
	gitState := "关闭"
	if s.GitProxy {
		gitState = "开启"
	}
	if isRunning(store) {
		gitState += "（已写入 git config --global）"
	}
	fmt.Printf("Git 代理: %s\n", gitState)
	if !isRunning(store) {
		fmt.Println("状态: 未运行")
		fmt.Printf("监听: %s  模式: %s\n", s.ListenAddr, s.Mode)
		return
	}
	resp, ok := controlRequest(store, "GET", "/status")
	if !ok {
		fmt.Println("状态: 运行中（控制端口无响应）")
		return
	}
	var st struct {
		Status  engine.Status          `json:"status"`
		Delays  map[string]uint16      `json:"delays"`
		Count   int                    `json:"count"`
	}
	if err := json.Unmarshal(resp, &st); err != nil {
		fmt.Println("状态: 运行中（无法解析状态）")
		return
	}
	fmt.Printf("状态: 运行中（PID %d，启动于 %s）\n", readPID(store), st.Status.StartedAt)
	fmt.Printf("监听: %s（HTTP/SOCKS5 混合）  模式: %s\n", st.Status.Listen, st.Status.Mode)
	name := st.Status.SelectedName
	if name == "" {
		name = "（自动）"
	}
	fmt.Printf("节点: %s（共 %d 个）\n", name, st.Count)
	t := st.Status.Traffic
	fmt.Printf("流量: ↑ %s（%s/s） ↓ %s（%s/s）  连接数: %d\n",
		humanBytes(t.UpTotal), humanBytes(t.UpRate), humanBytes(t.DownTotal), humanBytes(t.DownRate), t.Connections)
	if len(st.Delays) > 0 {
		fmt.Println("延迟:")
		for _, p := range store.Sorted() {
			if d, ok := st.Delays[p.ID]; ok {
				fmt.Printf("  %s: %d ms\n", p.Name, d)
			}
		}
	}
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// ---------- 节点管理 ----------

func cmdAdd(store *engine.Store, args []string) {
	if len(args) == 0 {
		fatal(fmt.Errorf("用法: cuntrubo-cli add <分享链接>"))
	}
	link := strings.Join(args, " ")
	profiles, err := engine.ParseSubscription(link)
	if err != nil {
		fatal(err)
	}
	fresh := engine.ImportDedup(store.Profiles(), profiles)
	if len(fresh) == 0 {
		fmt.Println("节点已存在，跳过")
		return
	}
	for _, p := range fresh {
		p.Source = engine.SourceManual
		added, err := store.AddProfile(p)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("已添加: %s [%s] %s:%d (ID %s)\n", added.Name, added.Type, added.Server, added.Port, added.ID)
	}
	notifyReloadIfRunning(store)
}

func cmdSub(store *engine.Store, args []string, fromFile bool) {
	if len(args) == 0 {
		if fromFile {
			fatal(fmt.Errorf("用法: cuntrubo-cli subfile <文件> [名称]"))
		}
		fatal(fmt.Errorf("用法: cuntrubo-cli sub <订阅URL> [名称]"))
	}
	target := args[0]
	name := ""
	if len(args) > 1 {
		name = args[1]
	}
	var content string
	var err error
	if fromFile {
		b, rerr := os.ReadFile(target)
		if rerr != nil {
			fatal(rerr)
		}
		content = string(b)
	} else {
		content, err = engine.FetchSubscription(target)
		if err != nil {
			fatal(err)
		}
		if name == "" {
			name = hostOfURL(target)
		}
	}
	profiles, err := engine.ParseSubscription(content)
	if err != nil {
		fatal(err)
	}
	if name == "" {
		name = "imported"
	}
	source := "sub:" + name
	added, err := store.AddSourceProfiles(source, profiles)
	if err != nil {
		fatal(err)
	}
	fmt.Printf("从 [%s] 解析到 %d 个节点，新增 %d 个（已存在的重复项已跳过）\n", name, len(profiles), added)
	if added > 0 {
		notifyReloadIfRunning(store)
	}
}

func hostOfURL(raw string) string {
	s := raw
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.LastIndex(s, ":"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "subscription"
	}
	return s
}

func cmdList(store *engine.Store, args []string) {
	showAll := false
	hideInvalid := store.Settings().HideInvalid
	sortBy := store.Settings().SortBy
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-a", "--all":
			showAll = true
		case "--hide-invalid":
			hideInvalid = true
		case "--show-invalid":
			hideInvalid = false
		case "--sort":
			if i+1 < len(args) {
				i++
				sortBy = args[i]
			}
		case "--speed":
			sortBy = "speed"
		case "--delay":
			sortBy = "delay"
		}
	}
	if hideInvalid && !fileExists(filepath.Join(store.Dir(), "settings.json")) {
		hideInvalid = false
	}
	results := engine.LoadResults(store.Dir())
	view := store.BuildView(results, hideInvalid, sortBy)
	if len(view) == 0 {
		fmt.Println("还没有节点。用 `cuntrubo-cli add <链接>` 或 `cuntrubo-cli sub <订阅URL>` 添加。")
		return
	}
	selected := store.Settings().Selected
	for i, vp := range view {
		p := vp.Profile
		mark := "  "
		if p.ID == selected {
			mark = "* "
		}
		line := fmt.Sprintf("%s%3d. %-30s %-10s %s:%d", mark, i+1, p.Name, p.Type, p.Server, p.Port)
		if p.TLS || p.PublicKey != "" {
			line += " tls"
		}
		if p.Network != "" && p.Network != "tcp" {
			line += " " + p.Network
		}
		if r := vp.Result; r.TestedAt > 0 {
			if r.OK {
				line += fmt.Sprintf("  [%dms", r.DelayMs)
				if r.SpeedBps > 0 {
					line += " " + engine.FormatSpeed(r.SpeedBps)
				}
				line += "]"
			} else {
				line += "  [失效]"
			}
		}
		if p.Source != "" && p.Source != engine.SourceManual {
			line += "  [" + strings.TrimPrefix(p.Source, "sub:") + "]"
		}
		if showAll {
			line += "\n       id=" + p.ID
			if p.SNI != "" {
				line += " sni=" + p.SNI
			}
			if p.Path != "" {
				line += " path=" + p.Path
			}
			if p.Method != "" {
				line += " method=" + p.Method
			}
		}
		fmt.Println(line)
	}
	note := "(* 为当前选中节点"
	if hideInvalid {
		note += "，已隐藏失效节点"
	}
	if sortBy == "speed" || sortBy == "delay" {
		note += "，按" + map[string]string{"speed": "速度", "delay": "延迟"}[sortBy] + "排序"
	}
	fmt.Println("\n" + note + "，共 " + strconv.Itoa(len(view)) + " 个)")
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// cmdSpeedTest 对全部节点或单个节点做延迟 + 速度测速，并打印按速度排序的排行。
func cmdSpeedTest(store *engine.Store, args []string) {
	if !isRunning(store) {
		fatal(fmt.Errorf("请先启动代理（run -d）后再测速"))
	}
	q := ""
	if len(args) > 0 {
		p, err := resolveProfile(store, args[0])
		if err != nil {
			fatal(err)
		}
		q = "?id=" + p.ID
	}
	// 批量测速可能需要数分钟：客户端等待 10 分钟；服务端测速结果会同时写入 results.json
	resp, ok := controlRequestTimeout(store, "POST", "/speedtest"+q, 10*time.Minute)
	if !ok {
		fatal(fmt.Errorf("测速失败: %s", strings.TrimSpace(string(resp))))
	}
	var res struct {
		Results map[string]engine.TestResult `json:"results"`
	}
	if err := json.Unmarshal(resp, &res); err != nil {
		fatal(err)
	}
	type row struct {
		p   engine.Profile
		r   engine.TestResult
	}
	var rows []row
	for _, p := range store.Sorted() {
		if r, ok := res.Results[p.ID]; ok {
			rows = append(rows, row{p, r})
		}
	}
	// 按速度降序、延迟升序、失效在后
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i].r, rows[j].r
		if a.OK != b.OK {
			return a.OK
		}
		if a.SpeedBps != b.SpeedBps {
			return a.SpeedBps > b.SpeedBps
		}
		return a.DelayMs < b.DelayMs
	})
	fmt.Printf("%-4s %-30s %-10s %8s %12s\n", "#", "节点", "类型", "延迟", "速度")
	for i, r := range rows {
		if r.r.OK {
			fmt.Printf("%-4d %-30s %-10s %6d ms %12s\n", i+1, r.p.Name, r.p.Type, r.r.DelayMs, engine.FormatSpeed(r.r.SpeedBps))
		} else {
			fmt.Printf("%-4d %-30s %-10s %8s %12s\n", i+1, r.p.Name, r.p.Type, "失效", "-")
		}
	}
	if best := engine.LoadResults(store.Dir()).BestNode(); best != "" {
		if p, ok := store.GetProfile(best); ok {
			fmt.Printf("\n最佳节点: %s（ID %s，可用 `cuntrubo-cli select %s` 切换）\n", p.Name, best, best)
		}
	}
}

// cmdAutoSwitch 开关自动切换最佳节点。
func cmdAutoSwitch(store *engine.Store, args []string) {
	if len(args) == 0 {
		s := store.Settings()
		state := "关闭"
		if s.AutoSwitchBest {
			state = "开启"
		}
		fmt.Printf("自动切换最佳节点: %s（巡检间隔 %d 分钟）\n", state, s.AutoSwitchInterval)
		return
	}
	on := args[0] == "on" || args[0] == "true" || args[0] == "1" || args[0] == "enable"
	interval := 0
	if len(args) > 1 {
		if n, err := strconv.Atoi(args[1]); err == nil && n > 0 {
			interval = n
		}
	}
	store.UpdateSettings(func(s *engine.Settings) {
		s.AutoSwitchBest = on
		if interval > 0 {
			s.AutoSwitchInterval = interval
		}
	})
	if !isRunning(store) {
		fmt.Printf("自动切换已%s（代理未运行，启动后生效）\n", map[bool]string{true: "开启", false: "关闭"}[on])
		return
	}
	if restarted := restartDaemonIfControlFails(store); restarted {
		fmt.Printf("自动切换已%s（已重启代理）\n", map[bool]string{true: "开启", false: "关闭"}[on])
		return
	}
	fmt.Printf("自动切换已%s\n", map[bool]string{true: "开启", false: "关闭"}[on])
}

func cmdSelect(store *engine.Store, args []string) {
	if len(args) == 0 {
		p, ok := store.GetProfile(store.Settings().Selected)
		if !ok {
			fmt.Println("当前未选择节点")
			return
		}
		fmt.Printf("当前节点: %s [%s] %s:%d\n", p.Name, p.Type, p.Server, p.Port)
		return
	}
	p, err := resolveProfile(store, args[0])
	if err != nil {
		fatal(err)
	}
	store.UpdateSettings(func(s *engine.Settings) { s.Selected = p.ID })
	if isRunning(store) {
		if _, ok := controlRequest(store, "POST", "/select?id="+p.ID); ok {
			fmt.Printf("已切换到: %s\n", p.Name)
			return
		}
		// 控制端口不可用 → 重启守护进程
		cmdStop(store)
		exe, _ := os.Executable()
		if err := spawnDaemon(exe, []string{}, store); err != nil {
			fatal(err)
		}
		fmt.Printf("已切换到: %s（已重启代理）\n", p.Name)
		return
	}
	fmt.Printf("已选择: %s（代理未运行，启动后生效）\n", p.Name)
}

func cmdRemove(store *engine.Store, args []string) {
	if len(args) == 0 {
		fatal(fmt.Errorf("用法: cuntrubo-cli remove <序号|ID>"))
	}
	p, err := resolveProfile(store, args[0])
	if err != nil {
		fatal(err)
	}
	wasRunning := isRunning(store)
	wasSelected := store.Settings().Selected == p.ID
	if err := store.RemoveProfile(p.ID); err != nil {
		fatal(err)
	}
	fmt.Printf("已删除: %s\n", p.Name)
	if wasRunning && wasSelected {
		notifyReloadIfRunning(store)
	}
}

func cmdDelay(store *engine.Store, args []string) {
	if !isRunning(store) {
		// 离线测试：临时启动引擎逐个测试
		offlineDelay(store, args)
		return
	}
	q := ""
	if len(args) > 0 {
		p, err := resolveProfile(store, args[0])
		if err != nil {
			fatal(err)
		}
		q = "?id=" + p.ID
	}
	resp, ok := controlRequest(store, "GET", "/delay"+q)
	if !ok {
		fatal(fmt.Errorf("控制端口无响应"))
	}
	var res struct {
		Delays map[string]uint16 `json:"delays"`
		Errors map[string]string `json:"errors"`
	}
	if err := json.Unmarshal(resp, &res); err != nil {
		fatal(err)
	}
	printDelays(store, res.Delays, res.Errors)
}

func printDelays(store *engine.Store, delays map[string]uint16, errs map[string]string) {
	for _, p := range store.Sorted() {
		if d, ok := delays[p.ID]; ok {
			fmt.Printf("%-28s %4d ms\n", p.Name, d)
		} else if e, ok := errs[p.ID]; ok && e != "" {
			fmt.Printf("%-28s 失败: %s\n", p.Name, e)
		}
	}
}

func offlineDelay(store *engine.Store, args []string) {
	profiles := store.Sorted()
	if len(args) > 0 {
		p, err := resolveProfile(store, args[0])
		if err != nil {
			fatal(err)
		}
		profiles = []engine.Profile{p}
	}
	if len(profiles) == 0 {
		fmt.Println("没有节点")
		return
	}
	// 启动临时引擎（单节点轮换），不改动用户选中项
	orig := store.Settings().Selected
	defer store.UpdateSettings(func(s *engine.Settings) { s.Selected = orig })
	eng := engine.NewEngine(store)
	results := map[string]uint16{}
	errs := map[string]string{}
	for _, p := range profiles {
		store.UpdateSettings(func(s *engine.Settings) { s.Selected = p.ID })
		if err := eng.Start(); err != nil {
			errs[p.ID] = err.Error()
			continue
		}
		d, err := eng.DelayTest(p.ID)
		if err != nil {
			errs[p.ID] = err.Error()
		} else {
			results[p.ID] = d
		}
		_ = eng.Stop()
	}
	for _, p := range profiles {
		if d, ok := results[p.ID]; ok {
			fmt.Printf("%-28s %4d ms\n", p.Name, d)
		} else {
			fmt.Printf("%-28s 失败: %s\n", p.Name, errs[p.ID])
		}
	}
}

func cmdMode(store *engine.Store, args []string) {
	if len(args) == 0 {
		fmt.Printf("当前模式: %s（可选 rule / global / direct）\n", store.Settings().Mode)
		return
	}
	mode := args[0]
	switch mode {
	case "rule", "global", "direct":
	default:
		fatal(fmt.Errorf("未知模式 %s，可选 rule / global / direct", mode))
	}
	store.UpdateSettings(func(s *engine.Settings) { s.Mode = mode })
	if !isRunning(store) {
		fmt.Printf("已设置为 %s（代理未运行）\n", mode)
		return
	}
	if _, ok := controlRequest(store, "POST", "/mode?value="+mode); ok {
		fmt.Printf("已切换模式: %s\n", mode)
		return
	}
	restartDaemon(store)
	fmt.Printf("已切换模式: %s（已重启）\n", mode)
}

func cmdListen(store *engine.Store, args []string) {
	if len(args) == 0 {
		fmt.Printf("当前监听地址: %s\n", store.Settings().ListenAddr)
		return
	}
	addr := args[0]
	// 校验
	if _, err := engine.ValidateListen(addr); err != nil {
		fatal(err)
	}
	store.UpdateSettings(func(s *engine.Settings) { s.ListenAddr = addr })
	if isRunning(store) {
		restartDaemon(store)
		fmt.Printf("已设置监听地址 %s（已重启）\n", addr)
		return
	}
	fmt.Printf("已设置监听地址: %s\n", addr)
}

func cmdDirect(store *engine.Store, args []string) {
	if len(args) == 0 {
		for _, d := range store.Settings().DirectDomains {
			fmt.Println(d)
		}
		return
	}
	switch args[0] {
	case "add":
		if len(args) < 2 {
			fatal(fmt.Errorf("用法: cuntrubo-cli direct add <域名后缀>..."))
		}
		store.UpdateSettings(func(s *engine.Settings) {
			existing := map[string]bool{}
			for _, d := range s.DirectDomains {
				existing[d] = true
			}
			for _, d := range args[1:] {
				if !existing[d] {
					s.DirectDomains = append(s.DirectDomains, d)
					existing[d] = true
				}
			}
		})
	case "remove", "rm":
		if len(args) < 2 {
			fatal(fmt.Errorf("用法: cuntrubo-cli direct remove <域名后缀>..."))
		}
		rm := map[string]bool{}
		for _, d := range args[1:] {
			rm[d] = true
		}
		store.UpdateSettings(func(s *engine.Settings) {
			var kept []string
			for _, d := range s.DirectDomains {
				if !rm[d] {
					kept = append(kept, d)
				}
			}
			s.DirectDomains = kept
		})
	case "reset":
		store.UpdateSettings(func(s *engine.Settings) { s.DirectDomains = engine.BuiltinDirectDomains() })
	default:
		fatal(fmt.Errorf("用法: cuntrubo-cli direct [add|remove|reset] ..."))
	}
	if isRunning(store) {
		restartDaemon(store)
		fmt.Println("直连域名已更新（已重启）")
	} else {
		fmt.Println("直连域名已更新")
	}
}

func cmdSmart(store *engine.Store, args []string) {
	if len(args) == 0 {
		state := "关闭"
		if store.Settings().SmartRoute {
			state = "开启"
		}
		fmt.Printf("智能分流: %s（国内域名/IP 规则集直连，国外域名走代理，仅规则模式生效）\n", state)
		return
	}
	on := args[0] == "on" || args[0] == "true" || args[0] == "1" || args[0] == "enable"
	store.UpdateSettings(func(s *engine.Settings) { s.SmartRoute = on })
	if on {
		fmt.Println("智能分流已开启")
	} else {
		fmt.Println("智能分流已关闭")
	}
	if isRunning(store) {
		restartDaemon(store)
		fmt.Println("已重启运行中的代理")
	}
}

func cmdGitProxy(store *engine.Store, args []string) {
	if len(args) == 0 {
		s := store.Settings()
		state := "关闭"
		if s.GitProxy {
			state = "开启"
		}
		fmt.Printf("Git 代理: %s（启动代理时自动写入 git config --global）\n", state)
		if cur, err := gitproxy.Get(); err == nil && cur != "" {
			fmt.Printf("当前 Git 全局代理: %s\n", cur)
		} else {
			fmt.Println("当前 Git 全局代理: 未设置")
		}
		return
	}
	on := args[0] == "on" || args[0] == "true" || args[0] == "1" || args[0] == "enable"
	store.UpdateSettings(func(s *engine.Settings) { s.GitProxy = on })
	proxyURL, err := gitproxy.URLFromListen(store.Settings().ListenAddr)
	if err != nil {
		fatal(err)
	}
	if !on {
		if err := gitproxy.Clear(); err != nil {
			fatal(err)
		}
		fmt.Println("Git 代理已关闭")
		return
	}
	if !isRunning(store) {
		fmt.Printf("已开启 Git 代理（代理未运行，启动后将写入 %s）\n", proxyURL)
		return
	}
	if err := gitproxy.Set(proxyURL); err != nil {
		fatal(err)
	}
	fmt.Printf("Git 代理已开启: git config --global http.proxy = %s\n", proxyURL)
}

func cmdConfig(store *engine.Store) {
	fmt.Print(engine.DumpConfig(store.Settings(), store.Profiles(), store.Dir()))
}

func cmdTest(store *engine.Store) {
	fmt.Printf("数据目录: %s\n", store.Dir())
	s := store.Settings()
	if _, err := engine.ValidateListen(s.ListenAddr); err != nil {
		fmt.Printf("监听地址: 无效 — %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("监听地址: %s 有效\n", s.ListenAddr)
	raw, err := engine.BuildRawConfig(store.Settings(), store.Profiles(), "", store.Dir())
	if err != nil {
		fmt.Printf("配置生成: 失败 — %v\n", err)
		os.Exit(1)
	}
	if err := engine.ValidateRawConfig(raw); err != nil {
		fmt.Printf("配置校验: 失败 — %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("配置校验: 通过（%d 个节点）\n", len(store.Profiles()))
	if isRunning(store) {
		fmt.Println("代理状态: 运行中")
	} else {
		fmt.Println("代理状态: 未运行")
	}
}

// ---------- 热重载通知 ----------

func notifyReloadIfRunning(store *engine.Store) {
	if !isRunning(store) {
		return
	}
	if _, ok := controlRequest(store, "POST", "/reload"); ok {
		fmt.Println("已通知运行中的代理重载")
		return
	}
	restartDaemon(store)
	fmt.Println("已重启运行中的代理")
}

func restartDaemon(store *engine.Store) {
	cmdStop(store)
	exe, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	if err := spawnDaemon(exe, []string{}, store); err != nil {
		fatal(err)
	}
}

// restartDaemonIfControlFails 当控制端口没有 /reload 能力时（老版本守护进程）重启。
// 目前守护进程与控制逻辑总是同版本，这里始终返回 false，仅保留结构。
func restartDaemonIfControlFails(store *engine.Store) bool {
	return false
}

// 确保 io 包被引用
var _ = io.Discard
var _ = http.MethodGet
