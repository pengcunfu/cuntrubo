package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
)

// 测速并发默认值：延迟测试很轻（单次 HEAD 请求），可以开高并发；
// 下行测速每个节点要拉 2 秒数据，并发过高会互相抢带宽导致数值失真。
const (
	DefaultDelayTestConcurrency = 64
	DefaultSpeedTestConcurrency = 16

	maxTestConcurrency = 512
)

// 两级流水线：延迟并发测完后，通过的节点再并发测下行速度。
// 延迟阶段没有测通的节点不再测速，节省整体耗时。

// TestProgress 是批量测速进度。
type TestProgress struct {
	Mode      string       `json:"mode"` // all / delay / speed
	Total     int          `json:"total"`
	Done      int          `json:"done"`
	OK        int          `json:"ok"`
	Failed    int          `json:"failed"`
	SpeedDone int          `json:"speed_done"` // 已测完下行速度的节点数
	SpeedOK   int          `json:"speed_ok"`   // 其中拿到速度数据的节点数
	Current   string       `json:"current"`
	Running   bool         `json:"running"`
	BestID    string       `json:"best_id"`
	BestDelay int          `json:"best_delay"`
	BestSpeed int64        `json:"best_speed"`
	Results   []TestResult `json:"results"` // 已完成的结果（每完成一个追加）
	Error     string       `json:"error,omitempty"`
}

