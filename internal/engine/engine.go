package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	"github.com/sagernet/sing-box/common/urltest"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"
)

// Version 应用版本号。
const Version = "0.1.14"

const maxLogLines = 1000

// LogEntry 是供界面展示的一条日志。
type LogEntry struct {
	Time  string `json:"time"`
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// TrafficStats 是当前流量统计。
type TrafficStats struct {
	UpTotal     int64 `json:"up_total"`
	DownTotal   int64 `json:"down_total"`
	UpRate      int64 `json:"up_rate"`   // 字节/秒
	DownRate    int64 `json:"down_rate"` // 字节/秒
	Connections int   `json:"connections"`
}

// Status 是运行状态快照。
type Status struct {
	Running      bool         `json:"running"`
	Mode         string       `json:"mode"`
	Listen       string       `json:"listen"`
	Selected     string       `json:"selected"`
	SelectedName string       `json:"selected_name"`
	StartedAt    string       `json:"started_at"`
	Traffic      TrafficStats `json:"traffic"`
}

// Selector 是 sing-box selector 出站暴露的方法子集。
type Selector interface {
	SelectOutbound(tag string) bool
	Selected(network string) adapter.Outbound
}

// platformWriter 把 sing-box 日志转发到回调与环形缓冲。
type platformWriter struct {
	lines   []LogEntry
	onLog   func(LogEntry)
	mu      sync.Mutex
	levels  [8]log.Level
	_enable bool
}

func (w *platformWriter) WriteMessage(level log.Level, message string) {
	entry := LogEntry{
		Time:  time.Now().Format("15:04:05"),
		Level: levelName(level),
		Msg:   strings.TrimSpace(stripANSI(message)),
	}
	w.mu.Lock()
	w.lines = append(w.lines, entry)
	if len(w.lines) > maxLogLines {
		w.lines = w.lines[len(w.lines)-maxLogLines:]
	}
	cb := w.onLog
	w.mu.Unlock()
	if cb != nil {
		cb(entry)
	}
}

func (w *platformWriter) snapshot() []LogEntry {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]LogEntry, len(w.lines))
	copy(out, w.lines)
	return out
}

func (w *platformWriter) clear() {
	w.mu.Lock()
	w.lines = nil
	w.mu.Unlock()
}

// stripANSI 去掉日志文本中的 ANSI 转义序列（颜色、光标控制等），避免界面显示乱码。
func stripANSI(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) {
			switch s[i+1] {
			case '[': // CSI：参数字节 + 终止字节（0x40-0x7E）
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) {
					i = j
					continue
				}
			case ']': // OSC：直到 BEL 或 ESC \
				j := i + 2
				for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
					j++
				}
				if j < len(s) {
					if s[j] == 0x07 {
						i = j
					} else {
						i = j + 1
					}
					continue
				}
			default: // 其它两字节转义序列
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func levelName(level log.Level) string {
	switch level {
	case log.LevelError, log.LevelFatal, log.LevelPanic:
		return "error"
	case log.LevelWarn:
		return "warn"
	case log.LevelInfo:
		return "info"
	default:
		return "debug"
	}
}

// Engine 管理 sing-box 实例的生命周期与状态。
type Engine struct {
	Store *Store
	// OnLog 每当有日志产生时回调（可选）。
	OnLog func(LogEntry)
	// OnState 状态变化时回调（可选）。
	OnState func(Status)
	// OnDelayUpdate 后台实时延迟刷新完成后回调（可选），参数为本次全部节点的延迟结果。
	OnDelayUpdate func(map[string]TestResult)
	// LogOutput: "" 或 "stderr" 输出到 stderr；文件路径则写入文件（同时仍回调 OnLog）。
	LogOutput string
	// Results 测速结果持久化存储。
	Results *Results

	mu         sync.Mutex
	instance   *box.Box
	cancel     context.CancelFunc
	startedAt  time.Time
	selector   Selector
	outbounds  adapter.OutboundManager
	trafficMgr *trafficcontrol.Manager
	writer     *platformWriter

	traffic   TrafficStats
	prevUp    int64
	prevDown  int64
	watchStop chan struct{}

	autoStop   chan struct{}
	autoCancel context.CancelFunc
	delayStop  chan struct{}
	delayMu    sync.Mutex // 串行化 TestDelays 批次（后台实时刷新与自动切换巡检）

	// 自动切换状态
	autoMu         sync.Mutex
	autoFailCount  int         // 当前节点连续探活失败次数
	autoLastSwitch time.Time   // 上次自动切换时间（用于最小驻留时间）
	autoBusy       atomic.Bool // 自动切换巡检/测速进行中（后台延迟刷新让路）
}

