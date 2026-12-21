package engine

import (
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
)

// sing-box 配置结构：先用标准 JSON 结构体生成配置，再交给 sing-box 的扩展 JSON 解码为 option.Options，
// 这样既能保留 sing-box 的完整校验，又不耦合它的 option 包细节。

type sbConfig struct {
	Log          sbLog           `json:"log"`
	DNS          sbDNS           `json:"dns"`
	Inbounds     []sbInbound     `json:"inbounds"`
	Outbounds    []sbOutbound    `json:"outbounds"`
	Route        sbRoute         `json:"route"`
	Experimental *sbExperimental `json:"experimental,omitempty"`
}

type sbLog struct {
	Level     string `json:"level"`
	Timestamp bool   `json:"timestamp"`
	Output    string `json:"output,omitempty"`
}

type sbDNS struct {
	Servers []sbDNSServer `json:"servers"`
	Rules   []sbDNSRule   `json:"rules,omitempty"`
	Final   string        `json:"final,omitempty"`
}

type sbDNSServer struct {
	Type       string    `json:"type"`
	Tag        string    `json:"tag"`
	Server     string    `json:"server,omitempty"`
	ServerPort int       `json:"server_port,omitempty"`
	Path       string    `json:"path,omitempty"`
	TLS        *sbOutTLS `json:"tls,omitempty"`
	Detour     string    `json:"detour,omitempty"`
}

type sbDNSRule struct {
	DomainSuffix []string `json:"domain_suffix,omitempty"`
	RuleSet      []string `json:"rule_set,omitempty"`
	Server       string   `json:"server,omitempty"`
}

type sbInbound struct {
	Type       string `json:"type"`
	Tag        string `json:"tag"`
	Listen     string `json:"listen,omitempty"`
	ListenPort int    `json:"listen_port,omitempty"`
}

type sbOutbound struct {
	Type       string       `json:"type"`
	Tag        string       `json:"tag"`
	Server     string       `json:"server,omitempty"`
	ServerPort int          `json:"server_port,omitempty"`
	UUID       string       `json:"uuid,omitempty"`
	Password   string       `json:"password,omitempty"`
	Flow       string       `json:"flow,omitempty"`
	Method     string       `json:"method,omitempty"`
	Security   string       `json:"security,omitempty"`
	AlterID    int          `json:"alter_id,omitempty"`
	Network    string       `json:"network,omitempty"`
	TLS        *sbOutTLS    `json:"tls,omitempty"`
	Transport  *sbTransport `json:"transport,omitempty"`
	Multiplex  *sbMultiplex `json:"multiplex,omitempty"`
	Obfs       *sbObfs      `json:"obfs,omitempty"`
	CongestionControl string `json:"congestion_control,omitempty"`
	UDPRelayMode      string `json:"udp_relay_mode,omitempty"`
	Outbounds  []string     `json:"outbounds,omitempty"`
	Default    string       `json:"default,omitempty"`
}

type sbOutTLS struct {
	Enabled    bool       `json:"enabled"`
	ServerName string     `json:"server_name,omitempty"`
	Insecure   bool       `json:"insecure,omitempty"`
	ALPN       []string   `json:"alpn,omitempty"`
	UTLS       *sbUTLS    `json:"utls,omitempty"`
	Reality    *sbReality `json:"reality,omitempty"`
}

type sbUTLS struct {
	Enabled     bool   `json:"enabled"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type sbReality struct {
	Enabled   bool   `json:"enabled"`
	PublicKey string `json:"public_key,omitempty"`
	ShortID   string `json:"short_id,omitempty"`
}

type sbTransport struct {
	Type        string            `json:"type"`
	Path        string            `json:"path,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	ServiceName string            `json:"service_name,omitempty"`
}

type sbMultiplex struct {
	Enabled  bool   `json:"enabled"`
	Protocol string `json:"protocol,omitempty"`
}

type sbObfs struct {
	Type     string `json:"type"`
	Password string `json:"password,omitempty"`
}

