package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"cuntrubo/internal/engine"
	"cuntrubo/internal/gitproxy"
	"cuntrubo/internal/tray"
	"cuntrubo/internal/updater"
)

// App 是暴露给前端的应用对象。
type App struct {
	ctx    context.Context
	store  *engine.Store
	engine *engine.Engine

	sysProxyOn bool
	sysProxyMu sync.Mutex
	tray       *tray.Tray
	quitOnce   sync.Once
	silent     bool // 静默启动：启动时不显示主窗口
	startProxy bool // --start-proxy：启动时立即运行代理（升级后恢复原状态）

	updateMu    sync.Mutex
	updateState UpdateState
}

// State 是前端需要的完整状态快照。
type State struct {
	Status      engine.Status        `json:"status"`
	Profiles    []engine.ViewProfile `json:"profiles"` // 已按 hideInvalid/sortBy 处理
	Settings    engine.Settings      `json:"settings"`
	Version     string               `json:"version"`
	CoreVersion string               `json:"core_version"` // 编译时嵌入的 sing-box 内核版本
	DataDir     string               `json:"data_dir"`
	SysProxy    bool                 `json:"sys_proxy"`
	GitProxy    bool                 `json:"git_proxy"`     // Git 全局代理当前是否已生效
	GitProxyURL string               `json:"git_proxy_url"` // 当前 Git 全局代理地址（未开启为空）
	Total       int                  `json:"total"`         // 全部节点数（未过滤）
	Test        engine.TestProgress  `json:"test"`          // 当前测速进度
}

// UpdateState 是更新检查与下载的状态快照（暴露给前端）。
type UpdateState struct {
	CurrentVersion  string `json:"current_version"`
	LatestVersion   string `json:"latest_version"`
	HasUpdate       bool   `json:"has_update"`
	Checking        bool   `json:"checking"`
	Downloading     bool   `json:"downloading"`
	Downloaded      bool   `json:"downloaded"`
	Progress        int    `json:"progress"`         // 下载进度 0-100，总大小未知时为 -1
	DownloadedBytes int64  `json:"downloaded_bytes"` // 已下载字节
	TotalBytes      int64  `json:"total_bytes"`      // 总字节，未知为 -1
	Notes           string `json:"notes"`
	PublishedAt     string `json:"published_at"`
	ReleaseURL      string `json:"release_url"`
	DownloadURL     string `json:"download_url"`
	SHA256          string `json:"sha256"`
	Error           string `json:"error"`
	CheckedAt       int64  `json:"checked_at"`
	StagedPath      string `json:"-"` // 已下载更新包的本地路径（不暴露给前端）
}

// NewApp 创建应用。
func NewApp() (*App, error) {
	dir, err := defaultDataDir()
	if err != nil {
		return nil, err
	}
	store, err := engine.NewStore(dir)
	if err != nil {
		return nil, err
	}
	a := &App{store: store}
	a.engine = engine.NewEngine(store)
	a.engine.OnLog = func(e engine.LogEntry) {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "log", e)
		}
	}
	a.engine.OnState = func(st engine.Status) {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "state", st)
		}
		a.updateTray()
	}
	a.engine.SetTestUpdateHook(func(p engine.TestProgress) {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "test-progress", p)
		}
	})
	// 后台实时延迟刷新：只推延迟结果，避免整包 state 过大
	a.engine.OnDelayUpdate = func(results map[string]engine.TestResult) {
		if a.ctx == nil {
			return
		}
		wailsruntime.EventsEmit(a.ctx, "delay-update", results)
	}
	return a, nil
}

