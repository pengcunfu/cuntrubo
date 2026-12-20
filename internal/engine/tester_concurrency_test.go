package engine

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestRunPoolConcurrency 验证 runPool 严格遵守并发数并执行完所有任务。
func TestRunPoolConcurrency(t *testing.T) {
	const (
		jobs        = 100
		concurrency = 8
	)
	var cur, max, done int32
	runPool(context.Background(), jobs, concurrency, func(i int) {
		c := atomic.AddInt32(&cur, 1)
		for {
			m := atomic.LoadInt32(&max)
			if c <= m || atomic.CompareAndSwapInt32(&max, m, c) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		atomic.AddInt32(&cur, -1)
		atomic.AddInt32(&done, 1)
	})
	if done != jobs {
		t.Fatalf("done=%d want %d", done, jobs)
	}
	if max > concurrency {
		t.Fatalf("max concurrency=%d exceeds limit %d", max, concurrency)
	}
}

// TestSpeedTestViaParallel 验证 speedTestVia 可并发多路运行：
// 经本地 SS 节点同时拉多个下行流，服务端应看到并发 in-flight。
func TestSpeedTestViaParallel(t *testing.T) {
	payload := make([]byte, 256*1024)
	var inflight, maxInflight int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := atomic.AddInt32(&inflight, 1)
		for {
			m := atomic.LoadInt32(&maxInflight)
			if c <= m || atomic.CompareAndSwapInt32(&maxInflight, m, c) {
				break
			}
		}
		defer atomic.AddInt32(&inflight, -1)
		w.Write(payload)
	}))
	defer srv.Close()

	ssPort := freePort(t)
	stopServer := startTestServer(t, ssPort)
	defer stopServer()
	targetPort := srv.Listener.Addr().(*net.TCPAddr).Port

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	listenPort := freePort(t)
	store.UpdateSettings(func(s *Settings) {
		s.ListenAddr = fmt.Sprintf("127.0.0.1:%d", listenPort)
		s.ClashAPI = false
		s.DirectDomains = nil
		s.Mode = "global"
	})
	p, err := store.AddProfile(Profile{
		Name: "本地SS", Type: "shadowsocks", Server: "127.0.0.1", Port: ssPort,
		Method: "aes-128-gcm", Password: "test-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	store.UpdateSettings(func(s *Settings) { s.Selected = p.ID })
	eng := NewEngine(store)
	if err := eng.Start(); err != nil {
		t.Fatal(err)
	}
	defer eng.Stop()

	ob, ok := eng.outbounds.Outbound(nodeTag(p.ID))
	if !ok {
		t.Fatal("outbound not found")
	}
	rawURL := fmt.Sprintf("http://127.0.0.1:%d/", targetPort)

	const n = 6
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bps, err := speedTestVia(context.Background(), ob, rawURL, 300*time.Millisecond, 1<<20)
			if err != nil {
				errs <- err
				return
			}
			if bps <= 0 {
				errs <- fmt.Errorf("bps=%d", bps)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("parallel speedTestVia failed: %v", err)
	}
	if atomic.LoadInt32(&maxInflight) < 2 {
		t.Fatalf("expected parallel in-flight requests, max=%d", maxInflight)
	}
}