// NewEngine 创建引擎。
func NewEngine(store *Store) *Engine {
	e := &Engine{Store: store}
	e.Results = LoadResults(store.Dir())
	e.writer = &platformWriter{}
	e.writer.onLog = func(entry LogEntry) {
		if e.OnLog != nil {
			e.OnLog(entry)
		}
	}
	return e
}

// Running 是否正在运行。
func (e *Engine) Running() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.instance != nil
}

// Start 按当前配置启动 sing-box。
func (e *Engine) Start() error {
	e.mu.Lock()
	changed, err := e.startLocked()
	var st Status
	if changed {
		st = e.statusLocked()
	}
	e.mu.Unlock()
	if changed {
		e.emitStateSnapshot(st)
	}
	return err
}

// startLocked 在持有 e.mu 时启动引擎，返回是否真正发生了状态变化。
func (e *Engine) startLocked() (changed bool, err error) {
	if e.instance != nil {
		return false, nil
	}
	settings := e.Store.Settings()
	profiles := e.Store.Profiles()

	raw, err := buildConfig(settings, profiles, e.LogOutput, e.Store.Dir())
	if err != nil {
		return false, err
	}
	// 同步落盘一份完整配置，方便排查问题（写入失败不影响启动）
	_ = os.WriteFile(e.ConfigPath(), raw, 0o600)
	ctx := include.Context(context.Background())
	options, err := sjson.UnmarshalExtendedContext[option.Options](ctx, raw)
	if err != nil {
		return false, fmt.Errorf("解析配置失败: %w", err)
	}
	if options.Experimental == nil {
		options.Experimental = &option.ExperimentalOptions{}
	}
	options.Experimental.CacheFile = &option.CacheFileOptions{
		Enabled:   true,
		Path:      e.Store.CachePath(),
		StoreRDRC: true, // 持久化规则集缓存，避免每次启动重新下载
	}

	ctx, cancel := context.WithCancel(ctx)
	instance, err := box.New(box.Options{
		Context:           ctx,
		Options:           options,
		PlatformLogWriter: e.writer,
	})
	if err != nil {
		cancel()
		return false, fmt.Errorf("创建引擎失败: %w", err)
	}
	if err = instance.Start(); err != nil {
		cancel()
		_ = instance.Close()
		return false, fmt.Errorf("启动引擎失败: %w", err)
	}

	e.instance = instance
	e.cancel = cancel
	e.startedAt = time.Now()
	e.outbounds = instance.Outbound()
	e.selector = nil
	if ob, ok := instance.Outbound().Outbound(groupMain); ok {
		if sel, ok := ob.(Selector); ok {
			e.selector = sel
		}
	}
	e.trafficMgr = service.PtrFromContext[trafficcontrol.Manager](ctx)

	// 强制应用当前选中的节点
	if settings.Selected != "" && e.selector != nil {
		if _, ok := e.Store.GetProfile(settings.Selected); ok {
			e.selector.SelectOutbound(nodeTag(settings.Selected))
		}
	}

	e.prevUp, e.prevDown = 0, 0
	e.traffic = TrafficStats{}
	e.watchStop = make(chan struct{})
	go e.watchTraffic(e.watchStop)

	// 启动自动切换巡检（若开启）
	e.autoStop = make(chan struct{})
	autoCtx, autoCancel := context.WithCancel(ctx)
	e.autoCancel = autoCancel
	e.autoMu.Lock()
	e.autoFailCount = 0
	e.autoLastSwitch = time.Time{}
	e.autoMu.Unlock()
	go e.watchAutoSwitch(e.autoStop, autoCtx)

	// 启动后台实时延迟刷新（设置关闭时循环空转）
	e.delayStop = make(chan struct{})
	go e.watchAutoDelay(e.delayStop)

	return true, nil
}