type sbRoute struct {
	Rules                 []sbRouteRule `json:"rules,omitempty"`
	RuleSet               []sbRuleSet   `json:"rule_set,omitempty"`
	Final                 string        `json:"final,omitempty"`
	AutoDetectInterface   bool          `json:"auto_detect_interface,omitempty"`
	DefaultDomainResolver string        `json:"default_domain_resolver,omitempty"`
}

type sbRouteRule struct {
	Action       string   `json:"action,omitempty"`
	Outbound     string   `json:"outbound,omitempty"`
	Protocol     []string `json:"protocol,omitempty"`
	DomainSuffix []string `json:"domain_suffix,omitempty"`
	RuleSet      []string `json:"rule_set,omitempty"`
	Server       string   `json:"server,omitempty"` // resolve 动作使用的 DNS 服务器
	IPIsPrivate  bool     `json:"ip_is_private,omitempty"`
	Inbound      []string `json:"inbound,omitempty"`
}

// sbRuleSet 定义远程规则集（sing-box rule_set）。
type sbRuleSet struct {
	Type           string        `json:"type"`
	Tag            string        `json:"tag"`
	Format         string        `json:"format,omitempty"`
	URL            string        `json:"url,omitempty"`
	InitialPath    string        `json:"initial_path,omitempty"`
	UpdateInterval string        `json:"update_interval,omitempty"`
	HTTPClient     *sbHTTPClient `json:"http_client,omitempty"`
}

type sbHTTPClient struct {
	Detour string `json:"detour,omitempty"`
}

type sbExperimental struct {
	CacheFile *sbCacheFile `json:"cache_file,omitempty"`
	ClashAPI  *sbClashAPI  `json:"clash_api,omitempty"`
}

type sbCacheFile struct {
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
}

type sbClashAPI struct {
	ExternalController string `json:"external_controller,omitempty"`
	Secret             string `json:"secret,omitempty"`
}

// 主选择器 tag 与节点出站 tag 前缀。
const (
	outTagPrefix = "node-"
	groupMain    = "proxy"
)

func nodeTag(id string) string { return outTagPrefix + id }

