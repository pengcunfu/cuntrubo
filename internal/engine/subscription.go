package engine

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// ParseSubscription 解析订阅内容：自动识别
//   - sing-box / v2rayN 风格的 base64 节点链接列表（vmess://, vless://, trojan://, ss://, hysteria2://, tuic://, anytls://）
//   - 纯文本链接列表（每行一个）
//   - 单个节点链接
func ParseSubscription(content string) ([]Profile, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, fmt.Errorf("订阅内容为空")
	}

	// 尝试整体 base64 解码
	if decoded, ok := tryBase64Decode(content); ok {
		if proflies, err := parseLinkList(decoded); err == nil && len(proflies) > 0 {
			return proflies, nil
		}
	}

	// 直接按链接列表解析
	profiles, err := parseLinkList(content)
	if err == nil && len(profiles) > 0 {
		return profiles, nil
	}

	// 尝试 Clash YAML(key: vless / vmess / trojan / ss / hysteria2 / tuic)
	if profiles, err := parseClashYAML(content); err == nil && len(profiles) > 0 {
		return profiles, nil
	}

	// 单独一条链接
	if p, ok := parseShareLink(content); ok {
		return []Profile{p}, nil
	}
	return nil, fmt.Errorf("无法识别的订阅格式")
}

func parseLinkList(text string) ([]Profile, error) {
	var profiles []Profile
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if p, ok := parseShareLink(line); ok {
			profiles = append(profiles, p)
		}
	}
	if len(profiles) == 0 {
		return nil, fmt.Errorf("未找到有效节点链接")
	}
	return profiles, nil
}

func tryBase64Decode(s string) (string, bool) {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, " ", "")
	// 补齐 padding
	if m := len(s) % 4; m != 0 {
		s += strings.Repeat("=", 4-m)
	}
	decoded, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		// 尝试 URL 安全编码
		decoded, err = base64.URLEncoding.DecodeString(s)
		if err != nil {
			return "", false
		}
	}
	return string(decoded), true
}

// parseShareLink 解析一条分享链接。
func parseShareLink(link string) (Profile, bool) {
	switch {
	case strings.HasPrefix(link, "vmess://"):
		return parseVMess(link)
	case strings.HasPrefix(link, "vless://"):
		return parseVLESS(link)
	case strings.HasPrefix(link, "trojan://"):
		return parseTrojan(link)
	case strings.HasPrefix(link, "ss://"):
		return parseShadowsocks(link)
	case strings.HasPrefix(link, "hysteria2://"), strings.HasPrefix(link, "hy2://"):
		return parseHysteria2(link)
	case strings.HasPrefix(link, "tuic://"):
		return parseTUIC(link)
	case strings.HasPrefix(link, "anytls://"):
		return parseAnyTLS(link)
	}
	return Profile{}, false
}

func parseVLESS(link string) (Profile, bool) {
	u, err := url.Parse(link)
	if err != nil {
		return Profile{}, false
	}
	q := u.Query()
	p := Profile{
		Name:        decodeFragment(u.Fragment),
		Type:        "vless",
		Server:      u.Hostname(),
		UUID:        u.User.Username(),
		Flow:        q.Get("flow"),
		Network:     q.Get("type"),
		Path:        q.Get("path"),
		Host:        q.Get("host"),
		ServiceName: q.Get("serviceName"),
		SNI:         q.Get("sni"),
		ALPN:        q.Get("alpn"),
		Fingerprint: q.Get("fp"),
		PublicKey:   q.Get("pbk"),
		ShortID:     q.Get("sid"),
	}
	p.Port = atoi(u.Port())
	if p.Port == 0 {
		p.Port = 443
	}
	security := q.Get("security")
	p.TLS = security == "tls" || security == "reality" || security == "xtls"
	p.Insecure = q.Get("allowInsecure") == "1" || q.Get("insecure") == "1"
	if p.Network == "" {
		p.Network = "tcp"
	}
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.UUID != ""
}

