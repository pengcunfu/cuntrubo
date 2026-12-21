//go:build windows

package main

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestSystemProxyRegistryRoundTrip 校验直接写注册表开关系统代理的行为，并恢复原始设置。
func TestSystemProxyRegistryRoundTrip(t *testing.T) {
	if err := wininetDLL.Load(); err != nil {
		t.Fatalf("加载 wininet.dll 失败: %v", err)
	}
	if err := procInternetSetOptionW.Find(); err != nil {
		t.Fatalf("查找 InternetSetOptionW 失败: %v", err)
	}

	// 保存原始值
	type snapshot struct {
		hasEnable   bool
		enable      uint32
		hasServer   bool
		server      string
		hasOverride bool
		override    string
	}
	var orig snapshot
	if k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsKey, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("ProxyEnable"); err == nil {
			orig.hasEnable, orig.enable = true, uint32(v)
		}
		if v, _, err := k.GetStringValue("ProxyServer"); err == nil {
			orig.hasServer, orig.server = true, v
		}
		if v, _, err := k.GetStringValue("ProxyOverride"); err == nil {
			orig.hasOverride, orig.override = true, v
		}
		k.Close()
	}
	t.Cleanup(func() {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, inetSettingsKey, registry.SET_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		if orig.hasEnable {
			_ = k.SetDWordValue("ProxyEnable", orig.enable)
		} else {
			_ = k.DeleteValue("ProxyEnable")
		}
		if orig.hasServer {
			_ = k.SetStringValue("ProxyServer", orig.server)
		} else {
			_ = k.DeleteValue("ProxyServer")
		}
		if orig.hasOverride {
			_ = k.SetStringValue("ProxyOverride", orig.override)
		} else {
			_ = k.DeleteValue("ProxyOverride")
		}
		notifyInetSettingsChanged()
	})

	if err := setSystemProxy("127.0.0.1:17890"); err != nil {
		t.Fatalf("setSystemProxy: %v", err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, inetSettingsKey, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue("ProxyEnable"); err != nil || v != 1 {
		t.Fatalf("ProxyEnable = %v, %v; want 1", v, err)
	}
	if v, _, err := k.GetStringValue("ProxyServer"); err != nil || v != "127.0.0.1:17890" {
		t.Fatalf("ProxyServer = %q, %v", v, err)
	}
	if v, _, err := k.GetStringValue("ProxyOverride"); err != nil || v != proxyOverride {
		t.Fatalf("ProxyOverride = %q, %v", v, err)
	}

	if err := clearSystemProxy(); err != nil {
		t.Fatalf("clearSystemProxy: %v", err)
	}
	if v, _, err := k.GetIntegerValue("ProxyEnable"); err != nil || v != 0 {
		t.Fatalf("ProxyEnable after clear = %v, %v; want 0", v, err)
	}
}
