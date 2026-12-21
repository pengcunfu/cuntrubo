package engine

import (
	"context"
	"fmt"
	"maps"
	"math"
	"sort"
	"time"

	"github.com/sagernet/sing-box/log"
)

const (
	// 自动切换采用「两级」策略：
	//   1. 健康探活：每 15 秒轻量探测当前节点，连续失败 2 次立即故障切换；
	//   2. 定时巡检：按设置间隔全量巡检，结合延迟与速度综合评分择优切换。
	autoSwitchInitialProbeDelay  = 10 * time.Second
	autoSwitchProbeInterval      = 15 * time.Second
	autoSwitchProbeTimeout       = 4 * time.Second
	autoSwitchProbeFailThreshold = 2
	// autoSwitchProbeFreshAge 最近刚测过的成功结果可直接复用，避免与后台延迟刷新重复探测。
	autoSwitchProbeFreshAge = 5 * time.Second

	// autoSwitchInitialDelay 启动后首次定时巡检的延迟。
	autoSwitchInitialDelay = 20 * time.Second
	// autoSwitchSpeedTTL 速度数据的有效期：超过该时间的速度数据不再参与比较。
	autoSwitchSpeedTTL = 30 * time.Minute
	// autoSwitchDelayReuse 延迟结果复用时间：60 秒内的结果直接复用，避免与后台实时刷新重复全量测试。
	autoSwitchDelayReuse = 60 * time.Second

	// autoSwitchSpeedCandidates 每轮巡检刷新速度的「延迟最优」候选数。
	autoSwitchSpeedCandidates = 3
	// autoSwitchSpeedHistoryCandidates 另外刷新「历史速度最快」的候选数，避免漏掉高带宽但延迟稍高的节点。
	autoSwitchSpeedHistoryCandidates = 2
	// autoSwitchMaxSpeedTests 每轮巡检最多补测速度的节点数（顺序执行，避免互相抢带宽）。
	autoSwitchMaxSpeedTests = 5

	// 综合质量评分权重：速度占主导，延迟次之（几何加权）。
	autoSwitchQualitySpeedWeight = 0.7
	autoSwitchQualityDelayWeight = 0.3
	// autoSwitchScoreGain 切换所需的综合评分提升比例（15%）。
	autoSwitchScoreGain = 1.15
	// autoSwitchSpeedTolerance 延迟显著改善时允许的速度波动（不低于当前速度的 90%）。
	autoSwitchSpeedTolerance = 0.9
	// autoSwitchDelayGain 延迟切换所需的最低延迟降低比例（降低 25%）。
	autoSwitchDelayGain = 0.75
	// autoSwitchDelayMinDiff 延迟切换的最小绝对差值（毫秒）。
	autoSwitchDelayMinDiff = 15
	// autoSwitchCurFailRetries 当前节点延迟测试失败后的重试次数，避免瞬时失败误切换。
	autoSwitchCurFailRetries = 2
	// autoSwitchMinDwell 自动切换后的最小驻留时间，防止在相近节点之间来回切换。
	autoSwitchMinDwell = 5 * time.Minute

	// autoSwitchFailoverCandidates 故障切换时最多探测的候选节点数。
	autoSwitchFailoverCandidates = 5
	// autoSwitchFailoverConcurrency 故障切换探测并发数。
	autoSwitchFailoverConcurrency = 3
)

// watchAutoSwitch 运行自动切换调度循环：
//   - 健康探活定时器：快速发现当前节点失效并故障切换；
//   - 巡检定时器：按 auto_switch_interval 周期优化最佳节点。
func (e *Engine) watchAutoSwitch(stop <-chan struct{}, ctx context.Context) {
	probeTimer := time.NewTimer(autoSwitchInitialProbeDelay)
	patrolTimer := time.NewTimer(autoSwitchInitialDelay)
	defer probeTimer.Stop()
	defer patrolTimer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-probeTimer.C:
			e.runAutoHealthCheck(ctx)
			probeTimer.Reset(autoSwitchProbeInterval)
		case <-patrolTimer.C:
			e.runAutoSwitch(ctx)
			interval := e.Store.Settings().AutoSwitchInterval
			if interval <= 0 {
				interval = 10
			}
			patrolTimer.Reset(time.Duration(interval) * time.Minute)
		}
	}
}

