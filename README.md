# cuntrubo

基于 [sing-box](https://sing-box.sagernet.org/) 引擎的代理客户端，提供 Windows 桌面版（Wails）与 Linux 命令行版。

- **桌面版**：Wails v2 + Vue 3，支持 Windows（WebView2）；界面内管理节点、订阅、模式、系统代理、日志、流量
- **CLI 版**：单文件二进制，支持 Linux / Windows，前台或后台（daemon）运行，带控制端口实现热切换
- **协议**：VLESS（Reality / Vision / WS / gRPC / HTTP）、VMess、Trojan、Shadowsocks、Hysteria2、TUIC、AnyTLS
- **订阅**：base64 链接列表（v2rayN 风格）、Clash YAML 订阅、单条分享链接
- **分流**：规则模式（内置国内域名 / 国外域名 / 国内 IP 规则集智能分流：国内站点直连、国外站点走节点、私有地址直连，直连域名可自定义）/ 全局 / 直连
- **测速**：全部节点并发测延迟 + 下行速度（结果持久化到 `results.json`）；代理运行期间后台定时刷新延迟（只做延迟，不耗下行流量）
- **节点管理**：隐藏失效节点、按速度/延迟排序、自动切换最佳节点（定时巡检）
- **版本与更新**：语义化版本管理；桌面版启动自动检查更新 / 关于页手动检查，下载后 SHA-256 校验，一键替换重启（失败自动回滚）；CLI 支持 `cuntrubo-cli update`

## 下载

前往 [GitHub Releases](https://github.com/pengcunfu/cuntrubo/releases) 下载最新版本：

| 文件 | 平台 |
| --- | --- |
| `cuntrubo-<版本>-windows-x64.exe` | Windows 桌面版（单文件，内嵌前端与内核） |
| `cuntrubo-cli-<版本>-windows-x64.exe` | Windows CLI |
| `cuntrubo-cli-<版本>-linux-amd64` | Linux x86_64 CLI（静态链接） |
| `cuntrubo-cli-<版本>-linux-arm64` | Linux ARM64 CLI（静态链接） |

每个产物附带 `.sha256` 校验文件，`latest.json` 为应用内自动更新使用的更新清单。

## 目录结构

```
├── main.go / app.go            桌面端入口与暴露给前端的绑定
├── sysproxy_{windows,linux}.go 系统代理设置（注册表 / gsettings）
├── open_{windows,linux}.go     打开数据目录
├── internal/engine/            核心：配置生成、引擎生命周期、存储、解析、订阅
├── internal/gitproxy/          Git 全局代理设置（git config --global http.proxy / https.proxy）
├── cmd/cuntrubo-cli/           CLI 入口、daemon 与控制端口
├── frontend/                   Vue 3 界面
├── build/                      Wails 构建资源
├── packaging/                  Linux 打包辅助（systemd 服务）
└── bin/                        预编译产物（见下）
```

## 一、CLI 版（Linux / Windows）

### 预编译产物

| 文件 | 平台 |
| --- | --- |
| `bin/cuntrubo-cli-linux-amd64` | Linux x86_64（静态链接，无依赖） |
| `bin/cuntrubo-cli-linux-arm64` | Linux ARM64（静态链接） |
| `bin/cuntrubo-cli.exe` | Windows x64 |

### 快速开始

```bash
chmod +x cuntrubo-cli-linux-amd64

# 导入订阅（base64 链接 / Clash YAML）或单条链接
./cuntrubo-cli-linux-amd64 sub "https://example.com/subscribe?token=xxx"
./cuntrubo-cli-linux-amd64 add "vless://uuid@host:443?security=reality&sni=example.com&pbk=...&sid=...&type=tcp#节点名"

# 选节点（序号 / ID / 名称均可）
./cuntrubo-cli-linux-amd64 list
./cuntrubo-cli-linux-amd64 select 1

# 启动代理（默认 127.0.0.1:7890，HTTP + SOCKS5 混合端口）
./cuntrubo-cli-linux-amd64 run            # 前台
./cuntrubo-cli-linux-amd64 run -d         # 后台（日志在 数据目录/daemon.log）

./cuntrubo-cli-linux-amd64 status
./cuntrubo-cli-linux-amd64 delay          # 全部节点测速
./cuntrubo-cli-linux-amd64 stop

# 让终端走代理
export http_proxy=http://127.0.0.1:7890 https_proxy=http://127.0.0.1:7890
# 或测试
curl -x http://127.0.0.1:7890 -sI https://www.google.com | head -1

# 让 Git 走代理（写入 git config --global http.proxy / https.proxy）
./cuntrubo-cli-linux-amd64 gitproxy on
# 等价于手动执行：
# git config --global http.proxy http://127.0.0.1:7890
# git config --global https.proxy http://127.0.0.1:7890
```

### 常用命令

```
cuntrubo-cli [run]                     启动代理（前台，Ctrl+C 退出）
cuntrubo-cli run -d                    后台运行（daemon）
cuntrubo-cli stop                      停止后台代理
cuntrubo-cli status                    查看状态（流量 / 节点 / 模式）

cuntrubo-cli add <链接>                从分享链接添加节点（重复自动跳过）
cuntrubo-cli sub <订阅URL> [名称]      从订阅地址导入节点
cuntrubo-cli subfile <文件> [名称]     从本地文件导入订阅
cuntrubo-cli list [-a]                 列出节点（-a 显示 ID / SNI / 路径等）
cuntrubo-cli list --sort speed|delay   按速度/延迟排序
cuntrubo-cli list --hide-invalid       隐藏测速失效的节点
cuntrubo-cli select <序号|ID|名称>     选择节点（运行中热切换，不重启）
cuntrubo-cli remove <序号|ID|名称>     删除节点
cuntrubo-cli delay [序号|ID]           延迟测试（运行中走控制端口，未运行则临时起引擎）
cuntrubo-cli speedtest [序号|ID]       延迟 + 下行速度测速（输出按速度排行的列表）
cuntrubo-cli autoswitch [on|off] [分钟] 自动切换最佳节点（定时巡检）

cuntrubo-cli mode [rule|global|direct] 查看/切换路由模式（运行中会重启 daemon）
cuntrubo-cli listen [addr]             查看/设置混合代理监听地址（运行中重启）
cuntrubo-cli direct [add|remove|reset] 查看/维护规则模式的直连域名后缀
cuntrubo-cli smart [on|off]            查看/开关智能分流（国内域名/IP 规则集，默认开启）
cuntrubo-cli gitproxy [on|off]         查看/开关 Git 全局代理（git config --global http.proxy / https.proxy）
cuntrubo-cli config                    打印生成的 sing-box 配置（脱敏）
cuntrubo-cli test                      本地自测：监听地址 + 配置校验 + 运行状态
cuntrubo-cli version                   版本
cuntrubo-cli update [--check] [--force] 检查更新 / 自动更新 CLI（--check 仅检查，--force 强制重装）
```

全局选项：`-d, --data-dir <目录>`，默认 `~/.config/cuntrubo`（或环境变量 `CUNTRUBO_HOME`）。

### 作为 systemd 服务运行（Linux）

```bash
sudo install -m 755 cuntrubo-cli-linux-amd64 /usr/local/bin/cuntrubo-cli
sudo useradd -r -s /usr/sbin/nologin cuntrubo || true
sudo mkdir -p /etc/cuntrubo && sudo chown -R cuntrubo:cuntrubo /etc/cuntrubo
# 先以 root 导入一次订阅到 /etc/cuntrubo，便于生成配置
sudo -u cuntrubo /usr/local/bin/cuntrubo-cli -d /etc/cuntrubo sub "https://…"
sudo cp packaging/cuntrubo.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now cuntrubo
sudo journalctl -u cuntrubo -f
```

`packaging/cuntrubo.service` 已按 `CUNTRUBO_HOME=/etc/cuntrubo`、`Type=simple`（前台 `run`）写好；如需带控制端口热切换，用 `run` 即可（后台 `run -d` 与 systemd 二选一）。

### 环境变量

| 变量 | 说明 |
| --- | --- |
| `CUNTRUBO_HOME` | 数据目录（`profiles.json`、`settings.json`、`cache.db`、`daemon.log`、`control.addr`） |
| `http_proxy` / `https_proxy` | 设为 `http://127.0.0.1:7890` 让终端程序走代理 |

## 二、Windows 桌面版

### 预编译产物

`build/bin/cuntrubo.exe`（Windows x64，内嵌前端与 sing-box 引擎，约 40 MB）。

### 功能

- **节点页右侧栏**：运行状态、实时上/下行速率、连接数、启动/停止代理
- **节点页**：节点列表（类型标签、TLS/Reality/传输层标记、订阅来源、延迟与速度）、点击选中即热切换、单节点/全部测速、编辑/删除、手动添加节点（各协议完整表单）、模式下拉（规则/全局/直连）
  - **排序**：默认顺序 / 按速度（快→慢）/ 按延迟（低→高）
  - **隐藏失效节点**：隐藏测速失败的节点（可一键显示全部）
  - **自动切换最佳节点**：开启后采用两级策略：① 每 15 秒轻量探活当前节点，连续失败 2 次立即故障切换到可用候选；② 每 10 分钟（间隔可配）巡检一次，复用 60 秒内的延迟结果，仅对缺失/过期的节点补测延迟，再顺序测速当前节点、延迟最优候选与历史最快候选（速度 30 分钟内有效，顺序测速避免互相抢带宽），按「速度^0.7 / 延迟^0.3」综合评分择优切换；延迟与速度均做指数平滑，切换需综合评分提升 ≥15%（或延迟显著改善且速度不明显下降），并带 5 分钟最小驻留时间，避免频繁抖动
  - **后台实时延迟刷新**：代理运行期间按间隔（默认 30 秒，可在设置页调整，0 关闭）在后台刷新全部节点的延迟；只做延迟测试，几乎不耗流量；正在全部测速时跳过。
  - **全部测速**：延迟与下行测速流水线重叠执行（延迟通过的节点立即进入下行测速队列），带进度条，结果显示在节点行内；下行测速采用自适应提前结束（跳过握手与短暂预热后，吞吐连续 3 个采样窗口稳定即停止，常见节点约 0.5~0.8 秒完成，最长 2 秒）；并发数可在设置页调整（延迟默认 64、下行默认 16）
- **订阅 / 导入页**：订阅 URL 导入（自动以域名为来源名）、已导入订阅列表与移除、多条分享链接粘贴导入
- **规则页**：智能分流开关（默认开启，内置 geosite-cn / geosite-geolocation-!cn / geoip-cn 规则集：国内域名直连、国外域名走代理、其余域名按解析出的国内 IP 兜底直连，规则集随程序内置并每 7 天经代理自动更新）、直连域名后缀列表（在智能分流基础上追加直连域名）
- **设置页**：监听地址、日志级别、延迟/测速 URL、延迟/下行测速并发数、后台实时延迟刷新间隔、自动切换巡检间隔、界面主题（浅色/深色，即时生效）、启动代理时自动设置系统代理（默认开启，作为「启动/停止代理」的一键总开关）、Git 代理开关（即时写入/清除 `git config --global http.proxy / https.proxy`，启动代理时自动应用）、启动时自动运行、开机自启动、静默启动、隐藏失效节点、自动切换最佳节点、启动时自动检查更新、Clash API 开关与地址/密钥
- **关于页**：应用版本、sing-box 内核版本、数据目录、**检查更新**（发现新版本后显示更新说明，一键下载并校验 SHA-256，然后「重启并安装」）；状态栏版本号旁有蓝点提示可用更新
- **配置页**：查看当前生效的 sing-box 配置（已脱敏），支持刷新与复制
- **日志页**：实时日志（按级别/关键字过滤、清空）
- **侧栏**：导航与启动/停止代理
- **系统托盘**：托盘图标随代理状态切换（蓝色 = 运行中，灰色 = 已停止）；左键单击显示主窗口，右键菜单含状态/速率、当前节点、启动/停止代理、Git 代理开关、显示主窗口、退出；关闭窗口默认隐藏到托盘继续运行，仅托盘「退出」会真正停止代理并清理系统代理 / Git 代理

系统代理：默认随「启动代理」自动开启，写入 `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`（`ProxyEnable=1`、`ProxyServer`、`ProxyOverride` 绕过本地地址）并广播刷新；停止代理 / 托盘「退出」时自动清除，避免残留。若不需要修改系统代理（例如只用 Git 代理或手动配置），可在设置页关闭「启动代理时自动设置系统代理」。

Git 代理：开启后写入用户级 Git 配置 `git config --global http.proxy / https.proxy`（值为当前混合代理地址，如 `http://127.0.0.1:7890`），对 `git clone/fetch/push` 等 HTTPS 远端生效；关闭代理 / 托盘「退出」时自动清除。命令行同样可用 `cuntrubo-cli gitproxy on|off`。

开机自启动：设置页开启后写入当前用户注册表 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`（值名 `cuntrubo`，指向当前 exe；Linux 写 `~/.config/autostart/cuntrubo.desktop`），关闭时删除；若同时开启「静默启动」，自启动命令行会附加 `--silent`。

静默启动：开启后启动程序不显示主窗口，仅在系统托盘运行（等价于携带 `--silent` 参数启动）；点击托盘图标 / 托盘菜单「显示主窗口」可唤起窗口。已运行时再次启动会唤起已有实例的主窗口（单实例锁），不会出现多个托盘图标。

### 本地构建

需要 Go 1.26+、Node 20+、Wails CLI v2.15、GCC（MinGW，部分 sing-box 依赖需要 cgo）。

```powershell
# 安装 Wails CLI（一次）
go install github.com/wailsapp/wails/v2/cmd/wails@v2.15.0

# 构建桌面端（自动编译前端 + Go）
wails build -tags "with_quic,with_utls,with_clash_api"
# 产物: build/bin/cuntrubo.exe
```

开发调试：`wails dev -tags "with_quic,with_utls,with_clash_api"`。

### 本机升级（make upgrade）

```powershell
make upgrade                       # 递增 patch 版本 -> 构建 -> 替换本机生产版并重启
make upgrade UPGRADE_ARGS=-DryRun  # 只预览，不递增版本、不构建
make upgrade BUMP_ARGS="-Part minor"
make upgrade INSTALL_DIR=D:/App/Tools/cuntrubo
```

- 版本号以根目录 `VERSION` 为准，`scripts/bump-version.ps1` 会同步写入 `internal/engine/engine.go` 与 `wails.json`，`make verify` 校验三处一致。
- 指定精确版本：`make bump-version BUMP_ARGS="-Set 0.1.0"`；递增补丁/次版本/主版本：`BUMP_ARGS="-Part patch|minor|major"`。
- 生产安装目录解析顺序：`INSTALL_DIR`（可写入被 gitignore 的 `local.mk`，如 `INSTALL_DIR := D:/App/Tools/cuntrubo`）、环境变量 `CUNTRUBO_INSTALL_DIR`、运行中的 `cuntrubo.exe` 所在目录、卸载注册表项。
- 升级流程：请求运行中的实例优雅退出（`--quit`，旧版本不支持时强制结束并清理残留的系统代理 / Git 代理）→ 备份为 `cuntrubo.exe.bak` → 替换并校验 SHA-256 → 启动新版本。若升级前代理处于运行状态，新版本以 `--start-proxy` 启动以恢复代理、系统代理与 Git 代理；新版本启动失败会自动回滚到备份。

### 检查更新与自动更新

- **更新源**：更新清单 `latest.json` 走 GitHub Releases 静态地址 `https://github.com/pengcunfu/cuntrubo/releases/latest/download/latest.json`（不调用 GitHub API，避免匿名限流）。可用环境变量 `CUNTRUBO_UPDATE_MANIFEST` 覆盖清单地址，便于本地联调。
- **检查更新**：桌面版启动后延迟 5 秒自动检查（可在设置页关闭「启动时自动检查更新」），也可在「关于」页点击「检查更新」。有新版本时状态栏版本号旁出现蓝点并弹出提示。
- **下载与安装**：在「关于」页点击「下载更新」，下载完成后按 `latest.json` 中的 SHA-256 校验，再点击「重启并安装」：
  1. 主程序停止代理并清理系统代理 / Git 代理，记录升级前代理状态；
  2. 以 `--apply-update` 启动内嵌更新助手（当前 exe 自身，不抢单实例锁、不建窗口），主程序随后退出；
  3. 助手等待旧进程退出 → 旧 exe 改名为 `cuntrubo.exe.bak` → 放入新 exe 并再次校验 SHA-256 → 启动新版本（代理原先在运行则带 `--start-proxy` 恢复）；
  4. **看门狗**：新版本启动后写入数据目录 `update_ready` 就绪标记；助手 30 秒内未检测到新版本就绪（或新进程提前退出）则终止新进程、恢复 `.bak` 并重启旧版本，不会留下无法启动的状态。
- 更新日志写入数据目录 `update.log`，便于排查。
- **CLI 更新**：`cuntrubo-cli update --check` 仅检查；`cuntrubo-cli update` 下载并校验后替换自身（Linux 直接就地替换，Windows 通过内嵌助手在进程退出后替换）。若 daemon 正在运行，更新后请 `stop` 再重新 `run`。

### 开源发布（GitHub Actions）

发布由 tag 驱动，推送到 `v*` tag 即自动构建并发布 GitHub Release：

```powershell
make verify                       # 确认 VERSION / engine.go / wails.json 一致
make bump-version BUMP_ARGS="-Part patch"   # 或 -Set 0.1.0
git add -A; git commit -m "杂项: 版本号升至 0.1.1"
make release                      # 打 tag v0.1.1 并 push，触发 CI 发布
make release RELEASE_ARGS=-DryRun # 只预览，不打 tag、不 push
```

流水线（`.github/workflows/release.yml`）：

- `test`：校验版本文件与 tag 一致，运行 `go test` / `go vet`
- `build-windows`：构建前端 + Wails 桌面版 + Windows CLI
- `build-linux`：静态构建 Linux CLI（amd64 / arm64）
- `release`：汇总产物、计算 SHA-256、生成 `latest.json` 与发布说明，用 `gh release create` 发布（仅 tag 触发；`workflow_dispatch` 只构建并上传 artifact）

### 构建标签说明

| 标签 | 作用 |
| --- | --- |
| `with_quic` | Hysteria2 / TUIC / QUIC 传输 |
| `with_utls` | uTLS 指纹与 VLESS Reality（必需） |
| `with_clash_api` | Clash API（默认开启，供第三方面板或调试） |

若只需最小体积可去掉 `with_quic`（此时 Hysteria2/TUIC 不可用）。

## 三、从源码构建 CLI

```bash
# Windows
go build -tags "with_quic,with_utls,with_clash_api" -o bin/cuntrubo-cli.exe ./cmd/cuntrubo-cli/

# Linux（静态，无需 cgo）
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags "with_quic,with_utls,with_clash_api" -o bin/cuntrubo-cli-linux-amd64 ./cmd/cuntrubo-cli/
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -tags "with_quic,with_utls,with_clash_api" -o bin/cuntrubo-cli-linux-arm64 ./cmd/cuntrubo-cli/

# 测试
go test -tags "with_quic,with_utls,with_clash_api" ./internal/engine/
```

## 四、工作原理

```
应用 / 系统 ──HTTP/SOCKS5──▶ 127.0.0.1:7890 (mixed-in)
                                   │
                          sing-box 路由（规则/全局/直连）
                                   │
                   selector(proxy) ──▶ node-<id>（VLESS/VMess/…）──▶ 上游服务器
                                   └─▶ direct（直连）
DNS: 国内域名走 local，其余 DoH(1.1.1.1, 经代理)
分流（规则模式，智能分流开启时）:
  1. 私有地址 → direct
  2. geosite-cn（国内域名）→ direct
  3. 直连域名后缀（内置 + 自定义）→ direct
  4. geosite-geolocation-!cn（国外域名）→ proxy
  5. 其余域名用本地 DNS 解析出 IP
  6. geoip-cn（国内 IP）→ direct
  7. 其余 → proxy
```

- **规则集**：`geosite-cn`、`geosite-geolocation-!cn`、`geoip-cn` 三份 `.srs` 规则集内嵌在程序中（`internal/engine/assets/rulesets/`），首次启动写入数据目录 `rulesets/` 作为离线初始副本；运行中经代理节点按 7 天间隔自动更新并缓存到 `cache.db`。规则集文件不可用时自动回退为仅按直连域名后缀分流。

- 每次启动/重载都按 `profiles.json + settings.json` 重新生成完整的 sing-box JSON 配置，再由 sing-box 官方扩展 JSON 解码器解析（校验完整）。
- **节点热切换**不重建引擎：直接对运行中的 selector 出站调用 `SelectOutbound`，并写入 `cache.db` 持久化。
- **模式切换**、**监听地址变更**、**节点增删**才重启引擎（`Reload`）。
- 数据目录默认 `<文档目录>/FNSoftware/CunTrubo`（Windows 为「文档」文件夹，如 `D:\Data\Documents\FNSoftware\CunTrubo`；Linux 为 `~/Documents/FNSoftware/CunTrubo`）。旧版本位于用户配置目录（`%AppData%\cuntrubo` / `~/.config/cuntrubo`）的数据会在首次启动时自动迁移。

## 五、常见问题

- **启动报端口占用**：`listen_addr` 默认 7890、Clash API 默认 9090，被占用时在设置页/`listen` 命令里换端口。
- **节点连不上**：先用 `delay` 测速；Reality 节点需保证 `public_key`/`short_id`/`sni` 完整；自签证书勾选「跳过证书校验」或填正确 SNI。
- **规则模式访问国内慢 / 国外站点被直连**：确认规则页的智能分流已开启（默认开启，`smart on`）；仍有个别站点误判时，可在规则页/`direct add` 追加直连域名后缀，或临时关闭智能分流仅用自定义后缀列表。规则集文件位于数据目录 `rulesets/`，损坏或想强制更新时可删除 `cache.db` 后重启。
- **Linux 无桌面环境**：`setSystemProxy` 依赖 `gsettings`；纯服务器环境请直接设 `http_proxy`/`https_proxy` 或用 `redir`/`tun` 方案。
- **Windows 杀毒误报**：自编译产物未签名，属正常现象；可自行从源码构建。