// TestRunner 执行批量测速（并发），支持进度回调与取消。
type TestRunner struct {
	eng     *Engine
	running bool
	mu      sync.Mutex

	progress TestProgress
	best     TestResult
	onUpdate func(TestProgress)
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

var testRunners sync.Map // *Engine -> *TestRunner

func (e *Engine) testRunner() *TestRunner {
	v, _ := testRunners.LoadOrStore(e, &TestRunner{eng: e})
	return v.(*TestRunner)
}

// SetTestUpdateHook 批量测速进度回调（桌面端用来推事件）。
func (e *Engine) SetTestUpdateHook(fn func(TestProgress)) {
	r := e.testRunner()
	r.mu.Lock()
	r.onUpdate = fn
	r.mu.Unlock()
}

// snapshotLocked 返回当前进度的安全副本（Results 切片复制，避免并发追加覆盖回调正在序列化的数据）。
// 调用方需持有 r.mu。
func (r *TestRunner) snapshotLocked() TestProgress {
	prog := r.progress
	prog.Results = append([]TestResult(nil), r.progress.Results...)
	return prog
}

// testConcurrency 取配置的并发数，非法值回退到默认值并限制上限。
func testConcurrency(v, def int) int {
	if v <= 0 {
		v = def
	}
	if v > maxTestConcurrency {
		v = maxTestConcurrency
	}
	return v
}

// TestConcurrencyForDelay 返回延迟测速应使用的并发数（供 CLI 批量延迟复用）。
func TestConcurrencyForDelay(s Settings) int {
	return testConcurrency(s.DelayTestConcurrency, DefaultDelayTestConcurrency)
}

// RunPool 以指定并发数并发执行 fn(i)，供 CLI 等外部批量任务复用。
func RunPool(ctx context.Context, n, concurrency int, fn func(i int)) {
	runPool(ctx, n, concurrency, fn)
}

// runPool 以指定并发数并发执行 fn(i)；ctx 取消后不再启动新任务。
func runPool(ctx context.Context, n, concurrency int, fn func(i int)) {
	if n <= 0 {
		return
	}
	if concurrency <= 0 {
		concurrency = 1
	}
	if concurrency > n {
		concurrency = n
	}
	var wg sync.WaitGroup
	jobs := make(chan int)
	for w := 0; w < concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

// 批量测速模式。
const (
	TestModeAll   = "all"   // 延迟 + 下行速度
	TestModeDelay = "delay" // 仅延迟
	TestModeSpeed = "speed" // 仅下行速度
)

// TestAll 对全部（或指定）节点做批量测速：延迟 + 下行速度。
// 返回本次测速的最终结果（按 id 索引）。
func (e *Engine) TestAll(ids []string) (map[string]TestResult, error) {
	return e.runTestBatch(ids, TestModeAll)
}

// TestDelaysWithProgress 对全部（或指定）节点仅做延迟测试（带进度回调）。
func (e *Engine) TestDelaysWithProgress(ids []string) (map[string]TestResult, error) {
	return e.runTestBatch(ids, TestModeDelay)
}

// TestSpeedsWithProgress 对全部（或指定）节点仅做下行速度测试（带进度回调）。
// 只测已有可用延迟结果的节点；没有可用节点时返回错误。
func (e *Engine) TestSpeedsWithProgress(ids []string) (map[string]TestResult, error) {
	return e.runTestBatch(ids, TestModeSpeed)
}

func (e *Engine) runTestBatch(ids []string, mode string) (map[string]TestResult, error) {
	r := e.testRunner()
	e.mu.Lock()
	running := e.instance != nil
	obm := e.outbounds
	e.mu.Unlock()
	if !running || obm == nil {
		return nil, errors.New("请先启动代理")
	}
	if ids == nil {
		for _, p := range e.Store.Sorted() {
			ids = append(ids, p.ID)
		}
	}
	if mode == TestModeSpeed {
		eligible := make([]string, 0, len(ids))
		for _, id := range ids {
			if old, ok := e.Results.Get(id); ok && old.OK {
				eligible = append(eligible, id)
			}
		}
		if len(eligible) == 0 {
			return nil, errors.New("没有可测速的节点，请先测延迟")
		}
		ids = eligible
	}

	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return nil, errors.New("测速正在进行中")
	}
	r.running = true
	r.progress = TestProgress{Total: len(ids), Running: true, Mode: mode}
	r.best = TestResult{}
	r.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()
	defer cancel()

	settings := e.Store.Settings()
	testURL := settings.TestURL
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	speedURL := settings.SpeedTestURL
	if speedURL == "" {
		speedURL = DefaultSpeedTestURL
	}
	delayConc := testConcurrency(settings.DelayTestConcurrency, DefaultDelayTestConcurrency)
	speedConc := testConcurrency(settings.SpeedTestConcurrency, DefaultSpeedTestConcurrency)

	// 下行测速处理（speed / all 模式共用）：速度结果直接合并进已写入的 TestResult，
	// 并刷新最佳节点与进度。
	runSpeedOne := func(id string) {
		ob, ok := obm.Outbound(nodeTag(id))
		if !ok {
			if mode == TestModeSpeed {
				r.mu.Lock()
				r.progress.Done++
				r.progress.SpeedDone++
				r.progress.Failed++
				r.progress.Current = id
				hook, prog := r.onUpdate, r.snapshotLocked()
				r.mu.Unlock()
				if hook != nil {
					hook(prog)
				}
			}
			return
		}
		sctx, scancel := context.WithTimeout(ctx, 12*time.Second)
		bps, serr := speedTestVia(sctx, ob, speedURL, speedTestDuration, speedTestMaxBytes)
		scancel()

		var res TestResult
		if serr == nil {
			res = e.storeSpeedResult(id, bps, time.Now().Unix())
		} else if stored, ok := e.Results.Get(id); ok {
			res = stored
		} else {
			res = TestResult{ID: id}
		}

		r.mu.Lock()
		if serr == nil {
			r.progress.SpeedOK++
			if mode == TestModeSpeed {
				r.progress.OK++
			}
			// 更新最佳节点：速度优先，其次延迟
			if r.best.ID == "" || resBetter(res, r.best) {
				r.best = res
				r.progress.BestID = res.ID
				r.progress.BestDelay = res.DelayMs
				r.progress.BestSpeed = res.SpeedBps
			}
		} else if mode == TestModeSpeed {
			r.progress.Failed++
		}
		r.progress.SpeedDone++
		if mode == TestModeSpeed {
			r.progress.Done++
			r.progress.Results = append(r.progress.Results, res)
		}
		r.progress.Current = id
		hook, prog := r.onUpdate, r.snapshotLocked()
		r.mu.Unlock()
		if hook != nil {
			hook(prog)
		}
	}

	// 延迟测试（delay / all 模式）：高并发执行。
	// all 模式下延迟通过的节点立即投递到下行测速队列，两个阶段流水线重叠，缩短总耗时。
	if mode == TestModeDelay || mode == TestModeAll {
		var jobs chan string
		var speedWG sync.WaitGroup
		if mode == TestModeAll {
			jobs = make(chan string, len(ids))
			workers := speedConc
			if workers > len(ids) {
				workers = len(ids)
			}
			if workers < 1 {
				workers = 1
			}
			for range workers {
				speedWG.Add(1)
				go func() {
					defer speedWG.Done()
					for id := range jobs {
						if ctx.Err() != nil {
							continue
						}
						runSpeedOne(id)
					}
				}()
			}
		}
		runPool(ctx, len(ids), delayConc, func(i int) {
			id := ids[i]
			res := e.testDelayOne(ctx, obm, id, testURL)
			// 延迟结果与存储中的速度数据、平滑延迟合并（仅测延迟时也保留历史速度）
			res = e.storeDelayResult(res, true)

			r.mu.Lock()
			if res.OK {
				r.progress.OK++
				if r.best.ID == "" || resBetter(res, r.best) {
					r.best = res
					r.progress.BestID = res.ID
					r.progress.BestDelay = res.DelayMs
				}
			} else {
				r.progress.Failed++
			}
			r.progress.Results = append(r.progress.Results, res)
			r.progress.Current = id
			r.progress.Done++
			hook, prog := r.onUpdate, r.snapshotLocked()
			r.mu.Unlock()
			if hook != nil {
				hook(prog)
			}
			if jobs != nil && res.OK && ctx.Err() == nil {
				jobs <- id
			}
		})
		if jobs != nil {
			close(jobs)
			speedWG.Wait()
			// all 模式：把下行速度合并进延迟阶段的结果列表
			r.mu.Lock()
			for i := range r.progress.Results {
				if latest, ok := e.Results.Get(r.progress.Results[i].ID); ok {
					r.progress.Results[i].SpeedBps = latest.SpeedBps
					r.progress.Results[i].SpeedTestedAt = latest.SpeedTestedAt
					r.progress.Results[i].SpeedEWMA = latest.SpeedEWMA
				}
			}
			r.mu.Unlock()
		}
	}

	// 仅测下行速度（speed 模式）
	if mode == TestModeSpeed {
		runPool(ctx, len(ids), speedConc, func(i int) {
			if ctx.Err() != nil {
				return
			}
			runSpeedOne(ids[i])
		})
	}

	r.mu.Lock()
	r.running = false
	r.progress.Running = false
	final := r.progress
	final.Results = append([]TestResult(nil), r.progress.Results...)
	hook := r.onUpdate
	r.mu.Unlock()
	if hook != nil {
		hook(final)
	}
	_ = e.Results.Save()

	out := map[string]TestResult{}
	for _, res := range final.Results {
		out[res.ID] = res
	}
	return out, nil
}

// testDelayOne 只做延迟测试（不碰 Results 存储）。
func (e *Engine) testDelayOne(ctx context.Context, obm adapter.OutboundManager, id, testURL string) TestResult {
	return e.testDelayOneTimeout(ctx, obm, id, testURL, 5*time.Second)
}

// testDelayOneTimeout 带自定义超时的单节点延迟测试（不碰 Results 存储）。
func (e *Engine) testDelayOneTimeout(ctx context.Context, obm adapter.OutboundManager, id, testURL string, timeout time.Duration) TestResult {
	res := TestResult{ID: id, TestedAt: time.Now().Unix()}
	if ctx.Err() != nil {
		res.Err = "已取消"
		return res
	}
	ob, ok := obm.Outbound(nodeTag(id))
	if !ok {
		res.Err = "节点未加载"
		return res
	}
	tctx, tcancel := context.WithTimeout(ctx, timeout)
	d, err := urltest.URLTest(tctx, testURL, ob)
	tcancel()
	if err != nil {
		res.Err = shortErr(err)
	} else {
		if d == 0 {
			// URLTest 成功但耗时不足 1ms（本地/极快链路）时返回 0，按 1ms 处理
			d = 1
		}
		res.DelayMs = int(d)
		res.OK = true
	}
	return res
}

// DelayTestResult 对单个节点做延迟测试并返回结果（不返回 error，错误写在 Err 字段）。
// keepSpeed 为 true 时保留该节点上一次的速度数据。
func (e *Engine) DelayTestResult(id string, keepSpeed bool) TestResult {
	e.mu.Lock()
	obm := e.outbounds
	running := e.instance != nil
	testURL := e.Store.Settings().TestURL
	e.mu.Unlock()
	if !running || obm == nil {
		return TestResult{ID: id, TestedAt: time.Now().Unix(), Err: "引擎未运行"}
	}
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	res := e.testDelayOne(ctx, obm, id, testURL)
	return e.storeDelayResult(res, keepSpeed)
}

// resBetter 判断 a 是否优于 b。
// 规则：有速度数据的优先于没有的；速度更高者优先；速度相同（或都无速度）时延迟更低者优先。
func resBetter(a, b TestResult) bool {
	if !b.OK {
		return a.OK
	}
	if !a.OK {
		return false
	}
	aHasSpeed, bHasSpeed := a.SpeedBps > 0, b.SpeedBps > 0
	if aHasSpeed != bHasSpeed {
		return aHasSpeed
	}
	if aHasSpeed && a.SpeedBps != b.SpeedBps {
		return a.SpeedBps > b.SpeedBps
	}
	if a.DelayMs != b.DelayMs {
		return a.DelayMs < b.DelayMs
	}
	return false
}

// TestDelays 仅做延迟测试（不做速度测试），返回本次结果。用于自动切换巡检等快速场景。
func (e *Engine) TestDelays(ids []string) (map[string]TestResult, error) {
	e.mu.Lock()
	running := e.instance != nil
	obm := e.outbounds
	e.mu.Unlock()
	if !running || obm == nil {
		return nil, errors.New("请先启动代理")
	}
	if ids == nil {
		for _, p := range e.Store.Sorted() {
			ids = append(ids, p.ID)
		}
	}
	testURL := e.Store.Settings().TestURL
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	conc := testConcurrency(e.Store.Settings().DelayTestConcurrency, DefaultDelayTestConcurrency)

	// 后台实时刷新与自动切换巡检可能同时发起延迟批次：串行执行，避免同节点并发测后被旧结果覆盖。
	e.delayMu.Lock()
	defer e.delayMu.Unlock()

	results := make([]TestResult, len(ids))
	ctx := context.Background()
	runPool(ctx, len(ids), conc, func(i int) {
		res := e.testDelayOne(ctx, obm, ids[i], testURL)
		// 合并历史速度与平滑延迟
		results[i] = e.storeDelayResult(res, true)
	})
	_ = e.Results.Save()

	out := make(map[string]TestResult, len(results))
	for _, res := range results {
		out[res.ID] = res
	}
	return out, nil
}

// Progress 返回当前测速进度。
func (e *Engine) TestProgress() TestProgress {
	r := e.testRunner()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.progress
}

// CancelTest 取消正在进行的批量测速。
func (e *Engine) CancelTest() {
	r := e.testRunner()
	r.mu.Lock()
	c := r.cancel
	r.mu.Unlock()
	if c != nil {
		c()
	}
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 80 {
		s = s[:80] + "…"
	}
	return s
}

// BestNode 从测速结果中选出最佳节点 ID（速度优先，其次延迟）。
// 只在 OK 的结果中挑选；没有可用结果时返回空字符串。
func (r *Results) BestNode() string {
	all := r.All()
	var best TestResult
	found := false
	for _, res := range all {
		if !res.OK {
			continue
		}
		if !found || resBetter(res, best) {
			best = res
			found = true
		}
	}
	if !found {
		return ""
	}
	return best.ID
}