// runAutoHealthCheck 对当前节点做轻量健康探活；连续失败达到阈值时立即故障切换。
func (e *Engine) runAutoHealthCheck(ctx context.Context) {
	settings := e.Store.Settings()
	if !settings.AutoSwitchBest || !e.Running() || e.TestProgress().Running || ctx.Err() != nil {
		return
	}
	cur := settings.Selected
	if cur == "" {
		return
	}
	// 后台实时刷新/巡检刚测过且成功，直接复用，不重复探测
	now := time.Now().Unix()
	if res, ok := e.Results.Get(cur); ok && res.OK && res.TestedAt > 0 &&
		now-res.TestedAt <= int64(autoSwitchProbeFreshAge/time.Second) {
		e.resetAutoFail()
		return
	}

	res, ok := e.probeNodeDelay(ctx, cur, autoSwitchProbeTimeout)
	if !ok {
		return
	}
	if res.OK {
		e.resetAutoFail()
		return
	}
	n := e.bumpAutoFail()
	if n < autoSwitchProbeFailThreshold {
		e.logWarn(fmt.Sprintf("自动切换: 当前节点探活失败（%d/%d）: %s", n, autoSwitchProbeFailThreshold, res.Err))
		return
	}
	e.logWarn("自动切换: 当前节点连续探活失败，尝试故障切换")
	// 标记当前节点失效并落盘，便于界面与后续巡检看到最新状态
	failed := TestResult{
		ID:       cur,
		OK:       false,
		Err:      res.Err,
		TestedAt: time.Now().Unix(),
	}
	if failed.Err == "" {
		failed.Err = "探活失败"
	}
	e.storeDelayResult(failed, true)
	_ = e.Results.Save()
	e.failoverFrom(ctx, cur)
}

// probeNodeDelay 探测单个节点延迟并把结果合并写入 Results（与延迟批次串行，避免互相覆盖）。
// 返回 ok=false 表示引擎未运行/节点不存在，未做探测。
func (e *Engine) probeNodeDelay(ctx context.Context, id string, timeout time.Duration) (TestResult, bool) {
	e.mu.Lock()
	obm := e.outbounds
	running := e.instance != nil
	testURL := e.Store.Settings().TestURL
	e.mu.Unlock()
	if !running || obm == nil {
		return TestResult{}, false
	}
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	e.delayMu.Lock()
	res := e.testDelayOneTimeout(ctx, obm, id, testURL, timeout)
	stored := e.storeDelayResult(res, true)
	e.delayMu.Unlock()
	return stored, true
}