// Stop 停止引擎。
func (e *Engine) Stop() error {
	e.mu.Lock()
	changed, err := e.stopLocked()
	var st Status
	if changed {
		st = e.statusLocked()
	}
	e.mu.Unlock()
	if changed {
		e.emitStateSnapshot(st)
	}
	return err
}

// stopLocked 在持有 e.mu 时停止引擎，返回是否真正发生了状态变化。
func (e *Engine) stopLocked() (changed bool, err error) {
	if e.instance == nil {
		return false, nil
	}
	close(e.watchStop)
	if e.autoStop != nil {
		close(e.autoStop)
		e.autoStop = nil
	}
	if e.autoCancel != nil {
		e.autoCancel()
		e.autoCancel = nil
	}
	if e.delayStop != nil {
		close(e.delayStop)
		e.delayStop = nil
	}
	instance := e.instance
	cancel := e.cancel
	e.instance = nil
	e.cancel = nil
	e.selector = nil
	e.outbounds = nil
	e.trafficMgr = nil
	cancel()
	err = instance.Close()
	return true, err
}

// Reload 重启引擎以应用配置变更。
func (e *Engine) Reload() error {
	e.mu.Lock()
	wasRunning := e.instance != nil
	if wasRunning {
		if _, err := e.stopLocked(); err != nil {
			// 继续尝试启动
		}
	}
	changed, err := e.startLocked()
	var st Status
	if changed || wasRunning {
		st = e.statusLocked()
	}
	e.mu.Unlock()
	if changed || wasRunning {
		e.emitStateSnapshot(st)
	}
	return err
}

// SelectNode 切换当前节点。运行中热切换，不重启。
func (e *Engine) SelectNode(id string) error {
	if id != "" {
		if _, ok := e.Store.GetProfile(id); !ok {
			return errors.New("节点不存在")
		}
	}
	e.Store.UpdateSettings(func(s *Settings) { s.Selected = id })
	e.mu.Lock()
	sel := e.selector
	running := e.instance != nil
	e.mu.Unlock()
	if running {
		if sel != nil && id != "" {
			if !sel.SelectOutbound(nodeTag(id)) {
				return errors.New("切换节点失败：节点不在选择器中")
			}
		} else if id == "" {
			// 清空选中：回到自动选择第一个节点 → 需要重载
			return e.Reload()
		}
		e.emitState()
	}
	return nil
}

// SetMode 设置路由模式：rule / global / direct。运行中会重启引擎。
func (e *Engine) SetMode(mode string) error {
	switch mode {
	case "rule", "global", "direct":
	default:
		return fmt.Errorf("未知模式: %s", mode)
	}
	e.Store.UpdateSettings(func(s *Settings) { s.Mode = mode })
	e.mu.Lock()
	running := e.instance != nil
	e.mu.Unlock()
	if running {
		return e.Reload()
	}
	e.emitState()
	return nil
}