func defaultDataDir() (string, error) {
	dir, err := engine.DefaultDataDir()
	if err != nil {
		return "", err
	}
	// 旧版本数据在用户配置目录下，首次启动新版本时自动迁移到文档目录
	_ = engine.MigrateLegacyDataDir(dir)
	return dir, nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// 写入更新就绪标记：若本次启动由更新助手拉起，助手据此确认新版本启动成功。
	_ = updater.WriteReadyMarker(a.store.Dir(), engine.Version)
	// 自动启动代理：上次退出时处于运行状态则直接启动
	s := a.store.Settings()
	if s.AutoStart || a.startProxy {
		if err := a.engine.Start(); err == nil {
			if s.SystemProxy {
				_ = a.enableSystemProxy()
			}
			if s.GitProxy {
				_ = a.enableGitProxy()
			}
		}
	}
	a.startTray()
	// 启动后延迟自动检查更新（静默，不打断用户；有新版本通过 update-state 事件通知界面）
	if s.AutoCheckUpdate {
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			_, _ = a.CheckUpdate()
		}()
	}
}

// startTray 启动系统托盘图标。
func (a *App) startTray() {
	if a.tray != nil {
		return
	}
	a.tray = tray.Start(tray.Runner{
		OnShow:           a.showWindow,
		OnToggleProxy:    a.trayToggleProxy,
		OnToggleGitProxy: a.trayToggleGitProxy,
		OnQuit:           a.Quit,
	})
	a.updateTray()
}

// updateTray 把当前状态同步到托盘图标与菜单。
func (a *App) updateTray() {
	if a.tray == nil {
		return
	}
	st := a.engine.Status()
	s := a.store.Settings()
	a.tray.SetStatus(tray.Status{
		Running:      st.Running,
		SelectedName: st.SelectedName,
		Listen:       s.ListenAddr,
		UpRate:       st.Traffic.UpRate,
		DownRate:     st.Traffic.DownRate,
		GitProxy:     s.GitProxy,
	})
}

// showWindow 显示并激活主窗口（从托盘恢复隐藏或最小化的窗口）。
func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowShow(a.ctx)
}

func (a *App) trayToggleProxy() {
	if a.engine.Running() {
		_ = a.StopProxy()
	} else {
		_ = a.StartProxy()
	}
	a.updateTray()
}

func (a *App) trayToggleGitProxy(enabled bool) {
	_ = a.SetGitProxy(enabled)
	a.updateTray()
}

// shutdown 应用真正退出后的收尾（Wails 主循环已结束）。
func (a *App) shutdown(ctx context.Context) {
	a.cleanup()
}

// cleanup 停止代理、清除系统代理 / Git 代理、移除托盘图标。可重复调用。
func (a *App) cleanup() {
	if a.sysProxyOnSafe() {
		_ = a.disableSystemProxy()
	}
	if gitOn, _ := gitproxy.Enabled(); gitOn {
		_ = a.disableGitProxy()
	}
	_ = a.engine.Stop()
	if a.tray != nil {
		a.tray.Stop()
	}
}

// GetState 返回完整状态。
func (a *App) GetState() State {
	s := a.store.Settings()
	gitURL, _ := gitproxy.Get()
	return State{
		Status:      a.engine.Status(),
		Profiles:    a.store.BuildView(a.engine.Results, s.HideInvalid, s.SortBy),
		Settings:    s,
		Version:     engine.Version,
		CoreVersion: coreVersion(),
		DataDir:     a.store.Dir(),
		SysProxy:    a.sysProxyOnSafe(),
		GitProxy:    gitURL != "",
		GitProxyURL: gitURL,
		Total:       len(a.store.Profiles()),
		Test:        a.engine.TestProgress(),
	}
}

// coreVersion 从编译信息中读取 sing-box 内核版本（依赖模块版本）。
func coreVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, d := range info.Deps {
			if d.Path == "github.com/sagernet/sing-box" {
				return strings.TrimPrefix(d.Version, "v")
			}
		}
	}
	return ""
}

// StartProxy 启动代理。
func (a *App) StartProxy() error {
	if err := a.engine.Start(); err != nil {
		return err
	}
	if a.store.Settings().SystemProxy {
		if err := a.enableSystemProxy(); err != nil {
			return fmt.Errorf("代理已启动，但设置系统代理失败: %w", err)
		}
	}
	if a.store.Settings().GitProxy {
		if err := a.enableGitProxy(); err != nil {
			return fmt.Errorf("代理已启动，但设置 Git 代理失败: %w", err)
		}
	}
	return nil
}