// failoverFrom 当前节点失效时，从候选节点中探测并切换到最优的可用节点。
func (e *Engine) failoverFrom(ctx context.Context, cur string) {
	settings := e.Store.Settings()
	if !settings.AutoSwitchBest || ctx.Err() != nil {
		return
	}
	e.mu.Lock()
	obm := e.outbounds
	running := e.instance != nil
	e.mu.Unlock()
	if !running || obm == nil {
		return
	}
	testURL := settings.TestURL
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	now := time.Now().Unix()

	type candidate struct {
		id       string
		ok       bool
		hasSpeed bool
		quality  float64
		delay    int
	}
	cands := make([]candidate, 0, len(e.Store.Sorted()))
	for _, p := range e.Store.Sorted() {
		if p.ID == cur {
			continue
		}
		c := candidate{id: p.ID}
		if res, ok := e.Results.Get(p.ID); ok {
			c.ok = res.OK
			if res.OK {
				c.delay = effectiveDelay(res)
				c.hasSpeed = speedFresh(res, now)
				c.quality = nodeQuality(res, now)
			}
		}
		cands = append(cands, c)
	}
	if len(cands) == 0 {
		e.logWarn("自动切换: 没有其他候选节点")
		return
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.ok != b.ok {
			return a.ok
		}
		if !a.ok {
			return false
		}
		if a.hasSpeed != b.hasSpeed {
			return a.hasSpeed
		}
		if a.hasSpeed && a.quality != b.quality {
			return a.quality > b.quality
		}
		return a.delay < b.delay
	})
	if len(cands) > autoSwitchFailoverCandidates {
		cands = cands[:autoSwitchFailoverCandidates]
	}

	probes := make([]TestResult, len(cands))
	runPool(ctx, len(cands), autoSwitchFailoverConcurrency, func(i int) {
		if ctx.Err() != nil {
			return
		}
		res := e.testDelayOneTimeout(ctx, obm, cands[i].id, testURL, autoSwitchProbeTimeout)
		if !res.OK {
			return
		}
		// 若该节点有仍有效的历史速度数据，一并保留用于择优
		if old, ok := e.Results.Get(cands[i].id); ok && speedFresh(old, now) {
			res.SpeedBps = old.SpeedBps
			res.SpeedTestedAt = old.SpeedTestedAt
			res.SpeedEWMA = old.SpeedEWMA
		}
		probes[i] = e.storeDelayResult(res, true)
	})

	var best TestResult
	found := false
	bestNow := time.Now().Unix()
	for i := range probes {
		res := probes[i]
		if !res.OK {
			continue
		}
		if !found || autoSwitchBetter(res, best, bestNow) {
			best = res
			found = true
		}
	}
	if !found {
		e.logWarn("自动切换: 故障切换失败，没有可用节点")
		return // 保留失败计数，下轮探活继续尝试
	}
	if ctx.Err() != nil {
		return
	}
	latest := e.Store.Settings()
	if !latest.AutoSwitchBest {
		return
	}
	if latest.Selected != cur {
		// 探测期间用户已手动切换节点，不覆盖用户选择
		return
	}
	if err := e.SelectNode(best.ID); err != nil {
		e.logWarn("自动切换: 故障切换失败: ", err.Error())
		return
	}
	e.resetAutoFail()
	e.noteAutoSwitch()
	_ = e.Results.Save()
	if p, ok := e.Store.GetProfile(best.ID); ok {
		e.logInfo(fmt.Sprintf("自动切换: 当前节点失效，已故障切换到 %s（%dms，%s）",
			p.Name, effectiveDelay(best), FormatSpeed(effectiveSpeed(best))))
	}
}

// runAutoSwitch 执行一次定时巡检：刷新延迟与候选速度，按综合质量评分择优切换。
func (e *Engine) runAutoSwitch(ctx context.Context) {
	settings := e.Store.Settings()
	if !settings.AutoSwitchBest || !e.Running() || ctx.Err() != nil {
		return
	}
	// 正在批量测速则跳过本轮
	if e.TestProgress().Running {
		return
	}
	// 同一时间只跑一轮巡检
	if !e.autoBusy.CompareAndSwap(false, true) {
		return
	}
	defer e.autoBusy.Store(false)

	e.logInfo("自动切换: 开始巡检最佳节点")

	// 复用短时间内已测过的延迟结果，只补测缺失或过期的节点
	results, err := e.collectPatrolDelays(ctx)
	if err != nil {
		e.logWarn("自动切换: 巡检失败: ", err.Error())
		return
	}

	cur := settings.Selected
	// 当前节点延迟测试失败时先重试，排除瞬时抖动；仍失败才认为已失效
	if cur != "" {
		if res, ok := results[cur]; !ok || !res.OK {
			for range autoSwitchCurFailRetries {
				if ctx.Err() != nil {
					return
				}
				res, ok := e.probeNodeDelay(ctx, cur, autoSwitchProbeTimeout)
				if !ok {
					break
				}
				results[cur] = res
				if res.OK {
					break
				}
			}
		}
	}

	// 可用节点按平滑延迟从低到高排序
	ordered := make([]string, 0, len(results))
	for _, p := range e.Store.Sorted() {
		if res, ok := results[p.ID]; ok && res.OK {
			ordered = append(ordered, p.ID)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := effectiveDelay(results[ordered[i]]), effectiveDelay(results[ordered[j]])
		if a != b {
			return a < b
		}
		return ordered[i] < ordered[j]
	})
	if len(ordered) == 0 {
		e.logWarn("自动切换: 没有可用节点")
		return
	}

	// 对候选节点补测速度（顺序执行，避免并发测速互相抢带宽导致数值失真）
	e.refreshCandidateSpeeds(ctx, results, ordered, cur)

	now := time.Now().Unix()

	// 选出最佳：从当前节点（若可用）开始比较，结果相同时保留当前节点，避免随机切换
	best := results[ordered[0]]
	if curRes, ok := results[cur]; ok && curRes.OK {
		best = curRes
	}
	for _, id := range ordered {
		res := results[id]
		if autoSwitchBetter(res, best, now) {
			best = res
		}
	}

	if cur == best.ID {
		e.logInfo(fmt.Sprintf("自动切换: 当前节点已是最佳（%dms，%s）",
			effectiveDelay(best), FormatSpeed(effectiveSpeed(best))))
		return
	}

	curRes, curHas := results[cur]
	failed := cur == "" || !curHas || !curRes.OK
	if !failed && !shouldSwitchBest(best, curRes, now) {
		return
	}
	if !failed && e.withinAutoSwitchDwell(time.Now()) {
		e.logInfo("自动切换: 距上次切换不足 5 分钟，暂缓切换")
		return
	}
	if ctx.Err() != nil {
		return
	}
	latest := e.Store.Settings()
	if !latest.AutoSwitchBest {
		return
	}
	if latest.Selected != cur {
		// 巡检期间用户已手动切换节点，不覆盖用户选择
		e.logInfo("自动切换: 节点已被手动切换，跳过本轮")
		return
	}
	if err := e.SelectNode(best.ID); err != nil {
		e.logWarn("自动切换: 切换失败: ", err.Error())
		return
	}
	e.noteAutoSwitch()
	if p, ok := e.Store.GetProfile(best.ID); ok {
		e.logInfo(fmt.Sprintf("自动切换: 已切换到 %s（%dms，%s）",
			p.Name, effectiveDelay(best), FormatSpeed(effectiveSpeed(best))))
	}
}

