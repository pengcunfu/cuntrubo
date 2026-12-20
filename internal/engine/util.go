package engine

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

// SourceManual 是手动添加节点的来源标记。
const SourceManual = "manual"

// BuiltinDirectDomains 返回内置直连域名规则（CN 域名 + 私有/本地域名）。
func BuiltinDirectDomains() []string {
	return []string{
		// 私有/本地
		"localhost",
		"local",
		"lan",
		"arpa",
		// 常见国内服务
		"cn",
		"baidu.com",
		"bdstatic.com",
		"bdimg.com",
		"qq.com",
		"qpic.cn",
		"qlogo.cn",
		"gtimg.com",
		"tencent.com",
		"weixin.qq.com",
		"wechat.com",
		"taobao.com",
		"tmall.com",
		"alipay.com",
		"alicdn.com",
		"aliyun.com",
		"alikunlun.com",
		"jd.com",
		"360buyimg.com",
		"weibo.com",
		"sinaimg.cn",
		"sina.com.cn",
		"163.com",
		"126.com",
		"127.net",
		"bilibili.com",
		"hdslb.com",
		"bilivideo.com",
		"douyin.com",
		"douyinpic.com",
		"ixigua.com",
		"zhihu.com",
		"zhimg.com",
		"xiaohongshu.com",
		"xhscdn.com",
		"meituan.com",
		"dianping.com",
		"ctrip.com",
		"ele.me",
		"pinduoduo.com",
		"yangkeduo.com",
		"mi.com",
		"xiaomi.com",
		"miui.com",
		"huawei.com",
		"hicloud.com",
		"oppo.com",
		"vivo.com",
		"csdn.net",
		"gitee.com",
		"cnblogs.com",
		"jiemian.com",
		"toutiao.com",
		"byteimg.com",
		"snssdk.com",
		"amemv.com",
		"kuaishou.com",
		"yximgs.com",
		"douban.com",
		"doubanio.com",
		"netease.com",
		"126.net",
		"music.126.net",
		"sina.cn",
		"sohu.com",
		"ifeng.com",
		"zhimg.com",
		"iqiyi.com",
		"youku.com",
		"mgtv.com",
		"pptv.com",
		"chinatelecom.com.cn",
		"10086.cn",
		"12306.cn",
		"gov.cn",
		"edu.cn",
		"org.cn",
		"com.cn",
		"net.cn",
		"unicom.com.cn",
		// 系统更新 / NTP 等
	}
}

func generateID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func uniqueName(name string, existing []Profile, selfID string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名节点"
	}
	used := map[string]bool{}
	for _, p := range existing {
		if p.ID != selfID {
			used[strings.ToLower(p.Name)] = true
		}
	}
	if !used[strings.ToLower(name)] {
		return name
	}
	for i := 2; ; i++ {
		candidate := name + "-" + itoa(i)
		if !used[strings.ToLower(candidate)] {
			return candidate
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// profileKey 用于订阅去重。
func profileKey(p Profile) string {
	switch p.Type {
	case "vless", "vmess":
		return p.Type + "|" + strings.ToLower(p.Server) + "|" + itoa(p.Port) + "|" + p.UUID + "|" + p.Network + "|" + p.Path + "|" + p.ServiceName
	case "trojan", "shadowsocks", "hysteria2", "tuic", "anytls":
		return p.Type + "|" + strings.ToLower(p.Server) + "|" + itoa(p.Port) + "|" + p.Password + "|" + p.UUID + "|" + p.Method
	}
	return p.Type + "|" + strings.ToLower(p.Server) + "|" + itoa(p.Port)
}

// ProfileKey 返回节点的去重键（类型 + 服务器 + 端口 + 凭证等）。
func ProfileKey(p Profile) string { return profileKey(p) }

// ImportDedup 把 list 中与 existing 或彼此重复的节点去掉（按 ProfileKey 判定），保持原顺序。
func ImportDedup(existing []Profile, list []Profile) []Profile {
	seen := make(map[string]bool, len(existing)+len(list))
	for _, p := range existing {
		seen[profileKey(p)] = true
	}
	out := make([]Profile, 0, len(list))
	for _, p := range list {
		k := profileKey(p)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}
