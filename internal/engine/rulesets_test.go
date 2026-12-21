package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/common/srs"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/option"
	sjson "github.com/sagernet/sing/common/json"
)

func testProfile() Profile {
	return Profile{
		ID: "n1", Name: "测试节点", Type: "shadowsocks",
		Server: "127.0.0.1", Port: 8388, Method: "aes-128-gcm", Password: "p",
	}
}

// TestEnsureRuleSets 验证内嵌规则集能写入数据目录且都是合法的 SRS 文件。
func TestEnsureRuleSets(t *testing.T) {
	dir := t.TempDir()
	rulesDir, err := EnsureRuleSets(dir)
	if err != nil {
		t.Fatalf("EnsureRuleSets: %v", err)
	}
	if rulesDir != filepath.Join(dir, "rulesets") {
		t.Fatalf("rulesets 目录不符: %s", rulesDir)
	}
	for _, spec := range builtinRuleSetSpecs {
		path := filepath.Join(rulesDir, spec.File)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", spec.File, err)
		}
		if !bytes.HasPrefix(data, []byte("SRS")) {
			t.Fatalf("%s 不是 SRS 文件", spec.File)
		}
		compat, err := srs.Read(bytes.NewReader(data), false)
		if err != nil {
			t.Fatalf("解析 %s 失败: %v", spec.File, err)
		}
		rs, err := compat.Upgrade()
		if err != nil {
			t.Fatalf("升级 %s 失败: %v", spec.File, err)
		}
		if len(rs.Rules) == 0 {
			t.Fatalf("%s 规则为空", spec.File)
		}
	}
}