// StopProxy 停止代理。
func (a *App) StopProxy() error {
	if a.sysProxyOnSafe() {
		_ = a.disableSystemProxy()
	}
	if a.store.Settings().GitProxy {
		_ = a.disableGitProxy()
	}
	err := a.engine.Stop()
	a.updateTray()
	return err
}

// SetGitProxy 开关 Git 全局代理（git config --global http.proxy / https.proxy）。
// 开启时若代理正在运行则立即生效，否则在下次启动代理时生效。
func (a *App) SetGitProxy(enabled bool) error {
	a.store.UpdateSettings(func(s *engine.Settings) { s.GitProxy = enabled })
	var err error
	if !enabled {
		err = a.disableGitProxy()
	} else if a.engine.Running() {
		err = a.enableGitProxy()
	}
	a.updateTray()
	return err
}

func (a *App) enableGitProxy() error {
	proxyURL, err := gitproxy.URLFromListen(a.store.Settings().ListenAddr)
	if err != nil {
		return err
	}
	return gitproxy.Set(proxyURL)
}

func (a *App) disableGitProxy() error {
	return gitproxy.Clear()
}

func (a *App) enableSystemProxy() error {
	addr := a.store.Settings().ListenAddr
	if err := setSystemProxy(addr); err != nil {
		return err
	}
	a.sysProxyMu.Lock()
	a.sysProxyOn = true
	a.sysProxyMu.Unlock()
	a.updateTray()
	return nil
}

func (a *App) disableSystemProxy() error {
	err := clearSystemProxy()
	a.sysProxyMu.Lock()
	a.sysProxyOn = false
	a.sysProxyMu.Unlock()
	a.updateTray()
	return err
}

// SelectProfile 切换节点（运行中热切换）。
func (a *App) SelectProfile(id string) error {
	err := a.engine.SelectNode(id)
	a.updateTray()
	return err
}

// SetMode 切换路由模式。
func (a *App) SetMode(mode string) error {
	if a.sysProxyOnSafe() || (a.engine.Running() && a.store.Settings().SystemProxy) {
		// 重启前后保持系统代理状态
		wasSys := a.sysProxyOnSafe()
		err := a.engine.SetMode(mode)
		if wasSys && a.engine.Running() {
			_ = a.enableSystemProxy()
		}
		return err
	}
	return a.engine.SetMode(mode)
}

// UpdateDirectDomains 更新规则模式的直连域名后缀；运行中立即重载引擎生效。
func (a *App) UpdateDirectDomains(domains []string) error {
	clean := make([]string, 0, len(domains))
	seen := map[string]bool{}
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		clean = append(clean, d)
	}
	a.store.UpdateSettings(func(s *engine.Settings) { s.DirectDomains = clean })
	if a.engine.Running() {
		if err := a.engine.Reload(); err != nil {
			return err
		}
		if a.sysProxyOnSafe() {
			_ = a.enableSystemProxy()
		}
		if a.store.Settings().GitProxy {
			_ = a.enableGitProxy()
		}
	}
	a.updateTray()
	return nil
}

// ResetDirectDomains 恢复默认的内置直连域名。
func (a *App) ResetDirectDomains() error {
	return a.UpdateDirectDomains(engine.BuiltinDirectDomains())
}

// SetSmartRoute 开关智能分流（内置国内域名/IP 规则集）；运行中立即重载引擎生效。
func (a *App) SetSmartRoute(enabled bool) error {
	a.store.UpdateSettings(func(s *engine.Settings) { s.SmartRoute = enabled })
	if a.engine.Running() {
		if err := a.engine.Reload(); err != nil {
			return err
		}
		if a.sysProxyOnSafe() {
			_ = a.enableSystemProxy()
		}
		if a.store.Settings().GitProxy {
			_ = a.enableGitProxy()
		}
	}
	a.updateTray()
	return nil
}

