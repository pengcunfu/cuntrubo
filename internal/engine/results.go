package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// TestResult 是一次节点测速的结果。
type TestResult struct {
	ID       string `json:"id"`
	DelayMs  int    `json:"delay_ms"`
	SpeedBps int64  `json:"speed_bps"` // 下行速度（字节/秒），0 表示未测
	OK       bool   `json:"ok"`
	Err      string `json:"err,omitempty"`
	TestedAt int64  `json:"tested_at"`
}

type resultFile struct {
	Results map[string]TestResult `json:"results"`
}

// Results 是测速结果的持久化存储（数据目录下的 results.json）。
type Results struct {
	mu   sync.RWMutex
	path string
	m    map[string]TestResult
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
	for k, v := range r.m {
		out[k] = v
	}
	return out
}

// Set 写入单个节点的结果。
func (r *Results) Set(res TestResult) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[res.ID] = res
}

// Delete 删除单个节点的结果。
func (r *Results) Delete(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.m, id)
}

// Save 写盘。
func (r *Results) Save() error {
	r.mu.RLock()
	b, err := json.MarshalIndent(resultFile{Results: r.m}, "", "  ")
	r.mu.RUnlock()
	if err != nil {
		return err
	}
	return writeFileAtomic(r.path, b)
}