// TestBuiltinRuleSetsLoadInBox 用 local rule_set 方式让 sing-box 实际加载内嵌规则集，
// 验证规则集格式、resolve 规则与 server 字段都能被引擎接受。
func TestBuiltinRuleSetsLoadInBox(t *testing.T) {
	rulesDir, err := EnsureRuleSets(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf(`{
		"log": {"level": "warn"},
		"dns": {
			"servers": [{"type": "local", "tag": "dns-local"}],
			"final": "dns-local"
		},
		"inbounds": [{"type": "mixed", "tag": "in", "listen": "127.0.0.1", "listen_port": %d}],
		"outbounds": [{"type": "direct", "tag": "direct"}],
		"route": {
			"rule_set": [
				{"type": "local", "tag": "geosite-cn", "format": "binary", "path": %q},
				{"type": "local", "tag": "geosite-!cn", "format": "binary", "path": %q},
				{"type": "local", "tag": "geoip-cn", "format": "binary", "path": %q}
			],
			"rules": [
				{"rule_set": ["geosite-cn"], "action": "route", "outbound": "direct"},
				{"rule_set": ["geosite-!cn"], "action": "route", "outbound": "direct"},
				{"action": "resolve", "server": "dns-local"},
				{"rule_set": ["geoip-cn"], "action": "route", "outbound": "direct"}
			],
			"final": "direct"
		}
	}`, freePort(t),
		filepath.Join(rulesDir, "geosite-cn.srs"),
		filepath.Join(rulesDir, "geosite-geolocation-not-cn.srs"),
		filepath.Join(rulesDir, "geoip-cn.srs"),
	)
	ctx := include.Context(context.Background())
	options, err := sjson.UnmarshalExtendedContext[option.Options](ctx, []byte(raw))
	if err != nil {
		t.Fatalf("解析配置失败: %v", err)
	}
	inst, err := box.New(box.Options{Context: ctx, Options: options})
	if err != nil {
		t.Fatalf("创建引擎失败: %v", err)
	}
	if err := inst.Start(); err != nil {
		_ = inst.Close()
		t.Fatalf("启动引擎失败: %v", err)
	}
	_ = inst.Close()
}

// TestBuildConfigSmartRoute 验证智能分流开启时的规则集定义、DNS 规则与路由规则顺序。
func TestBuildConfigSmartRoute(t *testing.T) {
	dir := t.TempDir()
	settings := DefaultSettings()
	settings.Mode = "rule"
	settings.DirectDomains = []string{"example.com"}

	raw, err := buildConfig(settings, []Profile{testProfile()}, "", dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateRawConfig(raw); err != nil {
		t.Fatalf("sing-box 无法解析生成的配置: %v", err)
	}

	var cfg sbConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}

	// 规则集：3 个远程规则集，initial_path 指向数据目录下的内置副本，下载经代理。
	if len(cfg.Route.RuleSet) != 3 {
		t.Fatalf("期望 3 个规则集，实际 %d", len(cfg.Route.RuleSet))
	}
	tags := map[string]bool{}
	for _, rs := range cfg.Route.RuleSet {
		tags[rs.Tag] = true
		if rs.Type != "remote" || rs.Format != "binary" || rs.URL == "" {
			t.Fatalf("规则集配置不完整: %+v", rs)
		}
		if rs.InitialPath == "" {
			t.Fatalf("规则集 %s 缺少 initial_path", rs.Tag)
		}
		if _, err := os.Stat(rs.InitialPath); err != nil {
			t.Fatalf("规则集 %s 初始文件不存在: %v", rs.Tag, err)
		}
		if rs.HTTPClient == nil || rs.HTTPClient.Detour != groupMain {
			t.Fatalf("规则集 %s 应经代理下载: %+v", rs.Tag, rs.HTTPClient)
		}
	}
	for _, want := range []string{ruleSetGeositeCN, ruleSetGeositeNotCN, ruleSetGeoIPCN} {
		if !tags[want] {
			t.Fatalf("缺少规则集 %s", want)
		}
	}

	// DNS 规则：国内域名规则集与自定义直连后缀走本地 DNS。
	if len(cfg.DNS.Rules) != 2 {
		t.Fatalf("DNS 规则数量不符: %+v", cfg.DNS.Rules)
	}
	if got := cfg.DNS.Rules[0]; got.Server != "dns-local" || len(got.RuleSet) != 1 || got.RuleSet[0] != ruleSetGeositeCN {
		t.Fatalf("DNS 规则[0] 不符: %+v", got)
	}
	if got := cfg.DNS.Rules[1]; got.Server != "dns-local" || len(got.DomainSuffix) != 1 || got.DomainSuffix[0] != "example.com" {
		t.Fatalf("DNS 规则[1] 不符: %+v", got)
	}

	// 路由规则顺序：嗅探 → DNS 劫持 → 私有地址 → 国内域名 → 直连后缀 → 国外域名 → 解析 → 国内 IP。
	rules := cfg.Route.Rules
	if len(rules) != 8 {
		t.Fatalf("路由规则数量不符: %d\n%+v", len(rules), rules)
	}
	checks := []struct {
		idx      int
		action   string
		outbound string
		ruleSet  string
		server   string
		private  bool
		suffix   bool
	}{
		{idx: 0, action: "sniff"},
		{idx: 1, action: "hijack-dns"},
		{idx: 2, action: "route", outbound: "direct", private: true},
		{idx: 3, action: "route", outbound: "direct", ruleSet: ruleSetGeositeCN},
		{idx: 4, action: "route", outbound: "direct", suffix: true},
		{idx: 5, action: "route", outbound: groupMain, ruleSet: ruleSetGeositeNotCN},
		{idx: 6, action: "resolve", server: "dns-local"},
		{idx: 7, action: "route", outbound: "direct", ruleSet: ruleSetGeoIPCN},
	}
	for _, c := range checks {
		r := rules[c.idx]
		if r.Action != c.action {
			t.Fatalf("规则[%d] action=%q，期望 %q", c.idx, r.Action, c.action)
		}
		if r.Outbound != c.outbound {
			t.Fatalf("规则[%d] outbound=%q，期望 %q", c.idx, r.Outbound, c.outbound)
		}
		if c.ruleSet != "" && (len(r.RuleSet) != 1 || r.RuleSet[0] != c.ruleSet) {
			t.Fatalf("规则[%d] rule_set=%v，期望 %s", c.idx, r.RuleSet, c.ruleSet)
		}
		if r.Server != c.server {
			t.Fatalf("规则[%d] server=%q，期望 %q", c.idx, r.Server, c.server)
		}
		if r.IPIsPrivate != c.private {
			t.Fatalf("规则[%d] ip_is_private=%v，期望 %v", c.idx, r.IPIsPrivate, c.private)
		}
		if (len(r.DomainSuffix) > 0) != c.suffix {
			t.Fatalf("规则[%d] domain_suffix 不符: %v", c.idx, r.DomainSuffix)
		}
	}
}

// TestBuildConfigSmartRouteDisabled 关闭智能分流时退化为仅直连域名后缀。
func TestBuildConfigSmartRouteDisabled(t *testing.T) {
	settings := DefaultSettings()
	settings.Mode = "rule"
	settings.SmartRoute = false
	settings.DirectDomains = []string{"example.com"}

	raw, err := buildConfig(settings, []Profile{testProfile()}, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateRawConfig(raw); err != nil {
		t.Fatalf("sing-box 无法解析生成的配置: %v", err)
	}
	var cfg sbConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Route.RuleSet) != 0 {
		t.Fatalf("关闭智能分流后不应包含规则集: %+v", cfg.Route.RuleSet)
	}
	if len(cfg.DNS.Rules) != 1 || len(cfg.DNS.Rules[0].RuleSet) != 0 {
		t.Fatalf("关闭智能分流后 DNS 规则应只剩直连后缀: %+v", cfg.DNS.Rules)
	}
	for _, r := range cfg.Route.Rules {
		if r.Action == "resolve" || len(r.RuleSet) > 0 {
			t.Fatalf("关闭智能分流后不应有规则集/解析规则: %+v", r)
		}
	}
}

// TestBuildConfigGlobalNoRuleSets 全局模式下不加载规则集（所有流量走节点）。
func TestBuildConfigGlobalNoRuleSets(t *testing.T) {
	settings := DefaultSettings()
	settings.Mode = "global"
	settings.SmartRoute = true

	raw, err := buildConfig(settings, []Profile{testProfile()}, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateRawConfig(raw); err != nil {
		t.Fatalf("sing-box 无法解析生成的配置: %v", err)
	}
	var cfg sbConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Route.RuleSet) != 0 {
		t.Fatalf("全局模式不应包含规则集: %+v", cfg.Route.RuleSet)
	}
	for _, r := range cfg.DNS.Rules {
		if len(r.RuleSet) > 0 {
			t.Fatalf("全局模式 DNS 规则不应引用规则集: %+v", r)
		}
	}
}

// TestBuildConfigDirectModeNoProxyDetour direct 模式没有 proxy 选择器，
// DNS 不应引用不存在的 proxy 出站。
func TestBuildConfigDirectModeNoProxyDetour(t *testing.T) {
	settings := DefaultSettings()
	settings.Mode = "direct"

	raw, err := buildConfig(settings, []Profile{testProfile()}, "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateRawConfig(raw); err != nil {
		t.Fatalf("sing-box 无法解析生成的配置: %v", err)
	}
	var cfg sbConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.DNS.Final != "dns-local" {
		t.Fatalf("direct 模式 DNS final 应为 dns-local，实际 %q", cfg.DNS.Final)
	}
	for _, s := range cfg.DNS.Servers {
		if s.Tag == "dns-remote" && s.Detour == groupMain {
			t.Fatal("direct 模式不应让远程 DNS 经不存在的 proxy 出站")
		}
	}
}

// TestSmartRouteDefaultOn 旧版本 settings.json 没有 smart_route 字段时默认开启，
// 显式写入 false 时保持关闭。
func TestSmartRouteDefaultOn(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"listen_addr":"127.0.0.1:7890"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !store.Settings().SmartRoute {
		t.Fatal("旧配置缺少 smart_route 字段时应默认开启")
	}

	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "settings.json"), []byte(`{"smart_route":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store2, err := NewStore(dir2)
	if err != nil {
		t.Fatal(err)
	}
	if store2.Settings().SmartRoute {
		t.Fatal("显式关闭 smart_route 后不应被重新开启")
	}
}
