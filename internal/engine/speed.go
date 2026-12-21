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
	// speedTestDuration 单节点测速的最长统计时长；实际通常会在吞吐稳定后提前结束。
	speedTestDuration = 2 * time.Second
	speedTestMaxBytes = 20 << 20 // 最多读 20MB

	// 自适应提前结束参数：跳过短暂预热后，至少统计 400ms；
	// 之后按 150ms 窗口采样，连续 3 个窗口吞吐波动不超过 12% 即认为稳定并结束。
	speedTestWarmup          = 100 * time.Millisecond
	speedTestMinMeasure      = 400 * time.Millisecond
	speedTestSampleWindow    = 150 * time.Millisecond
	speedTestStableWindows   = 3
	speedTestStableTolerance = 0.12
)

// speedWindowsStable 判断最近若干个采样窗口的吞吐是否稳定（极差 / 最大值 <= 容差）。
func speedWindowsStable(rates []float64) bool {
	if len(rates) < speedTestStableWindows {
		return false
	}
	minRate, maxRate := rates[0], rates[0]
	for _, r := range rates[1:] {
		if r < minRate {
			minRate = r
		}
		if r > maxRate {
			maxRate = r
		}
	}
	if maxRate <= 0 {
		return false
	}
	return (maxRate-minRate)/maxRate <= speedTestStableTolerance
}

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

	conn, err := ob.DialContext(ctx, "tcp", M.ParseSocksaddrHostPortStr(host, port))
	if err != nil {
		return 0, err
	}
	defer conn.Close()

	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return conn, nil
		},
		DisableKeepAlives:  true,
		DisableCompression: true,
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

	// 握手（TCP/TLS）与首包耗时不计入吞吐；再跳过短暂预热阶段（TCP 慢启动），
	// 只统计稳定传输阶段，避免把建连延迟算进带宽导致数值偏低。
	// 吞吐稳定后提前结束，常见节点约 0.5~0.8 秒完成，最慢不超过 duration。
	bodyStart := time.Now()
	warmup := speedTestWarmup
	if warmup > duration/4 {
		warmup = duration / 4
	}
	if warmup < 0 {
		warmup = 0
	}
	minMeasure := speedTestMinMeasure
	if minMeasure > duration {
		minMeasure = duration
	}
	measureStart := bodyStart.Add(warmup)
	minEnd := measureStart.Add(minMeasure)
	deadline := measureStart.Add(duration)

	buf := make([]byte, 32*1024)
	var counted, total int64
	var prevBytes int64
	prevSample := measureStart
	windowRates := make([]float64, 0, speedTestStableWindows)
	for {
		if !time.Now().Before(deadline) {
			break
		}
		_ = conn.SetReadDeadline(deadline)
		m, rerr := resp.Body.Read(buf)
		now := time.Now()
		total += int64(m)
		if !now.Before(measureStart) {
			counted += int64(m)
			// 按固定时间窗口采样吞吐，用于判断是否已经稳定
			if now.Sub(prevSample) >= speedTestSampleWindow {
				dt := now.Sub(prevSample).Seconds()
				if dt > 0 {
					windowRates = append(windowRates, float64(counted-prevBytes)/dt)
					if len(windowRates) > speedTestStableWindows {
						windowRates = windowRates[len(windowRates)-speedTestStableWindows:]
					}
				}
				prevSample = now
				prevBytes = counted
			}
			// 至少统计 minMeasure 且连续多个窗口稳定后提前结束
			if !now.Before(minEnd) && speedWindowsStable(windowRates) {
				break
			}
		}
		if rerr != nil {
			break
		}
		if maxBytes > 0 && total >= maxBytes {
			break
		}
	}

	endedAt := time.Now()
	measureElapsed := endedAt.Sub(measureStart)
	var bps int64
	if counted > 0 && measureElapsed >= minMeasure {
		elapsed := measureElapsed.Seconds()
		if elapsed <= 0 {
			elapsed = 0.001
		}
		bps = int64(float64(counted) / elapsed)
	} else if total > 0 {
		// 数据在统计窗口结束前就传输完毕（小文件或极快链路），退回按整体传输时间计算。
		elapsed := endedAt.Sub(bodyStart).Seconds()
		if elapsed <= 0 {
			elapsed = 0.001
		}
		bps = int64(float64(total) / elapsed)
	} else {
		return 0, errors.New("测速未读到数据")
	}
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