// AddProfile 手动添加/编辑节点。ID 为空表示新增。
func (a *App) AddProfile(p engine.Profile) (engine.Profile, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Server == "" || p.Port <= 0 {
		return p, errors.New("请填写服务器地址与端口")
	}
	p.Source = engine.SourceManual
	if p.ID == "" {
		added, err := a.store.AddProfile(p)
		if err != nil {
			return added, err
		}
		if a.engine.Running() {
			_ = a.engine.Reload()
		}
		return added, nil
	}
	if err := a.store.UpdateProfile(p); err != nil {
		return p, err
	}
	if a.engine.Running() {
		_ = a.engine.Reload()
	}
	return p, nil
}

// ImportLink 从一条或多条分享链接导入节点（重复节点自动跳过）。
func (a *App) ImportLink(links string) (int, error) {
	profiles, err := engine.ParseSubscription(links)
	if err != nil {
		return 0, err
	}
	fresh := engine.ImportDedup(a.store.Profiles(), profiles)
	n := 0
	for _, p := range fresh {
		p.Source = engine.SourceManual
		if _, err := a.store.AddProfile(p); err == nil {
			n++
		}
	}
	if n > 0 && a.engine.Running() {
		_ = a.engine.Reload()
	}
	return n, nil
}

// ImportFromURL 从订阅地址导入节点。
func (a *App) ImportFromURL(rawURL, name string) (int, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return 0, errors.New("订阅地址不能为空")
	}
	content, err := engine.FetchSubscription(rawURL)
	if err != nil {
		return 0, err
	}
	profiles, err := engine.ParseSubscription(content)
	if err != nil {
		return 0, err
	}
	if name == "" {
		name = hostFromURL(rawURL)
	}
	added, err := a.store.AddSourceProfiles("sub:"+name, profiles)
	if err != nil {
		return 0, err
	}
	if added > 0 && a.engine.Running() {
		_ = a.engine.Reload()
	}
	return added, nil
}

// RefreshSubscription 重新拉取订阅并替换该来源的节点。
func (a *App) RefreshSubscription(rawURL, name string) (int, error) {
	if name == "" {
		name = hostFromURL(rawURL)
	}
	content, err := engine.FetchSubscription(strings.TrimSpace(rawURL))
	if err != nil {
		return 0, err
	}
	profiles, err := engine.ParseSubscription(content)
	if err != nil {
		return 0, err
	}
	if err := a.store.ReplaceSourceProfiles("sub:"+name, profiles); err != nil {
		return 0, err
	}
	if a.engine.Running() {
		_ = a.engine.Reload()
	}
	return len(profiles), nil
}

func hostFromURL(raw string) string {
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

// RemoveProfile 删除节点。
func (a *App) RemoveProfile(id string) error {
	wasRunning := a.engine.Running()
	if err := a.store.RemoveProfile(id); err != nil {
		return err
	}
	if wasRunning {
		return a.engine.Reload()
	}
	return nil
}

// RenameSource 重命名订阅来源（仅修改显示名称，不影响节点配置）。
func (a *App) RenameSource(source, newName string) error {
	newName = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(newName), "sub:"))
	if newName == "" {
		return errors.New("订阅名称不能为空")
	}
	return a.store.RenameSourceProfiles(source, "sub:"+newName)
}

// RemoveSource 删除某订阅来源的全部节点。
func (a *App) RemoveSource(source string) error {
	wasRunning := a.engine.Running()
	if err := a.store.RemoveProfilesBySource(source); err != nil {
		return err
	}
	if wasRunning {
		return a.engine.Reload()
	}
	return nil
}

