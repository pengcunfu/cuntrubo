package engine

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSpeedWindowsStable(t *testing.T) {
	cases := []struct {
		name  string
		rates []float64
		want  bool
	}{
		{"窗口不足", []float64{100, 100}, false},
		{"稳定", []float64{100, 105, 95}, true},
		{"刚好容差内", []float64{100, 100, 112}, true},
		{"波动过大", []float64{100, 150, 100}, false},
		{"仍有上升趋势", []float64{100, 130, 170}, false},
		{"全为 0", []float64{0, 0, 0}, false},
	}
	for _, c := range cases {
		if got := speedWindowsStable(c.rates); got != c.want {
			t.Errorf("%s: speedWindowsStable(%v)=%v want %v", c.name, c.rates, got, c.want)
		}
	}
}

// TestSpeedTestAdaptiveEarlyStop 验证下行测速在吞吐稳定后提前结束，而不是跑满最长时长。
func TestSpeedTestAdaptiveEarlyStop(t *testing.T) {
	payload := make([]byte, 64*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			if _, err := w.Write(payload); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
			}
		}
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

	start := time.Now()
	bps, err := speedTestVia(context.Background(), ob, rawURL, 2*time.Second, 1<<30)
	elapsed := time.Since(start)
	if err != nil || bps <= 0 {
		t.Fatalf("speedTestVia failed: bps=%d err=%v", bps, err)
	}
	if elapsed >= 1500*time.Millisecond {
		t.Fatalf("自适应测速未提前结束: elapsed=%v", elapsed)
	}
	t.Logf("adaptive speed test: %v, %s", elapsed, FormatSpeed(bps))
}