// collectPatrolDelays 收集巡检所需的延迟结果：60 秒内测过的结果直接复用，
// 其余节点补测一次延迟（与后台实时延迟刷新共享 delayMu，避免重复全量测试）。
func (e *Engine) collectPatrolDelays(ctx context.Context) (map[string]TestResult, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	now := time.Now().Unix()
	profiles := e.Store.Sorted()
	cached := make(map[string]TestResult, len(profiles))
	var stale []string
	for _, p := range profiles {
		if res, ok := e.Results.Get(p.ID); ok && res.TestedAt > 0 && res.TestedAt <= now &&
			now-res.TestedAt <= int64(autoSwitchDelayReuse/time.Second) {
			cached[p.ID] = res
		} else {
			stale = append(stale, p.ID)
		}
	}
	if len(stale) > 0 {
		fresh, err := e.TestDelays(stale)
		if err != nil {
			return nil, err
		}
		maps.Copy(cached, fresh)
	}
	return cached, nil
}

// refreshCandidateSpeeds 对当前节点、延迟最优候选与历史速度最快候选补测下行速度，
// 只处理速度数据缺失或超过 autoSwitchSpeedTTL 的节点；速度测试顺序执行以保证结果准确。
func (e *Engine) refreshCandidateSpeeds(ctx context.Context, results map[string]TestResult, ordered []string, cur string) {
	need := pickSpeedCandidates(results, ordered, cur, time.Now().Unix())
	if len(need) == 0 {
		return
	}

	e.mu.Lock()
	obm := e.outbounds
	running := e.instance != nil
	e.mu.Unlock()
	if !running || obm == nil {
		return
	}
	speedURL := e.Store.Settings().SpeedTestURL
	if speedURL == "" {
		speedURL = DefaultSpeedTestURL
	}
	testURL := e.Store.Settings().TestURL
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}

	changed := false
	for _, id := range need {
		if ctx.Err() != nil {
			break
		}
		// 用户手动批量测速优先，避免抢带宽与结果互相覆盖
		if e.TestProgress().Running {
			break
		}
		if !e.Store.Settings().AutoSwitchBest {
			break
		}
		ob, ok := obm.Outbound(nodeTag(id))
		if !ok {
			continue
		}
		sctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		bps, err := speedTestVia(sctx, ob, speedURL, speedTestDuration, speedTestMaxBytes)
		cancel()
		res := results[id]
		if err != nil || bps <= 0 {
			// 测速失败可能是节点失效，也可能只是瞬时抖动：再探测一次延迟确认。
			if ctx.Err() != nil {
				break
			}
			check := e.testDelayOneTimeout(ctx, obm, id, testURL, autoSwitchProbeTimeout)
			check = e.storeDelayResult(check, true)
			if check.OK {
				// 节点仍可用，仅让旧速度数据失效，避免继续依据陈旧速度决策
				e.Results.Update(id, func(stored *TestResult) {
					stored.SpeedTestedAt = 0
				})
				check.SpeedTestedAt = 0
			}
			results[id] = check
			changed = true
			continue
		}
		at := time.Now().Unix()
		stored := e.storeSpeedResult(id, bps, at)
		res.SpeedBps = stored.SpeedBps
		res.SpeedTestedAt = stored.SpeedTestedAt
		res.SpeedEWMA = stored.SpeedEWMA
		results[id] = res
		changed = true
	}
	if changed {
		_ = e.Results.Save()
	}
}

