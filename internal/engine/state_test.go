package engine

import (
	"fmt"
	"testing"
	"time"
)

// TestOnStateCallbackMayQueryStatus 回归测试：OnState 回调里查询引擎状态（如托盘刷新）
// 不能与 Start/Stop/Reload 持有的引擎锁互相等待而死锁。
func TestOnStateCallbackMayQueryStatus(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	store.UpdateSettings(func(s *Settings) {
		s.ListenAddr = fmt.Sprintf("127.0.0.1:%d", port)
		s.ClashAPI = false
		s.AutoDelayInterval = 0
	})

	eng := NewEngine(store)
	eng.OnState = func(st Status) {
		_ = eng.Status() // 回调中重入查询状态
	}

	startDone := make(chan error, 1)
	go func() { startDone <- eng.Start() }()
	select {
	case err := <-startDone:
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start 在 OnState 回调中查询 Status 时死锁")
	}

	stopDone := make(chan error, 1)
	go func() { stopDone <- eng.Stop() }()
	select {
	case err := <-stopDone:
		if err != nil {
			t.Fatalf("Stop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop 在 OnState 回调中查询 Status 时死锁")
	}
}
