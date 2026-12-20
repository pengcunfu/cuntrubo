package engine

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var subHTTPClient = &http.Client{Timeout: 30 * time.Second}

func httpGet(rawURL string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "cuntrubo/"+Version+" (clash-verge/v1.0)")
	req.Header.Set("Accept", "*/*")
	resp, err := subHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求订阅失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("订阅服务器返回状态码 %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", fmt.Errorf("读取订阅内容失败: %w", err)
	}
	text := strings.TrimSpace(string(body))
	if text == "" {
		return "", fmt.Errorf("订阅内容为空")
	}
	return text, nil
}
