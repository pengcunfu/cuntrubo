# 内置规则集

本目录是随程序内嵌的 sing-box 规则集初始副本（`.srs` 二进制格式），
首次启动时会写入数据目录的 `rulesets/`，之后由 sing-box 按配置的
`update_interval` 经代理节点自动更新并缓存到 `cache.db`。

| 文件 | 来源 | 用途 |
| --- | --- | --- |
| `geosite-cn.srs` | [SagerNet/sing-geosite](https://github.com/SagerNet/sing-geosite) `geosite-cn` | 国内域名直连 |
| `geosite-geolocation-not-cn.srs` | [SagerNet/sing-geosite](https://github.com/SagerNet/sing-geosite) `geosite-geolocation-!cn` | 国外域名走代理 |
| `geoip-cn.srs` | [SagerNet/sing-geoip](https://github.com/SagerNet/sing-geoip) `geoip-cn` | 国内 IP 兜底直连 |

更新方式：从对应仓库的 `rule-set` 分支下载同名 `.srs` 文件覆盖本目录文件后重新构建。