// buildConfig 根据当前设置与节点列表生成 sing-box 配置 JSON。
// dataDir 用于存放内置分流规则集；为空或 SmartRoute 关闭时退化为仅按直连域名后缀分流。
func buildConfig(settings Settings, profiles []Profile, logPath string, dataDir string) ([]byte, error) {
	la, err := parseListen(settings.ListenAddr)
	if err != nil {
		return nil, err
	}

	mode := settings.Mode
	if mode != "global" && mode != "direct" {
		mode = "rule"
	}

	cfg := sbConfig{
		Log: sbLog{
			Level:     normalizeLogLevel(settings.LogLevel),
			Timestamp: true,
			Output:    logPath,
		},
	}

	// 出站：direct + 各节点。
	var nodeTags []string
	for _, p := range profiles {
		ob, err := profileToOutbound(p)
		if err != nil {
			return nil, err
		}
		cfg.Outbounds = append(cfg.Outbounds, ob)
		nodeTags = append(nodeTags, ob.Tag)
	}
	cfg.Outbounds = append(cfg.Outbounds, sbOutbound{Type: "direct", Tag: "direct"})

	// 选择器（global/rule 模式下作为默认出站）。
	hasProxyGroup := len(nodeTags) > 0 && mode != "direct"
	if hasProxyGroup {
		defaultTag := nodeTags[0]
		if settings.Selected != "" {
			for _, p := range profiles {
				if p.ID == settings.Selected {
					defaultTag = nodeTag(p.ID)
					break
				}
			}
		}
		selector := sbOutbound{
			Type:      "selector",
			Tag:       groupMain,
			Outbounds: nodeTags,
			Default:   defaultTag,
		}
		cfg.Outbounds = append([]sbOutbound{selector}, cfg.Outbounds...)
	}

	// 智能分流：规则模式且有节点时启用内置规则集（geosite-cn / geosite-!cn / geoip-cn）。
	// 规则集文件缺失时回退为仅按直连域名后缀分流，不影响代理启动。
	rulesetsDir := ""
	smartRules := settings.SmartRoute && mode == "rule" && len(nodeTags) > 0
	if smartRules {
		if dir, err := EnsureRuleSets(dataDir); err == nil {
			rulesetsDir = dir
		} else {
			smartRules = false
		}
	}

	// DNS：国内域名走本地 DNS，其余域名走 DoH。
	// 远程 DoH 经代理出站（detour: proxy）访问 1.1.1.1，避免国内网络直接阻断 DoH，也避免拿到被污染的 IP。
	remoteDNS := sbDNSServer{
		Type: "https", Tag: "dns-remote",
		Server: "1.1.1.1", ServerPort: 443, Path: "/dns-query",
		TLS: &sbOutTLS{Enabled: true, ServerName: "cloudflare-dns.com"},
	}
	useRemoteDNS := hasProxyGroup
	if hasProxyGroup {
		remoteDNS.Detour = groupMain
	}
	cfg.DNS = sbDNS{
		Servers: []sbDNSServer{
			{Type: "local", Tag: "dns-local"},
			remoteDNS,
		},
		Final: "dns-remote",
	}
	if smartRules {
		// 国内域名规则集走本地 DNS，保证国内 CDN 解析到就近节点。
		cfg.DNS.Rules = append(cfg.DNS.Rules, sbDNSRule{
			RuleSet: []string{ruleSetGeositeCN},
			Server:  "dns-local",
		})
	}
	if len(settings.DirectDomains) > 0 {
		cfg.DNS.Rules = append(cfg.DNS.Rules, sbDNSRule{
			DomainSuffix: append([]string{}, settings.DirectDomains...),
			Server:       "dns-local",
		})
	}
	if !useRemoteDNS {
		cfg.DNS.Final = "dns-local"
	}

	// 入口：混合代理（HTTP + SOCKS5 同端口）。
	cfg.Inbounds = []sbInbound{
		{Type: "mixed", Tag: "mixed-in", Listen: la.host, ListenPort: la.port},
	}

	// 路由。
	cfg.Route = sbRoute{
		AutoDetectInterface:   true,
		DefaultDomainResolver: "dns-local",
	}
	switch mode {
	case "direct":
		cfg.Route.Final = "direct"
	case "global":
		cfg.Route.Final = groupMain
	default: // rule
		if len(nodeTags) > 0 {
			cfg.Route.Final = groupMain
		} else {
			cfg.Route.Final = "direct"
		}
	}

	// 规则集定义：内嵌副本作为 initial_path，远程更新经代理节点下载并缓存到 cache.db。
	if smartRules {
		cfg.Route.RuleSet = make([]sbRuleSet, 0, len(builtinRuleSetSpecs))
		for _, spec := range builtinRuleSetSpecs {
			cfg.Route.RuleSet = append(cfg.Route.RuleSet, sbRuleSet{
				Type:           "remote",
				Tag:            spec.Tag,
				Format:         "binary",
				URL:            spec.URL,
				InitialPath:    filepath.Join(rulesetsDir, spec.File),
				UpdateInterval: ruleSetUpdateInterval,
				HTTPClient:     &sbHTTPClient{Detour: groupMain},
			})
		}
	}

	// 通用规则：嗅探协议 + DNS 劫持（先嗅探，才能识别出 DNS 协议）。
	cfg.Route.Rules = append(cfg.Route.Rules,
		sbRouteRule{Action: "sniff"},
		sbRouteRule{Action: "hijack-dns", Protocol: []string{"dns"}},
	)
	if mode == "rule" && len(nodeTags) > 0 {
		// 私有地址直连。
		cfg.Route.Rules = append(cfg.Route.Rules, sbRouteRule{
			Action: "route", Outbound: "direct", IPIsPrivate: true,
		})
		if smartRules {
			// 国内域名直连（规则集覆盖 .cn 及大量使用 .com 等域名的国内站点）。
			cfg.Route.Rules = append(cfg.Route.Rules, sbRouteRule{
				Action: "route", Outbound: "direct",
				RuleSet: []string{ruleSetGeositeCN},
			})
		}
		// 直连域名后缀（内置 + 自定义）。
		if len(settings.DirectDomains) > 0 {
			cfg.Route.Rules = append(cfg.Route.Rules, sbRouteRule{
				Action: "route", Outbound: "direct",
				DomainSuffix: append([]string{}, settings.DirectDomains...),
			})
		}
		if smartRules {
			// 已知国外域名强制走代理，避免因解析到国内 CDN IP 而被误判为国内站点直连。
			cfg.Route.Rules = append(cfg.Route.Rules, sbRouteRule{
				Action: "route", Outbound: groupMain,
				RuleSet: []string{ruleSetGeositeNotCN},
			})
			// 其余域名用本地 DNS 解析出 IP，供国内 IP 规则判断（不依赖代理，避免解析延迟与循环）。
			cfg.Route.Rules = append(cfg.Route.Rules, sbRouteRule{
				Action: "resolve", Server: "dns-local",
			})
			// 国内 IP 直连（兜底未收录的国内站点与直接 IP 访问）。
			cfg.Route.Rules = append(cfg.Route.Rules, sbRouteRule{
				Action: "route", Outbound: "direct",
				RuleSet: []string{ruleSetGeoIPCN},
			})
		}
	}

	// 实验特性：缓存（记忆选择器选中项，由 Engine 填充真实路径）+ Clash API。
	cfg.Experimental = &sbExperimental{
		CacheFile: &sbCacheFile{Enabled: true},
	}
	if settings.ClashAPI && settings.ClashAPIAddr != "" {
		cfg.Experimental.ClashAPI = &sbClashAPI{
			ExternalController: settings.ClashAPIAddr,
			Secret:             settings.ClashAPISecret,
		}
	}

	return json.MarshalIndent(cfg, "", "  ")
}

