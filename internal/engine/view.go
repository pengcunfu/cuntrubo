package engine

import "sort"

// ViewProfile 是给界面用的节点视图：节点本体 + 最近测速结果。
type ViewProfile struct {
	Profile
	Result TestResult `json:"result"`
}

// BuildView 生成节点视图列表：可选隐藏失效节点，按 default/delay/speed 排序。
//   - hideInvalid：隐藏已测出失败（OK=false 且有结果）的节点；未测过的节点保留
//   - sortBy：default（原始顺序）/ delay（延迟升序，失败在后）/ speed（速度降序，失败/无速度在后）
func (s *Store) BuildView(results *Results, hideInvalid bool, sortBy string) []ViewProfile {
	profiles := s.Sorted()
	all := map[string]TestResult{}
	if results != nil {
		all = results.All()
	}
	out := make([]ViewProfile, 0, len(profiles))
	for _, p := range profiles {
		res := all[p.ID]
		if hideInvalid && !res.OK && (res.Err != "" || res.TestedAt > 0) {
			continue
		}
		out = append(out, ViewProfile{Profile: p, Result: res})
	}
	switch sortBy {
	case "delay":
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i].Result, out[j].Result
			// 未测过的排在最后
			aTested, bTested := a.TestedAt > 0, b.TestedAt > 0
			if aTested != bTested {
				return aTested
			}
			if a.OK != b.OK {
				return a.OK
			}
			if !a.OK {
				return false
			}
			return a.DelayMs < b.DelayMs
		})
	case "speed":
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i].Result, out[j].Result
			aHas, bHas := a.OK && a.SpeedBps > 0, b.OK && b.SpeedBps > 0
			if aHas != bHas {
				return aHas
			}
			if aHas && a.SpeedBps != b.SpeedBps {
				return a.SpeedBps > b.SpeedBps
			}
			if a.OK != b.OK {
				return a.OK
			}
			return a.DelayMs < b.DelayMs
		})
	}
	return out
}