// DelayTest 对指定节点做延迟测试，返回毫秒。结果会写入测速结果存储。
func (e *Engine) DelayTest(id string) (uint16, error) {
	e.mu.Lock()
	obm := e.outbounds
	running := e.instance != nil
	testURL := e.Store.Settings().TestURL
	e.mu.Unlock()
	if !running || obm == nil {
		return 0, errors.New("引擎未运行")
	}
	ob, ok := obm.Outbound(nodeTag(id))
	if !ok {
		return 0, errors.New("节点未加载")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	delay, err := urltest.URLTest(ctx, testURL, ob)
	res := TestResult{ID: id, TestedAt: time.Now().Unix()}
	if err != nil {
		res.Err = shortErr(err)
		e.storeDelayResult(res, true) // 保留上次速度
		_ = e.Results.Save()
		return 0, err
	}
	if delay == 0 {
		// URLTest 成功但耗时不足 1ms（本地/极快链路）时返回 0，按 1ms 处理
		delay = 1
	}
	res.OK = true
	res.DelayMs = int(delay)
	e.storeDelayResult(res, true) // 保留上次速度
	_ = e.Results.Save()
	return delay, nil
}

// ConfigPath 返回生成的 sing-box 配置文件路径。
func (e *Engine) ConfigPath() string {
	return filepath.Join(e.Store.Dir(), "config.json")
}

// WriteConfigFile 按当前设置与节点生成完整配置并写入配置文件，返回文件路径。
func (e *Engine) WriteConfigFile() (string, error) {
	raw, err := buildConfig(e.Store.Settings(), e.Store.Profiles(), e.LogOutput, e.Store.Dir())
	if err != nil {
		return "", err
	}
	path := e.ConfigPath()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// ConfigJSON 返回当前生成的 sing-box 配置（脱敏）。
func (e *Engine) ConfigJSON() string {
	raw, err := buildConfig(e.Store.Settings(), e.Store.Profiles(), e.LogOutput, e.Store.Dir())
	if err != nil {
		return "{}"
	}
	masked, err := maskConfigJSON(raw)
	if err != nil {
		return string(raw)
	}
	return string(masked)
}

// maskConfigJSON 把配置中的敏感字段值替换为 ******。
func maskConfigJSON(raw []byte) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	maskSecrets(m)
	return json.MarshalIndent(m, "", "  ")
}

// ValidateRawConfig 校验配置能否被 sing-box 解析。
func ValidateRawConfig(raw []byte) error {
	ctx := include.Context(context.Background())
	_, err := sjson.UnmarshalExtendedContext[option.Options](ctx, raw)
	return err
}

func maskSecrets(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			switch k {
			case "password", "uuid", "public_key", "private_key":
				if s, ok := val.(string); ok && s != "" {
					t[k] = "******"
				}
			default:
				maskSecrets(val)
			}
		}
	case []any:
		for _, item := range t {
			maskSecrets(item)
		}
	}
}

// Logs 返回缓存的日志。
func (e *Engine) Logs() []LogEntry {
	return e.writer.snapshot()
}

// ClearLogs 清空日志。
func (e *Engine) ClearLogs() {
	e.writer.clear()
}

// Traffic 返回流量统计快照。
func (e *Engine) Traffic() TrafficStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.traffic
}

// Status 返回状态快照。
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.statusLocked()
}

func (e *Engine) statusLocked() Status {
	settings := e.Store.Settings()
	st := Status{
		Running:  e.instance != nil,
		Mode:     settings.Mode,
		Listen:   settings.ListenAddr,
		Selected: settings.Selected,
		Traffic:  e.traffic,
	}
	if p, ok := e.Store.GetProfile(settings.Selected); ok {
		st.SelectedName = p.Name
	}
	if !e.startedAt.IsZero() && e.instance != nil {
		st.StartedAt = e.startedAt.Format("2006-01-02 15:04:05")
	}
	return st
}

func (e *Engine) emitState() {
	if e.OnState == nil {
		return
	}
	e.mu.Lock()
	st := e.statusLocked()
	e.mu.Unlock()
	e.OnState(st)
}

// emitStateSnapshot 在锁外触发 OnState 回调，避免回调重入查询引擎状态时死锁。
func (e *Engine) emitStateSnapshot(st Status) {
	if e.OnState == nil {
		return
	}
	e.OnState(st)
}

// watchTraffic 每秒采样一次流量。
func (e *Engine) watchTraffic(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			e.mu.Lock()
			mgr := e.trafficMgr
			if mgr == nil {
				e.mu.Unlock()
				continue
			}
			up, down := mgr.Total()
			conns := mgr.ConnectionsLen()
			e.traffic = TrafficStats{
				UpTotal:     up,
				DownTotal:   down,
				UpRate:      maxInt64(0, up-e.prevUp),
				DownRate:    maxInt64(0, down-e.prevDown),
				Connections: conns,
			}
			e.prevUp, e.prevDown = up, down
			traffic := e.traffic
			e.mu.Unlock()
			if e.OnState != nil {
				_ = traffic
				e.emitState()
			}
		}
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
