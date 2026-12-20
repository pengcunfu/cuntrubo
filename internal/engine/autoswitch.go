package engine

import (
	"fmt"
	"time"

	"github.com/sagernet/sing-box/log"
)

// watchAutoSwitch 定时巡检最佳节点：开启 auto_switch_best 时，周期性全量测速，
// 如果当前选中节点不是最佳（或当前节点已失效），自动切换到最佳节点。
func (e *Engine) watchAutoSwitch(stop <-chan struct{}) {
	// 启动后延迟 20 秒做首次巡检，之后按设置的间隔重复
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
			e.runAutoSwitch()
			interval := e.Store.Settings().AutoSwitchInterval
			if interval <= 0 {
				interval = 10
			}
			timer.Reset(time.Duration(interval) * time.Minute)
		}
	}
}

// runAutoSwitch 执行一次自动切换巡检。
func (e *Engine) runAutoSwitch() {
	settings := e.Store.Settings()
	if !settings.AutoSwitchBest || !e.Running() {
		return
	}
	// 正在批量测速则跳过本轮
	if e.TestProgress().Running {
		return
	}
	e.logInfo("自动切换: 开始巡检最佳节点")

	// 快速延迟巡检（不做速度测试，避免耗时过长）
	results, err := e.TestDelays(nil)
	if err != nil {
		e.logWarn("自动切换: 巡检失败: ", err.Error())
		return
	}

	// 选出最佳：有历史速度数据时按速度优先，否则按延迟最低
	var best TestResult
	found := false
	merged := map[string]TestResult{}
	for id, res := range results {
		if !res.OK {
			continue
		}
		// 合并历史速度数据（延迟是刚测的，速度沿用上次全量测速的）
		if old, ok := e.Results.Get(id); ok && old.SpeedBps > 0 {
			res.SpeedBps = old.SpeedBps
		}
		merged[id] = res
		if !found || resBetter(res, best) {
			best = res
			found = true
		}
	}
	if !found {
		e.logWarn("自动切换: 没有可用节点")
		return
	}

	cur := e.Store.Settings().Selected
	curRes, curHas := results[cur]
	if cur == best.ID {
		e.logInfo("自动切换: 当前节点已是最佳（", best.DelayMs, "ms）")
		return
	}
	shouldSwitch := cur == "" || !curHas || !curRes.OK || resBetter(best, curRes)
	if !shouldSwitch {
		return
	}
	if err := e.SelectNode(best.ID); err != nil {
		e.logWarn("自动切换: 切换失败: ", err.Error())
		return
	}
	if p, ok := e.Store.GetProfile(best.ID); ok {
		e.logInfo(fmt.Sprintf("自动切换: 已切换到 %s（%dms，%s）", p.Name, best.DelayMs, FormatSpeed(best.SpeedBps)))
	}
}

func (e *Engine) logInfo(args ...any) {
	e.writer.WriteMessage(log.LevelInfo, fmt.Sprint(args...))
}

func (e *Engine) logWarn(args ...any) {
	e.writer.WriteMessage(log.LevelWarn, fmt.Sprint(args...))
}
