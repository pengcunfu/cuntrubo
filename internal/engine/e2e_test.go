package engine

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
)

// startTestServer 启动一个本地 sing-box 服务端：shadowsocks 入站 + direct 出站。
func startTestServer(t *testing.T, port int) func() {
	raw := fmt.Sprintf(`{
		"log": {"level": "warn"},
		"inbounds": [{"type": "shadowsocks", "tag": "ss-in", "listen": "127.0.0.1", "listen_port": %d, "method": "aes-128-gcm", "password": "test-password"}],
		"outbounds": [{"type": "direct", "tag": "direct"}]
	}`, port)
	ctx := include.Context(context.Background())
	opts, err := sjson.UnmarshalExtendedContext[option.Options](ctx, []byte(raw))
	if err != nil {
		t.Fatalf("server options: %v", err)
	}
	inst, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatalf("server new: %v", err)
	}
	if err := inst.Start(); err != nil {
		t.Fatalf("server start: %v", err)
	}
	return func() { _ = inst.Close() }
}

func freePort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestEndToEndShadowsocks(t *testing.T) {
	// 本地 HTTP 目标站
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "hello-through-proxy")
	}))
	defer target.Close()

	ssPort := freePort(t)
	stopServer := startTestServer(t, ssPort)
	defer stopServer()

	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	listenPort := freePort(t)
	store.UpdateSettings(func(s *Settings) {
		s.ListenAddr = fmt.Sprintf("127.0.0.1:%d", listenPort)
		s.ClashAPI = false
		s.DirectDomains = nil
		s.Mode = "global" // global 模式全部走节点，不含 ip_is_private 直连规则
	})
	p, err := store.AddProfile(Profile{
		Name: "本地SS", Type: "shadowsocks", Server: "127.0.0.1", Port: ssPort,
		Method: "aes-128-gcm", Password: "test-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	store.UpdateSettings(func(s *Settings) { s.Selected = p.ID })

	// 用于断言连接确实走了 SS 节点：给 ss 服务端加连接计数比较麻烦，
	// 改为验证「直接不启动 ss 服务端时请求失败」来证明流量确实经过节点。
	eng := NewEngine(store)
	if err := eng.Start(); err != nil {
		t.Fatalf("engine start: %v", err)
	}
	defer eng.Stop()

	proxyURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", listenPort))
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   5 * time.Second,
	}
	resp, err := client.Get(target.URL)
	if err != nil {
		t.Fatalf("request through proxy failed: %v", err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 64)
	n, _ := resp.Body.Read(buf)
	if string(buf[:n]) != "hello-through-proxy" {
		t.Fatalf("unexpected body: %q", string(buf[:n]))
	}

	// 延迟测试：节点指向本地 ss 服务端，测试 URL 指向本地 target
	store.UpdateSettings(func(s *Settings) { s.TestURL = target.URL })
	delay, err := eng.DelayTest(p.ID)
	if err != nil {
		t.Fatalf("delay test failed: %v", err)
	}
	t.Logf("delay=%dms", delay)

	st := eng.Status()
	if !st.Running {
		t.Fatal("status not running")
	}

	// 关闭 ss 服务端后，经代理的请求不能再拿到目标内容（证明流量确实经由 SS 节点转发；
	// HTTP 代理在出站拨号失败时可能返回错误响应而不是直接断开，所以检查内容而不是 err）
	stopServer()
	client2 := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
		Timeout:   3 * time.Second,
	}
	if resp2, err := client2.Get(target.URL); err == nil {
		defer resp2.Body.Close()
		buf2 := make([]byte, 64)
		n2, _ := resp2.Body.Read(buf2)
		if string(buf2[:n2]) == "hello-through-proxy" {
			t.Fatal("request should fail when ss server is down (traffic bypassed node)")
		}
	}
}
