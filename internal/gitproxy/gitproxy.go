// Package gitproxy 管理 Git 的全局 HTTP 代理配置。
//
// 通过 `git config --global http.proxy / https.proxy` 写入用户级配置，
// 对 github.com 等 HTTPS 远端生效，且不改动系统代理设置。
package gitproxy

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"
)

// keys 是 Git 代理相关配置键：http.proxy 用于 http:// 远端，
// https.proxy 用于 https:// 远端（Git 按目标 URL 的协议区分二者）。
var keys = []string{"http.proxy", "https.proxy"}

// URLFromListen 把混合代理监听地址（如 127.0.0.1:7890）转成 Git 可用的代理 URL。
// 监听 0.0.0.0 / :: 等通配地址时回退到 127.0.0.1，因为 Git 无法连接通配地址。
func URLFromListen(listenAddr string) (string, error) {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return "", fmt.Errorf("监听地址格式错误（应为 host:port）：%s", listenAddr)
	}
	if port == "" {
		return "", fmt.Errorf("监听地址缺少端口：%s", listenAddr)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

// Set 把 Git 全局代理设为 proxyURL（空字符串等价于 Clear）。
func Set(proxyURL string) error {
	proxyURL = strings.TrimSpace(proxyURL)
	if proxyURL == "" {
		return Clear()
	}
	for _, k := range keys {
		if _, err := output("config", "--global", "--replace-all", k, proxyURL); err != nil {
			return err
		}
	}
	return nil
}

// Clear 移除 Git 全局代理配置。键不存在时视为成功，保证幂等。
func Clear() error {
	var firstErr error
	for _, k := range keys {
		// --unset-all 在键不存在时退出码为 5，忽略。
		if _, err := output("config", "--global", "--unset-all", k); err != nil && !isExitCode(err, 5) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Get 返回当前 Git 全局代理配置（http.proxy 优先，为空则取 https.proxy）。
func Get() (string, error) {
	httpProxy, err := get("http.proxy")
	if err != nil {
		return "", err
	}
	if httpProxy != "" {
		return httpProxy, nil
	}
	return get("https.proxy")
}

// Enabled 判断 Git 全局代理是否已配置。
func Enabled() (bool, error) {
	v, err := Get()
	if err != nil {
		return false, err
	}
	return v != "", nil
}

func get(key string) (string, error) {
	out, err := output("config", "--global", "--get-all", key)
	if err != nil {
		// git config --get-all 在键不存在时退出码为 1，视为未设置。
		if isExitCode(err, 1) {
			return "", nil
		}
		return "", err
	}
	lines := strings.Split(strings.TrimRight(out, "\r\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if v := strings.TrimSpace(lines[i]); v != "" {
			return v, nil
		}
	}
	return "", nil
}

// isExitCode 判断 err 是否为退出码 code 的 *exec.ExitError。
func isExitCode(err error, code int) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ExitCode() == code
}

// output 运行 git 命令并返回标准输出；失败时把 stderr 拼进错误信息。
func output(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	prepareCmd(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", fmt.Errorf("git %s 失败: %v (%s)", strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("git %s 失败: %w", strings.Join(args, " "), err)
	}
	return stdout.String(), nil
}