func parseTrojan(link string) (Profile, bool) {
	u, err := url.Parse(link)
	if err != nil {
		return Profile{}, false
	}
	q := u.Query()
	p := Profile{
		Name:        decodeFragment(u.Fragment),
		Type:        "trojan",
		Server:      u.Hostname(),
		Password:    u.User.Username(),
		Network:     q.Get("type"),
		Path:        q.Get("path"),
		Host:        q.Get("host"),
		ServiceName: q.Get("serviceName"),
		SNI:         q.Get("sni"),
		ALPN:        q.Get("alpn"),
		Fingerprint: q.Get("fp"),
		TLS:         true,
	}
	p.Port = atoi(u.Port())
	if p.Port == 0 {
		p.Port = 443
	}
	p.Insecure = q.Get("allowInsecure") == "1" || q.Get("insecure") == "1"
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.Password != ""
}

func parseShadowsocks(link string) (Profile, bool) {
	// 两种格式：
	//   ss://BASE64(method:password)@host:port#name
	//   ss://BASE64(method:password@host:port)#name
	rest := strings.TrimPrefix(link, "ss://")
	var fragment string
	if i := strings.Index(rest, "#"); i >= 0 {
		fragment = rest[i+1:]
		rest = rest[:i]
	}
	p := Profile{Type: "shadowsocks", Name: decodeFragment(fragment)}

	if at := strings.LastIndex(rest, "@"); at >= 0 {
		userinfo := rest[:at]
		hostport := rest[at+1:]
		// userinfo 可能是 base64 或明文 method:password
		cred := userinfo
		if !strings.Contains(userinfo, ":") {
			if d, ok := tryBase64Decode(userinfo); ok {
				cred = d
			}
		}
		method, password, ok := strings.Cut(cred, ":")
		if !ok {
			return Profile{}, false
		}
		p.Method = method
		p.Password = password
		host, port, ok := splitHostPortLoose(hostport)
		if !ok {
			return Profile{}, false
		}
		p.Server, p.Port = host, port
	} else {
		// 整个都是 base64
		d, ok := tryBase64Decode(rest)
		if !ok {
			return Profile{}, false
		}
		// method:password@host:port
		cred, hostport, ok := strings.Cut(d, "@")
		if !ok {
			return Profile{}, false
		}
		method, password, ok := strings.Cut(cred, ":")
		if !ok {
			return Profile{}, false
		}
		p.Method, p.Password = method, password
		host, port, ok := splitHostPortLoose(hostport)
		if !ok {
			return Profile{}, false
		}
		p.Server, p.Port = host, port
	}
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.Port > 0 && p.Method != ""
}

func parseVMess(link string) (Profile, bool) {
	// vmess://BASE64(JSON)
	body := strings.TrimPrefix(link, "vmess://")
	decoded, ok := tryBase64Decode(body)
	if !ok {
		return Profile{}, false
	}
	var v struct {
		V    string `json:"v"`
		PS   string `json:"ps"`
		Add  string `json:"add"`
		Port any    `json:"port"`
		ID   string `json:"id"`
		Aid  any    `json:"aid"`
		Scy  string `json:"scy"`
		Net  string `json:"net"`
		Type string `json:"type"`
		Host string `json:"host"`
		Path string `json:"path"`
		TLS  string `json:"tls"`
		SNI  string `json:"sni"`
		Alpn string `json:"alpn"`
		FP   string `json:"fp"`
	}
	if err := json.Unmarshal([]byte(decoded), &v); err != nil {
		return Profile{}, false
	}
	p := Profile{
		Name:        v.PS,
		Type:        "vmess",
		Server:      v.Add,
		Port:        atoi(anyToString(v.Port)),
		UUID:        v.ID,
		AlterID:     atoi(anyToString(v.Aid)),
		Security:    v.Scy,
		Network:     v.Net,
		Host:        v.Host,
		Path:        v.Path,
		SNI:         v.SNI,
		ALPN:        v.Alpn,
		Fingerprint: v.FP,
		TLS:         v.TLS == "tls",
	}
	if p.Network == "" {
		p.Network = "tcp"
	}
	if p.Security == "" {
		p.Security = "auto"
	}
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.Port > 0 && p.UUID != ""
}