// UpdateSettings 更新设置。
func (a *App) UpdateSettings(s engine.Settings) error {
	old := a.store.Settings()
	oldRunning := a.engine.Running()
	// 开机自启动状态变化（或静默启动变化影响自启动命令行）时先同步系统自启动项，
	// 失败则不保存设置，避免设置与实际自启动状态不一致。
	if old.AutoLaunch != s.AutoLaunch || (s.AutoLaunch && old.SilentStart != s.SilentStart) {
		if err := setAutoLaunch(s.AutoLaunch, s.SilentStart); err != nil {
			return err
		}
	}
	a.store.UpdateSettings(func(cur *engine.Settings) {
		*cur = s
	})
	if oldRunning && (old.ListenAddr != s.ListenAddr || old.SmartRoute != s.SmartRoute) {
		// 监听端口或智能分流开关变化需要重启
		if err := a.engine.Reload(); err != nil {
			return err
		}
		if a.sysProxyOnSafe() {
			_ = a.enableSystemProxy()
		}
		if s.GitProxy {
			_ = a.enableGitProxy()
		}
	}
	// 运行中修改「启动代理时自动设置系统代理」：立即联动当前系统代理状态
	if oldRunning && old.SystemProxy != s.SystemProxy {
		if s.SystemProxy {
			_ = a.enableSystemProxy()
		} else if a.sysProxyOnSafe() {
			_ = a.disableSystemProxy()
		}
	}
	a.updateTray()
	return nil
}

// TestDelay 测试节点延迟（毫秒）。
func (a *App) TestDelay(id string) (uint16, error) {
	return a.engine.DelayTest(id)
}

// TestSpeed 测试节点下行速度（字节/秒）。
func (a *App) TestSpeed(id string) (int64, error) {
	bps, err := a.engine.SpeedTest(id)
	if err == nil {
		// 把速度并入已有结果
		res, ok := a.engine.Results.Get(id)
		if !ok {
			res = engine.TestResult{ID: id}
		}
		res.SpeedBps = bps
		res.SpeedTestedAt = time.Now().Unix()
		a.engine.Results.Set(res)
		_ = a.engine.Results.Save()
	}
	return bps, err
}

// TestAllDelays 批量测延迟（仅延迟，不测下行速度）。会通过 test-progress 事件推送进度。
func (a *App) TestAllDelays() (map[string]engine.TestResult, error) {
	return a.engine.TestDelaysWithProgress(nil)
}

// TestAllSpeeds 批量测下行速度（仅对已有可用延迟结果的节点）。会通过 test-progress 事件推送进度。
func (a *App) TestAllSpeeds() (map[string]engine.TestResult, error) {
	return a.engine.TestSpeedsWithProgress(nil)
}

// CancelTest 取消正在进行的批量测速。
func (a *App) CancelTest() {
	a.engine.CancelTest()
}

// SetHideInvalid 设置是否隐藏测速失效的节点。
func (a *App) SetHideInvalid(v bool) {
	a.store.UpdateSettings(func(s *engine.Settings) { s.HideInvalid = v })
}

// SetSortBy 设置节点排序方式：default / delay / speed。
func (a *App) SetSortBy(v string) {
	if v != "default" && v != "delay" && v != "speed" {
		v = "default"
	}
	a.store.UpdateSettings(func(s *engine.Settings) { s.SortBy = v })
}

// SetAutoSwitchBest 开启/关闭自动切换最佳节点。
func (a *App) SetAutoSwitchBest(v bool) {
	a.store.UpdateSettings(func(s *engine.Settings) { s.AutoSwitchBest = v })
}

// SetTheme 设置界面主题：light / dark。
func (a *App) SetTheme(v string) {
	if v != "dark" {
		v = "light"
	}
	a.store.UpdateSettings(func(s *engine.Settings) { s.Theme = v })
}

// GetConnections 返回当前活动连接与最近关闭的连接详情。
func (a *App) GetConnections() engine.ConnectionSnapshot {
	return a.engine.Connections()
}