// pickSpeedCandidates 选择本轮需要补测速度的节点（顺序即测速顺序）：
// 当前节点优先，其次延迟最优的若干候选，再其次历史上速度最快的若干候选；
// 已有有效速度数据的节点不重复测，总数不超过 autoSwitchMaxSpeedTests。
func pickSpeedCandidates(results map[string]TestResult, ordered []string, cur string, now int64) []string {
	need := make([]string, 0, autoSwitchMaxSpeedTests)
	seen := make(map[string]bool, autoSwitchMaxSpeedTests+1)

	add := func(id string) bool {
		if len(need) >= autoSwitchMaxSpeedTests || id == "" || seen[id] {
			return false
		}
		res, ok := results[id]
		if !ok || !res.OK || speedFresh(res, now) {
			return false
		}
		seen[id] = true
		need = append(need, id)
		return true
	}

	// 当前节点优先刷新
	add(cur)
	// 延迟最优的若干候选
	addedDelay := 0
	for _, id := range ordered {
		if addedDelay >= autoSwitchSpeedCandidates || len(need) >= autoSwitchMaxSpeedTests {
			break
		}
		if add(id) {
			addedDelay++
		}
	}
	// 历史上速度最快的若干节点（延迟不一定最低，避免漏掉高带宽节点）
	if len(need) < autoSwitchMaxSpeedTests {
		hist := make([]string, 0, len(ordered))
		for _, id := range ordered {
			res := results[id]
			if res.OK && effectiveSpeed(res) > 0 && !seen[id] && !speedFresh(res, now) {
				hist = append(hist, id)
			}
		}
		sort.SliceStable(hist, func(i, j int) bool {
			return effectiveSpeed(results[hist[i]]) > effectiveSpeed(results[hist[j]])
		})
		for i, id := range hist {
			if i >= autoSwitchSpeedHistoryCandidates || len(need) >= autoSwitchMaxSpeedTests {
				break
			}
			seen[id] = true
			need = append(need, id)
		}
	}
	return need
}

// speedFresh 判断结果中的速度数据是否仍然有效（存在且未超过有效期）。
func speedFresh(res TestResult, now int64) bool {
	if !res.OK || res.SpeedBps <= 0 || res.SpeedTestedAt <= 0 {
		return false
	}
	if res.SpeedTestedAt > now {
		return true
	}
	return now-res.SpeedTestedAt <= int64(autoSwitchSpeedTTL/time.Second)
}

// effectiveDelay 返回用于比较的延迟：优先使用平滑延迟，旧数据回退到原始延迟。
func effectiveDelay(res TestResult) int {
	if res.DelayEWMA > 0 {
		return int(math.Round(res.DelayEWMA))
	}
	return res.DelayMs
}

// effectiveSpeed 返回用于比较的速度：优先使用平滑速度，旧数据回退到原始速度。
func effectiveSpeed(res TestResult) int64 {
	if res.SpeedEWMA > 0 {
		return res.SpeedEWMA
	}
	return res.SpeedBps
}

