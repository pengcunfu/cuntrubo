package engine

import (
	"testing"
	"time"
)

func TestSpeedFresh(t *testing.T) {
	now := int64(1_000_000)
	ttl := int64(autoSwitchSpeedTTL / time.Second)
	cases := []struct {
		name string
		res  TestResult
		want bool
	}{
		{"无速度", TestResult{OK: true, DelayMs: 50}, false},
		{"无测速时间", TestResult{OK: true, SpeedBps: 100, SpeedTestedAt: 0}, false},
		{"已失效节点", TestResult{OK: false, SpeedBps: 100, SpeedTestedAt: now}, false},
		{"刚好过期", TestResult{OK: true, SpeedBps: 100, SpeedTestedAt: now - ttl - 1}, false},
		{"刚好有效", TestResult{OK: true, SpeedBps: 100, SpeedTestedAt: now - ttl}, true},
		{"时间戳超前", TestResult{OK: true, SpeedBps: 100, SpeedTestedAt: now + 10}, true},
	}
	for _, c := range cases {
		if got := speedFresh(c.res, now); got != c.want {
			t.Errorf("%s: speedFresh=%v want %v", c.name, got, c.want)
		}
	}
}

func TestAutoSwitchBetter(t *testing.T) {
	now := int64(1_000_000)
	fresh := now - 60
	stale := now - int64(autoSwitchSpeedTTL/time.Second) - 10

	fastFresh := TestResult{ID: "a", OK: true, DelayMs: 200, SpeedBps: 5_000_000, SpeedTestedAt: fresh}
	slowFresh := TestResult{ID: "b", OK: true, DelayMs: 50, SpeedBps: 2_000_000, SpeedTestedAt: fresh}
	fastStale := TestResult{ID: "c", OK: true, DelayMs: 300, SpeedBps: 50_000_000, SpeedTestedAt: stale}
	lowDelayNoSpeed := TestResult{ID: "d", OK: true, DelayMs: 40}
	failed := TestResult{ID: "e", OK: false, DelayMs: 1}

	if !autoSwitchBetter(fastFresh, slowFresh, now) {
		t.Error("有效速度更高者应更优")
	}
	if autoSwitchBetter(slowFresh, fastFresh, now) {
		t.Error("速度低者不应优于速度高者")
	}
	if !autoSwitchBetter(lowDelayNoSpeed, fastStale, now) {
		t.Error("过期速度应被忽略，按延迟比较")
	}
	if !autoSwitchBetter(fastFresh, fastStale, now) {
		t.Error("有效速度优先于过期速度")
	}
	if autoSwitchBetter(failed, lowDelayNoSpeed, now) || !autoSwitchBetter(lowDelayNoSpeed, failed, now) {
		t.Error("失效节点不应优于可用节点")
	}
	if autoSwitchBetter(lowDelayNoSpeed, lowDelayNoSpeed, now) {
		t.Error("结果相同不应判定为更优")
	}
}

func TestShouldSwitchBestHysteresis(t *testing.T) {
	now := int64(1_000_000)
	fresh := now - 60

	mk := func(delay int, speed int64) TestResult {
		return TestResult{ID: "x", OK: true, DelayMs: delay, SpeedBps: speed, SpeedTestedAt: fresh}
	}

	// 当前节点失效：直接切换
	if !shouldSwitchBest(mk(100, 0), TestResult{OK: false}, now) {
		t.Error("当前节点失效时应切换")
	}
	// 速度提升不足 25%：不切换
	if shouldSwitchBest(mk(100, 1_200_000), mk(100, 1_000_000), now) {
		t.Error("速度提升不足 25% 不应切换")
	}
	// 速度提升达到 25%：切换
	if !shouldSwitchBest(mk(100, 1_250_000), mk(100, 1_000_000), now) {
		t.Error("速度提升达到 25% 应切换")
	}
	// 都无速度：延迟降低不足 25% 不切换
	if shouldSwitchBest(mk(80, 0), mk(100, 0), now) {
		t.Error("延迟降低不足 25% 不应切换")
	}
	// 降低超过 25% 但差值不足 15ms：不切换
	if shouldSwitchBest(mk(35, 0), mk(45, 0), now) {
		t.Error("延迟差值不足 15ms 不应切换")
	}
	// 延迟降低超过 25% 且差值足够：切换
	if !shouldSwitchBest(mk(70, 0), mk(100, 0), now) {
		t.Error("延迟显著降低应切换")
	}
	// 最佳节点无有效速度而当前节点有：不切换
	if shouldSwitchBest(mk(50, 0), mk(100, 1_000_000), now) {
		t.Error("不应从有效速度节点切到无速度节点")
	}
	// 最佳节点有有效速度而当前节点无：切换
	if !shouldSwitchBest(mk(100, 1_000_000), mk(50, 0), now) {
		t.Error("有有效速度的节点应优于无速度节点")
	}
}

