package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
)

// TestProgress 是批量测速进度。
type TestProgress struct {
	Total     int          `json:"total"`
	Done      int          `json:"done"`
	OK        int          `json:"ok"`
	Failed    int          `json:"failed"`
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

// TestAll 对全部（或指定）节点做批量测速：延迟 + 下行速度。
// 返回本次测速的最终结果（按 id 索引）。
func (e *Engine) TestAll(ids []string) (map[string]TestResult, error) {
	r := e.testRunner()
	e.mu.Lock()
	running := e.instance != nil
	obm := e.outbounds
	e.mu.Unlock()
	if !running || obm == nil {
		return nil, errors.New("请先启动代理")
	}

	r.mu.Lock()
	if r.running {
		r.mu.Unlock()
		return nil, errors.New("测速正在进行中")
	}
	r.running = true
	if ids == nil {
		for _, p := range e.Store.Sorted() {
			ids = append(ids, p.ID)
		}
	}
	r.progress = TestProgress{Total: len(ids), Running: true}
	r.best = TestResult{}
	r.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancel = cancel
	r.mu.Unlock()

	testURL := e.Store.Settings().TestURL
	speedURL := e.Store.Settings().SpeedTestURL
	if testURL == "" {
		testURL = "https://www.gstatic.com/generate_204"
	}
	if speedURL == "" {
		speedURL = DefaultSpeedTestURL
	}

	sem := make(chan struct{}, 8)
	for _, id := range ids {
		id := id
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			e.testOne(ctx, obm, id, testURL, speedURL, r)
		}()
	}
	r.wg.Wait()

	r.mu.Lock()
	r.running = false
	r.progress.Running = false
	final := r.progress
	final.Results = append([]TestResult(nil), r.progress.Results...)
	hook := r.onUpdate
	r.mu.Unlock()
	cancel()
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

func (e *Engine) testOne(ctx context.Context, obm adapter.OutboundManager, id, testURL, speedURL string, r *TestRunner) {
	res := TestResult{ID: id, TestedAt: time.Now().Unix()}
	if ctx.Err() != nil {
		return
	}
	if ob, ok := obm.Outbound(nodeTag(id)); !ok {
		res.Err = "节点未加载"
	} else {
		// 1) 延迟测试
		tctx, tcancel := context.WithTimeout(ctx, 5*time.Second)
		d, err := urltest.URLTest(tctx, testURL, ob)
		tcancel()
		if err != nil {
			res.Err = shortErr(err)
		} else if d == 0 {
			res.Err = "测试超时"
		} else {
			res.DelayMs = int(d)
			res.OK = true
			// 2) 下行速度测试（只对延迟通过的节点做，节省整体时间）
			sctx, scancel := context.WithTimeout(ctx, 12*time.Second)
			bps, serr := speedTestVia(sctx, ob, speedURL, speedTestDuration, speedTestMaxBytes)
			scancel()
			if serr == nil {
				res.SpeedBps = bps
			}
		}
	}
	e.Results.Set(res)

	r.mu.Lock()
	if res.OK {
		r.progress.OK++
		// 最佳节点判定：速度优先，速度相同比延迟；没有速度数据时退化为延迟更低
		if r.best.ID == "" || resBetter(res, r.best) {
			r.best = res
			r.progress.BestID = res.ID
			r.progress.BestDelay = res.DelayMs
			r.progress.BestSpeed = res.SpeedBps
		}
	} else {
		r.progress.Failed++
	}
	r.progress.Done++
	r.progress.Current = id
	r.progress.Results = append(r.progress.Results, res)
	hook := r.onUpdate
	prog := r.progress
	r.mu.Unlock()
	if hook != nil {
		hook(prog)
	}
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

	out := make(map[string]TestResult, len(ids))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	ctx := context.Background()
	for _, id := range ids {
		id := id
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res := TestResult{ID: id, TestedAt: time.Now().Unix()}
			if ob, ok := obm.Outbound(nodeTag(id)); !ok {
				res.Err = "节点未加载"
			} else {
				tctx, tcancel := context.WithTimeout(ctx, 5*time.Second)
				d, err := urltest.URLTest(tctx, testURL, ob)
				tcancel()
				if err != nil {
					res.Err = shortErr(err)
				} else if d == 0 {
					res.Err = "测试超时"
				} else {
					res.DelayMs = int(d)
					res.OK = true
				}
			}
			// 保留历史速度
			if old, ok := e.Results.Get(id); ok && old.SpeedBps > 0 {
				res.SpeedBps = old.SpeedBps
			}
			e.Results.Set(res)
			mu.Lock()
			out[id] = res
			mu.Unlock()
		}()
	}
	wg.Wait()
	_ = e.Results.Save()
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