// CloseConnection 断开指定的活动连接。
func (a *App) CloseConnection(id string) error {
	return a.engine.CloseConnection(id)
}

// CloseAllConnections 断开全部活动连接，返回断开数量。
func (a *App) CloseAllConnections() int {
	return a.engine.CloseAllConnections()
}

// GetLogs 返回最近的日志。
func (a *App) GetLogs() []engine.LogEntry {
	return a.engine.Logs()
}

// ClearLogs 清空日志。
func (a *App) ClearLogs() {
	a.engine.ClearLogs()
}

// OpenConfigFile 生成当前 sing-box 配置文件并在文件管理器中定位。
func (a *App) OpenConfigFile() error {
	path, err := a.engine.WriteConfigFile()
	if err != nil {
		return err
	}
	return revealInFileManager(path)
}

// OpenDataDir 在文件管理器中打开数据目录。
func (a *App) OpenDataDir() {
	_ = openInFileManager(a.store.Dir())
}

// ---------- 检查更新 / 自动更新 ----------

// GetUpdateState 返回当前更新状态（供前端初始化）。
func (a *App) GetUpdateState() UpdateState {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	st := a.updateState
	if st.CurrentVersion == "" {
		st.CurrentVersion = engine.Version
	}
	return st
}

func (a *App) emitUpdateState(st UpdateState) {
	if a.ctx != nil {
		wailsruntime.EventsEmit(a.ctx, "update-state", st)
	}
}

// CheckUpdate 拉取更新清单并比较版本（手动点击或启动自动检查都会调用）。
func (a *App) CheckUpdate() (UpdateState, error) {
	a.updateMu.Lock()
	if a.updateState.Checking {
		st := a.updateState
		a.updateMu.Unlock()
		return st, nil
	}
	a.updateState.Checking = true
	a.updateState.Error = ""
	a.updateState.CurrentVersion = engine.Version
	st := a.updateState
	a.updateMu.Unlock()
	a.emitUpdateState(st)

	info, err := updater.Check(engine.Version)

	a.updateMu.Lock()
	a.updateState.Checking = false
	a.updateState.CheckedAt = time.Now().Unix()
	if err != nil {
		a.updateState.Error = err.Error()
		st = a.updateState
		a.updateMu.Unlock()
		a.emitUpdateState(st)
		return st, err
	}
	sameVersion := a.updateState.LatestVersion == info.LatestVersion
	a.updateState.LatestVersion = info.LatestVersion
	a.updateState.HasUpdate = info.HasUpdate
	a.updateState.Notes = info.Notes
	a.updateState.PublishedAt = info.PublishedAt
	a.updateState.ReleaseURL = info.ReleaseURL
	a.updateState.DownloadURL = info.URL
	a.updateState.SHA256 = info.SHA256
	if !sameVersion || !info.HasUpdate {
		// 目标版本变化或已无更新：丢弃之前下载的暂存状态
		a.updateState.Downloaded = false
		a.updateState.Progress = 0
		a.updateState.DownloadedBytes = 0
		a.updateState.TotalBytes = 0
		a.updateState.StagedPath = ""
	}
	st = a.updateState
	a.updateMu.Unlock()
	a.emitUpdateState(st)
	return st, nil
}

