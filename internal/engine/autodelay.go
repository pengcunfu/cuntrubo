package engine

import (
	"time"
)

// DefaultAutoDelayInterval 后台实时延迟测试的默认间隔（秒）。
const DefaultAutoDelayInterval = 30

// autoDelayInitialDelay 引擎启动后首次延迟刷新的延迟，等 sing-box 出站就绪。
const autoDelayInitialDelay = 3 * time.Second

// watchAutoDelay 在代理运行期间定时刷新全部节点的延迟。
// 只做延迟测试（单次 204 请求，几乎不耗流量），不做下行测速。
// 间隔取自设置 auto_delay_interval（秒），每轮重新读取，修改设置后下一轮生效；
// <=0 表示关闭（仍按默认间隔醒来检查，重新开启后能及时恢复）。
func (e *Engine) watchAutoDelay(stop <-chan struct{}) {
	timer := time.NewTimer(autoDelayInitialDelay)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
			e.runAutoDelay()
			interval := e.Store.Settings().AutoDelayInterval
			if interval <= 0 {
				interval = DefaultAutoDelayInterval
			}
			timer.Reset(time.Duration(interval) * time.Second)
		}
	}
}

// runAutoDelay 执行一轮后台延迟刷新，并把结果回调给界面。
func (e *Engine) runAutoDelay() {
	if e.Store.Settings().AutoDelayInterval <= 0 || !e.Running() {
		return
	}
	// 正在手动批量测速或自动切换巡检则跳过本轮，避免抢出口
	if e.TestProgress().Running || e.autoBusy.Load() {
		return
	}
	results, err := e.TestDelays(nil)
	if err != nil || len(results) == 0 {
		return
	}
	if e.OnDelayUpdate != nil {
		e.OnDelayUpdate(results)
	}
}
