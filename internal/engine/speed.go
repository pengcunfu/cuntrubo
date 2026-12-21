package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

// DefaultSpeedTestURL 默认的下行测速地址（5MB 下载）。
// 测速最多持续 2 秒，实际流量以 2 秒内下载到的数据为准，该大小只作为上限。
const DefaultSpeedTestURL = "https://speed.cloudflare.com/__down?bytes=5242880"

// legacySpeedTestURL 旧版本的默认下行测速地址（10MB），加载旧配置时自动迁移。
const legacySpeedTestURL = "https://speed.cloudflare.com/__down?bytes=10485760"

const (
	speedTestDuration = 2 * time.Second
	speedTestMaxBytes = 20 << 20 // 最多读 20MB
)

// speedTestVia 通过指定出站做一次下行速度测试，返回字节/秒。
func speedTestVia(ctx context.Context, ob adapter.Outbound, rawURL string, duration time.Duration, maxBytes int64) (int64, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return 0, errors.New("测速地址必须是 http/https 链接")
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}

	start := time.Now()
	conn, err := ob.DialContext(ctx, "tcp", M.ParseSocksaddrHostPortStr(host, port))
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return conn, nil
		},
		DisableKeepAlives: true,
	}
	if u.Scheme == "https" {
		tr.TLSClientConfig = &tls.Config{
			ServerName: host,
			RootCAs:    adapter.RootPoolFromContext(ctx),
			NextProtos: []string{"http/1.1"},
		}
	}
	client := &http.Client{Transport: tr}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("测速地址返回 HTTP %d", resp.StatusCode)
	}

	deadline := time.Now().Add(duration)
	buf := make([]byte, 32*1024)
	var n int64
	for {
		if time.Now().After(deadline) {
			break
		}
		_ = conn.SetReadDeadline(deadline)
		m, rerr := resp.Body.Read(buf)
		n += int64(m)
		if rerr != nil {
			break
		}
		if maxBytes > 0 && n >= maxBytes {
			break
		}
	}
	if n == 0 {
		return 0, errors.New("测速未读到数据")
	}
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 {
		elapsed = 0.001
	}
	bps := int64(float64(n) / elapsed)
	if bps < 1 {
		bps = 1
	}
	return bps, nil
}

// SpeedTest 对指定节点做下行速度测试，返回字节/秒。引擎未运行时报错。
func (e *Engine) SpeedTest(id string) (int64, error) {
	e.mu.Lock()
	obm := e.outbounds
	running := e.instance != nil
	speedURL := e.Store.Settings().SpeedTestURL
	e.mu.Unlock()
	if !running || obm == nil {
		return 0, errors.New("引擎未运行")
	}
	if speedURL == "" {
		speedURL = DefaultSpeedTestURL
	}
	ob, ok := obm.Outbound(nodeTag(id))
	if !ok {
		return 0, errors.New("节点未加载")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return speedTestVia(ctx, ob, speedURL, speedTestDuration, speedTestMaxBytes)
}

// FormatSpeed 把字节/秒格式化为可读字符串。
func FormatSpeed(bps int64) string {
	if bps <= 0 {
		return "-"
	}
	const unit = 1024.0
	f := float64(bps)
	if f < unit {
		return fmt.Sprintf("%.0f B/s", f)
	}
	units := []string{"KB/s", "MB/s", "GB/s"}
	i := 0
	f /= unit
	for f >= unit && i < len(units)-1 {
		f /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}
