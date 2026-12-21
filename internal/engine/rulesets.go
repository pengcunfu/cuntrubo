package engine

import (
	"bytes"
	"embed"
	"errors"
	"os"
	"path/filepath"
)

// 内置分流规则集（sing-box .srs 二进制格式）。
// 数据来源：
//   - https://github.com/SagerNet/sing-geosite（geosite-cn / geosite-geolocation-!cn）
//   - https://github.com/SagerNet/sing-geoip（geoip-cn）
//
// 随程序内嵌一份初始副本，首次启动无需联网即可生效；
// 运行中 sing-box 会按 update_interval 经代理节点自动更新，并缓存到 cache.db。

//go:embed assets/rulesets/*.srs
var builtinRuleSetFS embed.FS

const (
	ruleSetGeositeCN    = "geosite-cn"
	ruleSetGeositeNotCN = "geosite-!cn"
	ruleSetGeoIPCN      = "geoip-cn"

	// 规则集自动更新间隔（7 天）。
	ruleSetUpdateInterval = "168h"
)

// ruleSetSpec 描述一个内置规则集。
type ruleSetSpec struct {
	Tag   string // sing-box 配置中的 rule_set tag
	URL   string // 远程更新地址
	Asset string // 内嵌资源路径
	File  string // 写入数据目录的文件名
}

var builtinRuleSetSpecs = []ruleSetSpec{
	{
		Tag:   ruleSetGeositeCN,
		URL:   "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-cn.srs",
		Asset: "assets/rulesets/geosite-cn.srs",
		File:  "geosite-cn.srs",
	},
	{
		Tag:   ruleSetGeositeNotCN,
		URL:   "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-geolocation-!cn.srs",
		Asset: "assets/rulesets/geosite-geolocation-not-cn.srs",
		File:  "geosite-geolocation-not-cn.srs",
	},
	{
		Tag:   ruleSetGeoIPCN,
		URL:   "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs",
		Asset: "assets/rulesets/geoip-cn.srs",
		File:  "geoip-cn.srs",
	},
}

// EnsureRuleSets 把内嵌的内置规则集写入 <dataDir>/rulesets/，返回该目录路径。
// 文件内容未变化时不重复写入；已有文件被远程更新替换的情况不会发生在该目录
// （远程更新结果保存在 cache.db，此目录仅作为首次启动/缓存丢失时的初始副本）。
func EnsureRuleSets(dataDir string) (string, error) {
	if dataDir == "" {
		return "", errors.New("数据目录为空")
	}
	dir := filepath.Join(dataDir, "rulesets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, spec := range builtinRuleSetSpecs {
		data, err := builtinRuleSetFS.ReadFile(spec.Asset)
		if err != nil {
			return "", err
		}
		path := filepath.Join(dir, spec.File)
		if cur, err := os.ReadFile(path); err == nil && bytes.Equal(cur, data) {
			continue
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}
