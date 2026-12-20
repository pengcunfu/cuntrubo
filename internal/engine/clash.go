package engine

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"gopkg.in/yaml.v3"
)

// parseClashYAML 解析 Clash / Clash.Meta 订阅中的 proxies 列表（常见字段子集）。
func parseClashYAML(content string) ([]Profile, error) {
	if !strings.Contains(content, "proxies:") {
		return nil, fmt.Errorf("非 Clash 配置")
	}
	var doc struct {
		Proxies []map[string]any `yaml:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, err
	}
	var out []Profile
	for _, m := range doc.Proxies {
		if p, ok := clashProxyToProfile(m); ok {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Clash 配置中未找到可用节点")
	}
	return out, nil
}

func clashProxyToProfile(m map[string]any) (Profile, bool) {
	str := func(k string) string {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
		return ""
	}
	num := func(k string) int {
		if v, ok := m[k]; ok {
			switch t := v.(type) {
			case int:
				return t
			case int64:
				return int(t)
			case float64:
				return int(t)
			}
		}
		return 0
	}
	boolean := func(k string) bool {
		if v, ok := m[k]; ok {
			if b, ok := v.(bool); ok {
				return b
			}
		}
		return false
	}

	typ := str("type")
	p := Profile{
		Name:        str("name"),
		Server:      str("server"),
		Port:        num("port"),
		SNI:         str("sni"),
		Fingerprint: str("client-fingerprint"),
	}
	switch typ {
	case "vless":
		p.Type = "vless"
		p.UUID = str("uuid")
		p.Flow = str("flow")
		p.Network = str("network")
		p.TLS = boolean("tls")
		if p.TLS {
			if p.SNI == "" {
				p.SNI = str("servername")
			}
			p.Insecure = boolean("skip-cert-verify")
			opts := mapAt(m, "reality-opts")
			if len(opts) > 0 {
				p.PublicKey = asString(opts["public-key"])
				p.ShortID = asString(opts["short-id"])
				p.TLS = true
			}
		}
		ws := mapAt(m, "ws-opts")
		if len(ws) > 0 {
			p.Network = "ws"
			p.Path = asString(ws["path"])
			if h := mapAt(ws, "headers"); len(h) > 0 {
				p.Host = asString(h["Host"])
				if p.Host == "" {
					p.Host = asString(h["host"])
				}
			}
		}
		grpc := mapAt(m, "grpc-opts")
		if len(grpc) > 0 {
			p.Network = "grpc"
			p.ServiceName = asString(grpc["grpc-service-name"])
		}
		if alpn, ok := m["alpn"].([]any); ok {
			var list []string
			for _, a := range alpn {
				list = append(list, asString(a))
			}
			p.ALPN = strings.Join(list, ",")
		}
	case "vmess":
		p.Type = "vmess"
		p.UUID = str("uuid")
		p.AlterID = num("alterId")
		p.Security = str("cipher")
		p.Network = str("network")
		p.TLS = boolean("tls")
		p.Insecure = boolean("skip-cert-verify")
		if ws := mapAt(m, "ws-opts"); len(ws) > 0 {
			p.Path = asString(ws["path"])
			if h := mapAt(ws, "headers"); len(h) > 0 {
				p.Host = asString(h["Host"])
			}
		}
		if grpc := mapAt(m, "grpc-opts"); len(grpc) > 0 {
			p.Network = "grpc"
			p.ServiceName = asString(grpc["grpc-service-name"])
		}
	case "trojan":
		p.Type = "trojan"
		p.Password = str("password")
		p.SNI = str("sni")
		p.Insecure = boolean("skip-cert-verify")
		p.Network = str("network")
		p.TLS = true
		if ws := mapAt(m, "ws-opts"); len(ws) > 0 {
			p.Path = asString(ws["path"])
			if h := mapAt(ws, "headers"); len(h) > 0 {
				p.Host = asString(h["Host"])
			}
		}
		if grpc := mapAt(m, "grpc-opts"); len(grpc) > 0 {
			p.Network = "grpc"
			p.ServiceName = asString(grpc["grpc-service-name"])
		}
	case "ss":
		p.Type = "shadowsocks"
		p.Method = str("cipher")
		p.Password = str("password")
	case "hysteria2":
		p.Type = "hysteria2"
		p.Password = str("password")
		p.SNI = str("sni")
		p.Insecure = boolean("skip-cert-verify")
		p.TLS = true
		if obfs := str("obfs"); obfs != "" {
			p.ObfsType = obfs
			p.ObfsPass = str("obfs-password")
		}
	case "tuic":
		p.Type = "tuic"
		p.UUID = str("uuid")
		p.Password = str("password")
		p.SNI = str("sni")
		p.Congestion = str("congestion-controller")
		p.UDPRelay = str("udp-relay-mode")
		p.Insecure = boolean("skip-cert-verify")
		p.TLS = true
	case "anytls":
		p.Type = "anytls"
		p.Password = str("password")
		p.SNI = str("sni")
		p.Insecure = boolean("skip-cert-verify")
		p.TLS = true
	default:
		return Profile{}, false
	}
	if p.Server == "" || p.Port <= 0 {
		return Profile{}, false
	}
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, true
}

func mapAt(m map[string]any, key string) map[string]any {
	if v, ok := m[key]; ok {
		if mm, ok := v.(map[string]any); ok {
			return mm
		}
	}
	return nil
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// FetchSubscription 用 net/http 获取订阅文本（由调用方传入 fetcher，便于 CLI/桌面复用）。
// 这里仅提供一个支持直接请求的简单实现。
func FetchSubscription(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("订阅地址必须是 http/https 链接")
	}
	resp, err := httpGet(rawURL)
	if err != nil {
		return "", err
	}
	// 有些服务端返回 base64 包裹，解析阶段再解码
	return resp, nil
}

// FormatSSLink 将 shadowsocks 节点编码回 ss:// 链接（仅用于展示/导出）。
func FormatSSLink(p Profile) string {
	cred := base64.StdEncoding.EncodeToString([]byte(p.Method + ":" + p.Password))
	return fmt.Sprintf("ss://%s@%s:%d#%s", cred, p.Server, p.Port, url.QueryEscape(p.Name))
}
