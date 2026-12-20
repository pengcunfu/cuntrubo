// Package tray 封装 Windows / Linux 系统托盘图标与菜单。
//
// 图标随代理运行状态切换（蓝 = 运行中，灰 = 已停止），
// 右键菜单提供：状态、当前节点、启动/停止代理、系统代理开关、Git 代理开关、显示主窗口、退出。
package tray

import (
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/energye/systray"
)

// Runner 是托盘交互回调集合。所有回调都在独立协程中执行，不会阻塞托盘消息循环。
type Runner struct {
	// OnShow 左键点击图标 / 点击「显示主窗口」时触发。
	OnShow func()
	// OnToggleProxy 点击「启动代理 / 停止代理」时触发。
	OnToggleProxy func()
	// OnToggleSystemProxy 点击「系统代理」勾选项时触发，参数为目标状态。
	OnToggleSystemProxy func(enabled bool)
	// OnToggleGitProxy 点击「Git 代理」勾选项时触发，参数为目标状态。
	OnToggleGitProxy func(enabled bool)
	// OnQuit 点击「退出」时触发（调用方完成清理后退出进程）。
	OnQuit func()
}

// Status 是显示在托盘图标与菜单上的状态快照。
type Status struct {
	Running      bool
	SelectedName string
	Listen       string
	UpRate       int64
	DownRate     int64
	SystemProxy  bool
	GitProxy     bool
}

// Tray 封装托盘图标与菜单。请使用 Start 创建。
type Tray struct {
	r Runner

	mu       sync.Mutex
	applyMu  sync.Mutex // 串行化对 systray 菜单/图标的所有更新
	status   Status
	ready    atomic.Bool
	quitOnce sync.Once

	iconSet bool
	iconOn  bool

	mStatus   *systray.MenuItem
	mNode     *systray.MenuItem
	mToggle   *systray.MenuItem
	mSysProxy *systray.MenuItem
	mGitProxy *systray.MenuItem
}

// Start 启动托盘图标并返回句柄，可随后通过 SetStatus 更新状态。
func Start(r Runner) *Tray {
	t := &Tray{r: r}
	go t.run()
	return t
}

func (t *Tray) run() {
	// 托盘消息循环需要固定在线程上（Windows 的 GetMessage/DispatchMessage 是线程绑定的）。
	runtime.LockOSThread()
	systray.Run(t.onReady, t.onExit)
}

func (t *Tray) onReady() {
	// 左键单击图标显示主窗口，右键弹出菜单（未注册 OnRClick 时 systray 默认弹出）。
	systray.SetOnClick(func(systray.IMenu) {
		t.dispatch(t.r.OnShow)
	})

	t.mStatus = systray.AddMenuItem("已停止", "cuntrubo 状态")
	t.mStatus.Disable()
	t.mNode = systray.AddMenuItem("当前节点: 自动", "当前节点")
	t.mNode.Disable()
	systray.AddSeparator()

	t.mToggle = systray.AddMenuItem("启动代理", "启动 / 停止代理")
	t.mToggle.Click(func() { t.dispatch(t.r.OnToggleProxy) })

	t.mSysProxy = systray.AddMenuItemCheckbox("系统代理", "开关系统代理", false)
	t.mSysProxy.Click(func() { t.toggle(true, t.r.OnToggleSystemProxy) })

	t.mGitProxy = systray.AddMenuItemCheckbox("Git 代理", "开关 Git 全局代理", false)
	t.mGitProxy.Click(func() { t.toggle(false, t.r.OnToggleGitProxy) })

	systray.AddSeparator()
	mShow := systray.AddMenuItem("显示主窗口", "显示主窗口")
	mShow.Click(func() { t.dispatch(t.r.OnShow) })

	mQuit := systray.AddMenuItem("退出", "退出 cuntrubo")
	mQuit.Click(func() { t.dispatch(t.r.OnQuit) })

	st := t.snapshot()
	t.ready.Store(true)
	t.apply(st)
}

func (t *Tray) onExit() {}

func (t *Tray) snapshot() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

// SetStatus 更新托盘状态（图标、提示文字、菜单项）。可在任意协程调用。
func (t *Tray) SetStatus(st Status) {
	t.mu.Lock()
	t.status = st
	t.mu.Unlock()
	if t.ready.Load() {
		t.apply(st)
	}
}

func (t *Tray) apply(st Status) {
	t.applyMu.Lock()
	defer t.applyMu.Unlock()
	t.mu.Lock()
	iconChanged := !t.iconSet || t.iconOn != st.Running
	t.iconSet = true
	t.iconOn = st.Running
	t.mu.Unlock()
	if iconChanged {
		if st.Running {
			systray.SetIcon(iconOn)
		} else {
			systray.SetIcon(iconOff)
		}
	}
	systray.SetTooltip(tooltipText(st))

	if t.mStatus != nil {
		if st.Running {
			t.mStatus.SetTitle("运行中  ↑" + humanRate(st.UpRate) + " ↓" + humanRate(st.DownRate))
		} else {
			t.mStatus.SetTitle("已停止")
		}
	}
	if t.mNode != nil {
		if st.SelectedName != "" {
			t.mNode.SetTitle("当前节点: " + st.SelectedName)
		} else {
			t.mNode.SetTitle("当前节点: 自动")
		}
	}
	if t.mToggle != nil {
		if st.Running {
			t.mToggle.SetTitle("停止代理")
		} else {
			t.mToggle.SetTitle("启动代理")
		}
	}
	setChecked(t.mSysProxy, st.SystemProxy)
	setChecked(t.mGitProxy, st.GitProxy)
}

func tooltipText(st Status) string {
	if !st.Running {
		if st.Listen != "" {
			return "cuntrubo - 已停止 | " + st.Listen
		}
		return "cuntrubo - 已停止"
	}
	s := "cuntrubo - 运行中"
	if st.SelectedName != "" {
		s += " | " + st.SelectedName
	}
	s += " | ↑" + humanRate(st.UpRate) + " ↓" + humanRate(st.DownRate)
	if st.Listen != "" {
		s += " | " + st.Listen
	}
	return s
}

func (t *Tray) dispatch(fn func()) {
	if fn == nil {
		return
	}
	go fn()
}

// toggle 根据当前记录的状态取反后触发回调；勾选显示由随后的 SetStatus 校正。
func (t *Tray) toggle(isSystem bool, fn func(bool)) {
	st := t.snapshot()
	cur := st.GitProxy
	if isSystem {
		cur = st.SystemProxy
	}
	next := !cur
	t.dispatch(func() {
		if fn != nil {
			fn(next)
		}
	})
}

func setChecked(item *systray.MenuItem, checked bool) {
	if item == nil || item.Checked() == checked {
		return
	}
	if checked {
		item.Check()
	} else {
		item.Uncheck()
	}
}

// Stop 移除托盘图标（退出前调用）。
func (t *Tray) Stop() {
	t.quitOnce.Do(func() {
		if t.ready.Load() {
			systray.Quit()
		}
	})
}

func humanRate(n int64) string {
	if n < 0 {
		n = 0
	}
	const unit = 1024
	if n < unit {
		return itoa(n) + " B/s"
	}
	units := []string{"KB/s", "MB/s", "GB/s", "TB/s"}
	v := float64(n) / unit
	i := 0
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return trimFloat(v) + " " + units[i]
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func trimFloat(v float64) string {
	scaled := int64(v*10 + 0.5)
	whole, frac := scaled/10, scaled%10
	if frac == 0 {
		return itoa(whole)
	}
	return itoa(whole) + "." + itoa(frac)
}