// DownloadUpdate 下载最新版本安装包并做 SHA-256 校验，进度通过 update-state 事件推送。
func (a *App) DownloadUpdate() error {
	a.updateMu.Lock()
	st := a.updateState
	if st.Downloading {
		a.updateMu.Unlock()
		return errors.New("正在下载更新，请稍候")
	}
	if !st.HasUpdate || st.DownloadURL == "" || st.LatestVersion == "" {
		a.updateMu.Unlock()
		return errors.New("没有可用的更新，请先检查更新")
	}
	if st.Downloaded && st.StagedPath != "" {
		if _, err := os.Stat(st.StagedPath); err == nil {
			a.updateMu.Unlock()
			return nil
		}
	}
	if runtime.GOOS != "windows" {
		a.updateMu.Unlock()
		return errors.New("当前平台不支持应用内自动安装，请前往发布页下载")
	}
	a.updateState.Downloading = true
	a.updateState.Downloaded = false
	a.updateState.Progress = 0
	a.updateState.DownloadedBytes = 0
	a.updateState.TotalBytes = 0
	a.updateState.Error = ""
	a.updateState.StagedPath = ""
	a.updateMu.Unlock()
	a.emitUpdateState(a.GetUpdateState())

	name := fmt.Sprintf("cuntrubo-%s-windows-x64.exe", st.LatestVersion)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var lastPct = -1
	var lastEmit time.Time
	path, err := updater.Download(ctx, st.DownloadURL, st.SHA256, updater.UpdateDir(), name, func(done, total int64) {
		a.updateMu.Lock()
		a.updateState.DownloadedBytes = done
		a.updateState.TotalBytes = total
		pct := -1
		if total > 0 {
			pct = int(done * 100 / total)
			if pct > 100 {
				pct = 100
			}
			a.updateState.Progress = pct
		}
		a.updateMu.Unlock()
		// 节流：百分比变化或每 300ms 推送一次
		if pct != lastPct || time.Since(lastEmit) > 300*time.Millisecond {
			lastPct = pct
			lastEmit = time.Now()
			a.emitUpdateState(a.GetUpdateState())
		}
	})

	a.updateMu.Lock()
	a.updateState.Downloading = false
	if err != nil {
		a.updateState.Error = err.Error()
	} else {
		a.updateState.Downloaded = true
		a.updateState.Progress = 100
		a.updateState.StagedPath = path
	}
	a.updateMu.Unlock()
	a.emitUpdateState(a.GetUpdateState())
	return err
}

// InstallUpdate 退出当前进程，由内嵌更新助手替换 exe 并重启新版本（失败自动回滚）。
func (a *App) InstallUpdate() error {
	a.updateMu.Lock()
	st := a.updateState
	a.updateMu.Unlock()
	if !st.Downloaded || st.StagedPath == "" {
		return errors.New("请先下载更新")
	}
	if runtime.GOOS != "windows" {
		return errors.New("当前平台不支持应用内自动安装，请前往发布页下载")
	}
	// 记录代理状态：升级前在运行则新版以 --start-proxy 启动恢复代理 / 系统代理 / Git 代理
	startProxy := a.engine.Running() || a.sysProxyOnSafe()
	a.cleanup()
	err := updater.ApplySelf(updater.InstallOptions{
		NewExe:     st.StagedPath,
		DataDir:    a.store.Dir(),
		Version:    st.LatestVersion,
		SHA256:     st.SHA256,
		StartProxy: startProxy,
	})
	if err != nil {
		if startProxy {
			_ = a.StartProxy()
		}
		return err
	}
	// 给前端返回结果后退出主进程，助手等待本进程退出后再替换 exe
	go func() {
		time.Sleep(400 * time.Millisecond)
		a.Quit()
	}()
	return nil
}

// hasArg 判断命令行参数中是否存在指定开关（如 --silent）。
func hasArg(name string) bool {
	return hasArgIn(os.Args[1:], name)
}

// hasArgIn 在给定参数列表中查找开关，兼容 --silent 与 -silent 两种写法。
func hasArgIn(args []string, name string) bool {
	short := "-" + strings.TrimLeft(name, "-")
	for _, arg := range args {
		if arg == name || arg == short {
			return true
		}
	}
	return false
}

// Quit 退出应用（停止代理并清除系统代理 / Git 代理）。
func (a *App) Quit() {
	a.quitOnce.Do(func() {
		a.cleanup()
		if a.ctx != nil {
			wailsruntime.Quit(a.ctx)
		}
	})
}

func (a *App) sysProxyOnSafe() bool {
	a.sysProxyMu.Lock()
	defer a.sysProxyMu.Unlock()
	return a.sysProxyOn
}
