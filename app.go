package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"cuntrubo/internal/engine"
	"cuntrubo/internal/gitproxy"
)

// App 是暴露给前端的应用对象。
type App struct {
	ctx    context.Context
	store  *engine.Store
	engine *engine.Engine

	sysProxyOn bool
}

// State 是前端需要的完整状态快照。
type State struct {
	Status    engine.Status          `json:"status"`
	Profiles  []engine.ViewProfile   `json:"profiles"` // 已按 hideInvalid/sortBy 处理
	Settings  engine.Settings        `json:"settings"`
	Version   string                 `json:"version"`
	DataDir   string                 `json:"data_dir"`
	SysProxy  bool                   `json:"sys_proxy"`
	GitProxy  bool                   `json:"git_proxy"`     // Git 全局代理当前是否已生效
	GitProxyURL string               `json:"git_proxy_url"` // 当前 Git 全局代理地址（未开启为空）
	Total     int                    `json:"total"` // 全部节点数（未过滤）
	Test      engine.TestProgress    `json:"test"`  // 当前测速进度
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
	}
	a.engine.SetTestUpdateHook(func(p engine.TestProgress) {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "test-progress", p)
		}
	})
	return a, nil
}

func defaultDataDir() (string, error) {
	if v := os.Getenv("CUNTRUBO_HOME"); v != "" {
		return v, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "cuntrubo"), nil
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	// 自动启动代理：上次退出时处于运行状态则直接启动
	s := a.store.Settings()
	if s.AutoStart {
		if err := a.engine.Start(); err == nil {
			if s.SystemProxy {
				_ = a.enableSystemProxy()
			}
			if s.GitProxy {
				_ = a.enableGitProxy()
			}
		}
	}
}

// GetState 返回完整状态。
func (a *App) GetState() State {
	s := a.store.Settings()
	gitURL, _ := gitproxy.Get()
	return State{
		Status:   a.engine.Status(),
		Profiles: a.store.BuildView(a.engine.Results, s.HideInvalid, s.SortBy),
		Settings: s,
		Version:  engine.Version,
		DataDir:  a.store.Dir(),
		SysProxy: a.sysProxyOn,
		GitProxy: gitURL != "",
		GitProxyURL: gitURL,
		Total:    len(a.store.Profiles()),
		Test:     a.engine.TestProgress(),
	}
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
	if a.sysProxyOn {
		_ = a.disableSystemProxy()
	}
	if a.store.Settings().GitProxy {
		_ = a.disableGitProxy()
	}
	return a.engine.Stop()
}

// SetGitProxy 开关 Git 全局代理（git config --global http.proxy / https.proxy）。
// 开启时若代理正在运行则立即生效，否则在下次启动代理时生效。
func (a *App) SetGitProxy(enabled bool) error {
	a.store.UpdateSettings(func(s *engine.Settings) { s.GitProxy = enabled })
	if !enabled {
		return a.disableGitProxy()
	}
	if a.engine.Running() {
		return a.enableGitProxy()
	}
	return nil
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

// SetSystemProxy 开关系统代理（运行中或独立开关均可）。
func (a *App) SetSystemProxy(enabled bool) error {
	a.store.UpdateSettings(func(s *engine.Settings) { s.SystemProxy = enabled })
	if !enabled {
		return a.disableSystemProxy()
	}
	if a.engine.Running() {
		return a.enableSystemProxy()
	}
	return nil
}

func (a *App) enableSystemProxy() error {
	addr := a.store.Settings().ListenAddr
	if err := setSystemProxy(addr); err != nil {
		return err
	}
	a.sysProxyOn = true
	return nil
}

func (a *App) disableSystemProxy() error {
	err := clearSystemProxy()
	a.sysProxyOn = false
	return err
}

// SelectProfile 切换节点（运行中热切换）。
func (a *App) SelectProfile(id string) error {
	return a.engine.SelectNode(id)
}

// SetMode 切换路由模式。
func (a *App) SetMode(mode string) error {
	if a.sysProxyOn || (a.engine.Running() && a.store.Settings().SystemProxy) {
		// 重启前后保持系统代理状态
		wasSys := a.sysProxyOn
		err := a.engine.SetMode(mode)
		if wasSys && a.engine.Running() {
			_ = a.enableSystemProxy()
		}
		return err
	}
	return a.engine.SetMode(mode)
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
	a.store.UpdateSettings(func(cur *engine.Settings) {
		*cur = s
	})
	if old.ListenAddr != s.ListenAddr && oldRunning {
		// 监听端口变化需要重启
		if err := a.engine.Reload(); err != nil {
			return err
		}
		if a.sysProxyOn {
			_ = a.enableSystemProxy()
		}
		if s.GitProxy {
			_ = a.enableGitProxy()
		}
	}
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
		a.engine.Results.Set(res)
		_ = a.engine.Results.Save()
	}
	return bps, err
}

// TestAllDelays 批量测速：全部节点做延迟 + 速度测试。会通过 test-progress 事件推送进度。
func (a *App) TestAllDelays() (map[string]engine.TestResult, error) {
	return a.engine.TestAll(nil)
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

// GetConfig 返回脱敏后的 sing-box 配置。
func (a *App) GetConfig() string {
	return a.engine.ConfigJSON()
}

// OpenDataDir 在文件管理器中打开数据目录。
func (a *App) OpenDataDir() {
	_ = openInFileManager(a.store.Dir())
}

// Quit 退出应用（停止代理并清除系统代理 / Git 代理）。
func (a *App) Quit() {
	if a.sysProxyOn {
		_ = a.disableSystemProxy()
	}
	if a.store.Settings().GitProxy {
		_ = a.disableGitProxy()
	}
	_ = a.engine.Stop()
	if a.ctx != nil {
		wailsruntime.Quit(a.ctx)
	}
}