type listenAddr struct {
	host string
	port int
}

func parseListen(addr string) (listenAddr, error) {
	if !strings.Contains(addr, ":") {
		return listenAddr{}, fmt.Errorf("监听地址格式错误，应为 host:port：%s", addr)
	}
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return listenAddr{}, fmt.Errorf("监听地址格式错误：%w", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return listenAddr{}, fmt.Errorf("监听端口无效：%s", portStr)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return listenAddr{host: host, port: port}, nil
}

func normalizeLogLevel(level string) string {
	switch level {
	case "trace", "debug", "info", "warn", "error", "fatal", "panic":
		return level
	case "warning":
		return "warn"
	default:
		return "info"
	}
}

func profileToOutbound(p Profile) (sbOutbound, error) {
	ob := sbOutbound{
		Type:       p.Type,
		Tag:        nodeTag(p.ID),
		Server:     p.Server,
		ServerPort: p.Port,
	}
	if p.Server == "" || p.Port <= 0 || p.Port > 65535 {
		return ob, fmt.Errorf("节点 %s 缺少有效的服务器地址或端口", p.Name)
	}

	tls := &sbOutTLS{
		Enabled:    true,
		ServerName: p.SNI,
		Insecure:   p.Insecure,
	}
	if p.ALPN != "" {
		tls.ALPN = splitCSV(p.ALPN)
	}
	if p.PublicKey != "" {
		tls.Reality = &sbReality{Enabled: true, PublicKey: p.PublicKey, ShortID: p.ShortID}
		fp := p.Fingerprint
		if fp == "" {
			fp = "chrome"
		}
		tls.UTLS = &sbUTLS{Enabled: true, Fingerprint: fp}
	} else if p.Fingerprint != "" {
		tls.UTLS = &sbUTLS{Enabled: true, Fingerprint: p.Fingerprint}
	}
	if tls.ServerName == "" {
		tls.ServerName = p.Server
	}

	transport := buildTransport(p)

	switch p.Type {
	case "vless":
		if p.UUID == "" {
			return ob, fmt.Errorf("节点 %s 缺少 UUID", p.Name)
		}
		ob.UUID = p.UUID
		ob.Flow = p.Flow
		if p.TLSUsed() {
			ob.TLS = tls
		}
		ob.Transport = transport
	case "vmess":
		if p.UUID == "" {
			return ob, fmt.Errorf("节点 %s 缺少 UUID", p.Name)
		}
		ob.UUID = p.UUID
		ob.AlterID = p.AlterID
		ob.Security = p.Security
		if ob.Security == "" {
			ob.Security = "auto"
		}
		if p.TLSUsed() {
			ob.TLS = tls
		}
		ob.Transport = transport
	case "trojan":
		ob.Password = p.Password
		ob.TLS = tls
		ob.Transport = transport
	case "shadowsocks":
		ob.Method = p.Method
		ob.Password = p.Password
	case "hysteria2":
		ob.Password = p.Password
		ob.TLS = tls
		if p.ObfsType != "" {
			ob.Obfs = &sbObfs{Type: p.ObfsType, Password: p.ObfsPass}
		}
	case "tuic":
		ob.UUID = p.UUID
		ob.Password = p.Password
		ob.TLS = tls
		ob.CongestionControl = p.Congestion
		ob.UDPRelayMode = p.UDPRelay
	case "anytls":
		ob.Password = p.Password
		ob.TLS = tls
	default:
		return ob, fmt.Errorf("不支持的节点类型：%s", p.Type)
	}

	if p.Multiplex {
		ob.Multiplex = &sbMultiplex{Enabled: true, Protocol: "h2mux"}
	}
	return ob, nil
}

// TLSUsed 判断节点出站是否启用 TLS。
func (p Profile) TLSUsed() bool {
	if p.Type == "trojan" || p.Type == "hysteria2" || p.Type == "tuic" || p.Type == "anytls" {
		return true
	}
	// vless / vmess 的 TLS 是可选的。
	return p.TLS || p.SNI != "" || p.PublicKey != "" || p.Insecure || p.Fingerprint != ""
}

func buildTransport(p Profile) *sbTransport {
	switch p.Network {
	case "ws":
		t := &sbTransport{Type: "ws", Path: p.Path}
		if t.Path == "" {
			t.Path = "/"
		}
		if p.Host != "" {
			t.Headers = map[string]string{"Host": p.Host}
		}
		return t
	case "grpc":
		return &sbTransport{Type: "grpc", ServiceName: p.ServiceName}
	case "h2", "http":
		t := &sbTransport{Type: "http", Path: p.Path}
		if t.Path == "" {
			t.Path = "/"
		}
		if p.Host != "" {
			t.Headers = map[string]string{"Host": p.Host}
		}
		return t
	}
	return nil
}

func splitCSV(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			part := strings.TrimSpace(s[start:i])
			if part != "" {
				out = append(out, part)
			}
			start = i + 1
		}
	}
	return out
}

// ValidateListen 校验监听地址，返回解析后的 host:port。
func ValidateListen(addr string) (string, error) {
	la, err := parseListen(addr)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%d", la.host, la.port), nil
}

// BuildRawConfig 生成 sing-box 配置 JSON。dataDir 用于存放内置分流规则集。
func BuildRawConfig(settings Settings, profiles []Profile, logPath string, dataDir string) ([]byte, error) {
	return buildConfig(settings, profiles, logPath, dataDir)
}

// DumpConfig 返回脱敏后的配置文本，供 `config` 命令查看。
func DumpConfig(settings Settings, profiles []Profile, dataDir string) string {
	raw, err := buildConfig(settings, profiles, "", dataDir)
	if err != nil {
		return fmt.Sprintf("generate config failed: %v\n", err)
	}
	text := string(raw)
	// 脱敏处理：把敏感字段的值替换为 ******
	masked, err := maskConfigJSON(raw)
	if err != nil {
		return text
	}
	return string(masked)
}
