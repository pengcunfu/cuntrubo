package engine

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"sync"
)

// resultEWMAAlpha 是指数滑动平均的新样本权重（0.5 兼顾平滑与响应速度）。
const resultEWMAAlpha = 0.5

// resultEWMAMaxGap 超过该间隔的旧样本不再参与平滑，避免网络环境变化后仍被旧数据拖累。
const resultEWMAMaxGap int64 = 30 * 60

// TestResult 是一次节点测速的结果。
type TestResult struct {
	ID            string  `json:"id"`
	DelayMs       int     `json:"delay_ms"`
	DelayEWMA     float64 `json:"delay_ewma,omitempty"`      // 平滑延迟（毫秒）
	SpeedBps      int64   `json:"speed_bps"`                 // 下行速度（字节/秒），0 表示未测
	SpeedEWMA     int64   `json:"speed_ewma,omitempty"`      // 平滑下行速度（字节/秒）
	SpeedTestedAt int64   `json:"speed_tested_at,omitempty"` // 速度测速时间（Unix 秒），0 表示未知（旧数据）
	OK            bool    `json:"ok"`
	Err           string  `json:"err,omitempty"`
	TestedAt      int64   `json:"tested_at"`
}

// preserveSpeed 把旧结果中的速度数据（含测速时间与平滑值）复制到新结果，延迟测试后保留历史速度。
func preserveSpeed(dst *TestResult, old TestResult) {
	if old.SpeedBps > 0 {
		dst.SpeedBps = old.SpeedBps
		dst.SpeedTestedAt = old.SpeedTestedAt
		dst.SpeedEWMA = old.SpeedEWMA
	}
}

// ewmaUpdate 用新样本更新指数滑动平均；prev<=0 表示没有历史数据。
func ewmaUpdate(prev, sample float64) float64 {
	if prev <= 0 {
		return sample
	}
	return prev + resultEWMAAlpha*(sample-prev)
}

// observeDelay 把本次成功延迟样本并入平滑延迟。
func (r *TestResult) observeDelay(prevEWMA float64) {
	if !r.OK || r.DelayMs <= 0 {
		return
	}
	r.DelayEWMA = ewmaUpdate(prevEWMA, float64(r.DelayMs))
}

// observeSpeed 把本次成功速度样本并入平滑速度。
func (r *TestResult) observeSpeed() {
	if r.SpeedBps <= 0 {
		return
	}
	r.SpeedEWMA = int64(ewmaUpdate(float64(r.SpeedEWMA), float64(r.SpeedBps)))
}

// mergeDelayResult 把新的延迟测试结果与存储中的速度字段、平滑延迟合并。
// keepSpeed 为 false 时不保留历史速度（用于显式重置速度的场景）。
func mergeDelayResult(stored, res TestResult, keepSpeed bool) TestResult {
	if keepSpeed {
		if res.SpeedBps == 0 {
			preserveSpeed(&res, stored)
		}
	} else {
		res.SpeedBps = 0
		res.SpeedTestedAt = 0
		res.SpeedEWMA = 0
	}
	if res.OK {
		prev := stored.DelayEWMA
		if !stored.OK || prev <= 0 || (stored.TestedAt > 0 && res.TestedAt > 0 && res.TestedAt-stored.TestedAt > resultEWMAMaxGap) {
			prev = 0
		}
		res.observeDelay(prev)
	} else if res.DelayEWMA == 0 {
		// 节点失效时保留上一次的平滑延迟，恢复后可继续平滑过渡。
		res.DelayEWMA = stored.DelayEWMA
	}
	return res
}

type resultFile struct {
	Results map[string]TestResult `json:"results"`
}

// Results 是测速结果的持久化存储（数据目录下的 results.json）。
type Results struct {
	mu     sync.RWMutex
	saveMu sync.Mutex // 串行化写盘，避免并发保存争用同一个临时文件
	path   string
	m      map[string]TestResult
}

// LoadResults 从数据目录加载测速结果。
func LoadResults(dir string) *Results {
	r := &Results{path: filepath.Join(dir, "results.json"), m: map[string]TestResult{}}
	if b, err := os.ReadFile(r.path); err == nil {
		var f resultFile
		if json.Unmarshal(b, &f) == nil && f.Results != nil {
			r.m = f.Results
		}
	}
	return r
}

// Get 取单个节点的结果。
func (r *Results) Get(id string) (TestResult, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.m[id]
	return v, ok
}

// All 返回全部结果副本。
func (r *Results) All() map[string]TestResult {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]TestResult, len(r.m))
	maps.Copy(out, r.m)
	return out
}

// Set 写入单个节点的结果。
func (r *Results) Set(res TestResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[res.ID] = res
}

// Update 原子地读改写单个节点的结果，避免并发测速时丢失其他字段的更新。
func (r *Results) Update(id string, fn func(res *TestResult)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := r.m[id]
	res.ID = id
	fn(&res)
	r.m[id] = res
}

// Delete 删除单个节点的结果。
func (r *Results) Delete(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, id)
}

// Save 写盘。
func (r *Results) Save() error {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	r.mu.RLock()
	b, err := json.MarshalIndent(resultFile{Results: r.m}, "", "  ")
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	return writeFileAtomic(r.path, b)
}

// storeDelayResult 将延迟测试结果与存储中的速度字段合并后原子写入，返回最终结果。
func (e *Engine) storeDelayResult(res TestResult, keepSpeed bool) TestResult {
	var out TestResult
	e.Results.Update(res.ID, func(stored *TestResult) {
		merged := mergeDelayResult(*stored, res, keepSpeed)
		*stored = merged
		out = merged
	})
	return out
}

// storeSpeedResult 原子更新节点下行速度（保留并发写入的延迟字段），返回更新后的结果。
func (e *Engine) storeSpeedResult(id string, bps int64, testedAt int64) TestResult {
	var out TestResult
	e.Results.Update(id, func(stored *TestResult) {
		stored.SpeedBps = bps
		stored.SpeedTestedAt = testedAt
		stored.observeSpeed()
		out = *stored
	})
	return out
}