func parseHysteria2(link string) (Profile, bool) {
	u, err := url.Parse(link)
	if err != nil {
		return Profile{}, false
	}
	q := u.Query()
	p := Profile{
		Name:        decodeFragment(u.Fragment),
		Type:        "hysteria2",
		Server:      u.Hostname(),
		Password:    u.User.Username(),
		SNI:         q.Get("sni"),
		ObfsType:    q.Get("obfs"),
		ObfsPass:    q.Get("obfs-password"),
		ALPN:        q.Get("alpn"),
		Fingerprint: q.Get("fp"),
		TLS:         true,
	}
	if pw, ok := u.User.Password(); ok {
		p.Password = pw
	}
	p.Port = atoi(u.Port())
	if p.Port == 0 {
		p.Port = 443
	}
	p.Insecure = q.Get("insecure") == "1" || q.Get("allowInsecure") == "1"
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.Password != ""
}

func parseTUIC(link string) (Profile, bool) {
	u, err := url.Parse(link)
	if err != nil {
		return Profile{}, false
	}
	q := u.Query()
	p := Profile{
		Name:       decodeFragment(u.Fragment),
		Type:       "tuic",
		Server:     u.Hostname(),
		UUID:       u.User.Username(),
		SNI:        q.Get("sni"),
		Congestion: q.Get("congestion_control"),
		UDPRelay:   q.Get("udp_relay_mode"),
		ALPN:       q.Get("alpn"),
		Fingerprint: q.Get("fp"),
		TLS:        true,
	}
	if pw, ok := u.User.Password(); ok {
		p.Password = pw
	}
	p.Port = atoi(u.Port())
	if p.Port == 0 {
		p.Port = 443
	}
	p.Insecure = q.Get("allow_insecure") == "1" || q.Get("insecure") == "1"
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.Port > 0 && (p.UUID != "" || p.Password != "")
}

func parseAnyTLS(link string) (Profile, bool) {
	u, err := url.Parse(link)
	if err != nil {
		return Profile{}, false
	}
	q := u.Query()
	p := Profile{
		Name:        decodeFragment(u.Fragment),
		Type:        "anytls",
		Server:      u.Hostname(),
		Password:    u.User.Username(),
		SNI:         q.Get("sni"),
		Fingerprint: q.Get("fp"),
		ALPN:        q.Get("alpn"),
		TLS:         true,
	}
	p.Port = atoi(u.Port())
	if p.Port == 0 {
		p.Port = 443
	}
	p.Insecure = q.Get("insecure") == "1" || q.Get("allowInsecure") == "1"
	if p.Name == "" {
		p.Name = p.Server
	}
	return p, p.Server != "" && p.Password != ""
}

func decodeFragment(s string) string {
	if s == "" {
		return ""
	}
	if decoded, err := url.QueryUnescape(s); err == nil {
		return decoded
	}
	return s
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

func anyToString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.Itoa(int(t))
	case int:
		return strconv.Itoa(t)
	case json.Number:
		return t.String()
	}
	return ""
}

func splitHostPortLoose(hostport string) (string, int, bool) {
	hostport = strings.TrimSpace(hostport)
	if strings.HasPrefix(hostport, "[") {
		// IPv6
		end := strings.Index(hostport, "]")
		if end < 0 {
			return "", 0, false
		}
		host := hostport[1:end]
		rest := strings.TrimPrefix(hostport[end+1:], ":")
		return host, atoi(rest), true
	}
	i := strings.LastIndex(hostport, ":")
	if i < 0 {
		return "", 0, false
	}
	port := atoi(hostport[i+1:])
	if port <= 0 {
		return "", 0, false
	}
	return hostport[:i], port, true
}