func TestMergeDelayResultEWMA(t *testing.T) {
	stored := TestResult{
		ID: "a", OK: true, DelayMs: 100, DelayEWMA: 100, TestedAt: 1000,
		SpeedBps: 2_000_000, SpeedEWMA: 1_800_000, SpeedTestedAt: 990,
	}
	// 新延迟样本与旧平滑值按 0.5 权重混合，速度字段保留
	res := TestResult{ID: "a", OK: true, DelayMs: 200, TestedAt: 1060}
	merged := mergeDelayResult(stored, res, true)
	if merged.DelayEWMA != 150 {
		t.Fatalf("DelayEWMA=%v want 150", merged.DelayEWMA)
	}
	if merged.SpeedBps != 2_000_000 || merged.SpeedEWMA != 1_800_000 || merged.SpeedTestedAt != 990 {
		t.Fatalf("速度字段未保留: %+v", merged)
	}

	// 间隔过久（超过 resultEWMAMaxGap）的旧平滑值不再参与平滑
	old := stored
	old.TestedAt = 1000
	late := TestResult{ID: "a", OK: true, DelayMs: 200, TestedAt: 1000 + resultEWMAMaxGap + 1}
	merged = mergeDelayResult(old, late, true)
	if merged.DelayEWMA != 200 {
		t.Fatalf("过期平滑值应重置: got %v want 200", merged.DelayEWMA)
	}

	// keepSpeed=false 清空速度数据
	merged = mergeDelayResult(stored, TestResult{ID: "a", OK: true, DelayMs: 80, TestedAt: 1060}, false)
	if merged.SpeedBps != 0 || merged.SpeedTestedAt != 0 || merged.SpeedEWMA != 0 {
		t.Fatalf("keepSpeed=false 应清空速度: %+v", merged)
	}
}

func TestObserveSpeedEWMA(t *testing.T) {
	res := TestResult{SpeedBps: 4_000_000, SpeedEWMA: 2_000_000}
	res.observeSpeed()
	if res.SpeedEWMA != 3_000_000 {
		t.Fatalf("SpeedEWMA=%d want 3000000", res.SpeedEWMA)
	}
	first := TestResult{SpeedBps: 5_000_000}
	first.observeSpeed()
	if first.SpeedEWMA != 5_000_000 {
		t.Fatalf("首次测速 SpeedEWMA=%d want 5000000", first.SpeedEWMA)
	}
}

func TestNodeQualityComposite(t *testing.T) {
	now := int64(1_000_000)
	fresh := now - 60
	// 速度翻倍、延迟翻倍（100ms -> 200ms）：速度权重更高，高速度节点应更优
	fastHighDelay := TestResult{OK: true, DelayMs: 200, SpeedBps: 4 << 20, SpeedTestedAt: fresh}
	slowLowDelay := TestResult{OK: true, DelayMs: 100, SpeedBps: 2 << 20, SpeedTestedAt: fresh}
	if nodeQuality(fastHighDelay, now) <= nodeQuality(slowLowDelay, now) {
		t.Error("速度翻倍应抵消延迟翻倍")
	}
	// 平滑值优先于原始值
	smoothed := TestResult{OK: true, DelayMs: 500, DelayEWMA: 50, SpeedBps: 1 << 20, SpeedEWMA: 4 << 20, SpeedTestedAt: fresh}
	if effectiveDelay(smoothed) != 50 || effectiveSpeed(smoothed) != 4<<20 {
		t.Fatalf("应优先使用平滑值: delay=%d speed=%d", effectiveDelay(smoothed), effectiveSpeed(smoothed))
	}
}

func TestShouldSwitchBestComposite(t *testing.T) {
	now := int64(1_000_000)
	fresh := now - 60
	mk := func(delay int, speed int64) TestResult {
		return TestResult{ID: "x", OK: true, DelayMs: delay, SpeedBps: speed, SpeedTestedAt: fresh}
	}
	// 速度大幅提升但延迟也明显变差：综合评分仍提升足够才切换
	if !shouldSwitchBest(mk(200, 4<<20), mk(100, 1<<20), now) {
		t.Error("速度提升 4 倍应值得切换")
	}
	// 速度略降但延迟大幅改善：允许切换（速度不低于 90%）
	if !shouldSwitchBest(mk(30, 950_000), mk(200, 1_000_000), now) {
		t.Error("延迟大幅改善且速度未明显下降应切换")
	}
	// 速度明显下降时，即使延迟改善也不切换
	if shouldSwitchBest(mk(30, 500_000), mk(200, 1_000_000), now) {
		t.Error("速度明显下降不应仅因延迟改善切换")
	}
}

func TestPickSpeedCandidates(t *testing.T) {
	now := int64(1_000_000)
	fresh := now - 60
	mk := func(id string, delay int, speed int64, speedAt int64) TestResult {
		return TestResult{ID: id, OK: true, DelayMs: delay, SpeedBps: speed, SpeedTestedAt: speedAt}
	}
	results := map[string]TestResult{
		"cur":   mk("cur", 80, 1<<20, 0),           // 当前节点，速度缺失
		"a":     mk("a", 20, 0, 0),                 // 延迟最优，速度缺失
		"b":     mk("b", 30, 2<<20, fresh),         // 延迟次优但速度有效，不重复测
		"c":     mk("c", 40, 0, 0),                 // 延迟第三，速度缺失
		"d":     mk("d", 50, 0, 0),                 // 延迟第四，超出延迟候选数
		"hist":  mk("hist", 300, 50<<20, now-4000), // 历史速度最快但速度过期
		"fresh": mk("fresh", 400, 50<<20, fresh),   // 历史速度最快且有效，不重复测
	}
	ordered := []string{"a", "b", "c", "d", "cur", "hist", "fresh"}
	got := pickSpeedCandidates(results, ordered, "cur", now)
	// b/fresh 已有有效速度不重复测；延迟候选取满 3 个（a/c/d），再加历史速度候选 hist，总数达到上限 5
	want := []string{"cur", "a", "c", "d", "hist"}
	if len(got) != len(want) {
		t.Fatalf("got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got=%v want=%v", got, want)
		}
	}
}