// nodeQuality 计算节点综合质量评分（越高越好）：
//   - 有有效速度数据时：速度（MB/s）^0.7 / (延迟/100ms)^0.3，速度占主导、延迟次之；
//   - 无有效速度数据时：仅按延迟评分（1/延迟），只用于同类节点间比较。
func nodeQuality(res TestResult, now int64) float64 {
	delay := float64(effectiveDelay(res))
	if delay < 1 {
		delay = 1
	}
	if !speedFresh(res, now) {
		return 1 / delay
	}
	speedMB := float64(effectiveSpeed(res)) / (1024 * 1024)
	if speedMB < 0.01 {
		speedMB = 0.01
	}
	delayRef := delay / 100
	if delayRef < 0.1 {
		delayRef = 0.1
	}
	return math.Pow(speedMB, autoSwitchQualitySpeedWeight) / math.Pow(delayRef, autoSwitchQualityDelayWeight)
}

// autoSwitchBetter 判断 a 是否严格优于 b（不含切换滞回）：
// 可用优先；有有效速度数据的优先于没有的；都有有效速度时按综合质量评分比较；
// 否则（或评分相同）延迟更低者优先。
func autoSwitchBetter(a, b TestResult, now int64) bool {
	if !b.OK {
		return a.OK
	}
	if !a.OK {
		return false
	}
	af, bf := speedFresh(a, now), speedFresh(b, now)
	if af != bf {
		return af
	}
	if af {
		aq, bq := nodeQuality(a, now), nodeQuality(b, now)
		if aq != bq {
			return aq > bq
		}
	}
	return effectiveDelay(a) < effectiveDelay(b)
}

// delaySignificantlyBetter 判断 best 的延迟相对 cur 是否显著更优：
// 需同时满足降低比例（<= 75%）与最小绝对差值（>= 15ms）。
func delaySignificantlyBetter(best, cur int) bool {
	if best <= 0 || cur <= 0 {
		return false
	}
	diff := cur - best
	return diff >= autoSwitchDelayMinDiff && float64(best) <= float64(cur)*autoSwitchDelayGain
}

// shouldSwitchBest 判断最佳节点相对当前节点是否值得切换：
//   - 当前节点失效：直接切换；
//   - 双方都有有效速度：综合评分提升 >= 15%，或延迟显著改善且速度未明显下降（>= 90%）；
//   - 仅一方有有效速度：有速度数据的一方优先；
//   - 都没有速度：要求延迟显著改善（降低 25% 且至少 15ms）。
func shouldSwitchBest(best, cur TestResult, now int64) bool {
	if !cur.OK {
		return true
	}
	bf, cf := speedFresh(best, now), speedFresh(cur, now)
	if bf && cf {
		bq, cq := nodeQuality(best, now), nodeQuality(cur, now)
		if bq >= cq*autoSwitchScoreGain {
			return true
		}
		return float64(effectiveSpeed(best)) >= float64(effectiveSpeed(cur))*autoSwitchSpeedTolerance &&
			delaySignificantlyBetter(effectiveDelay(best), effectiveDelay(cur))
	}
	if bf != cf {
		return bf
	}
	return delaySignificantlyBetter(effectiveDelay(best), effectiveDelay(cur))
}

// resetAutoFail 重置当前节点连续探活失败计数。
func (e *Engine) resetAutoFail() {
	e.autoMu.Lock()
	e.autoFailCount = 0
	e.autoMu.Unlock()
}

// bumpAutoFail 增加并返回当前节点连续探活失败次数。
func (e *Engine) bumpAutoFail() int {
	e.autoMu.Lock()
	e.autoFailCount++
	n := e.autoFailCount
	e.autoMu.Unlock()
	return n
}

// noteAutoSwitch 记录自动切换时间，用于最小驻留时间判断。
func (e *Engine) noteAutoSwitch() {
	e.autoMu.Lock()
	e.autoLastSwitch = time.Now()
	e.autoMu.Unlock()
}

// withinAutoSwitchDwell 判断是否处于自动切换后的最小驻留时间内。
func (e *Engine) withinAutoSwitchDwell(now time.Time) bool {
	e.autoMu.Lock()
	defer e.autoMu.Unlock()
	return !e.autoLastSwitch.IsZero() && now.Sub(e.autoLastSwitch) < autoSwitchMinDwell
}

func (e *Engine) logInfo(args ...any) {
	e.writer.WriteMessage(log.LevelInfo, fmt.Sprint(args...))
}

func (e *Engine) logWarn(args ...any) {
	e.writer.WriteMessage(log.LevelWarn, fmt.Sprint(args...))
}
