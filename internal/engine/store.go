package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// Profile 是一个代理节点配置。
type Profile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type"` // vless / vmess / trojan / shadowsocks / hysteria2 / tuic / anytls
	Server      string `json:"server"`
	Port        int    `json:"port"`
	UUID        string `json:"uuid,omitempty"`
	Password    string `json:"password,omitempty"`
	Method      string `json:"method,omitempty"`       // shadowsocks 加密方式
	Flow        string `json:"flow,omitempty"`         // vless flow
	AlterID     int    `json:"alter_id,omitempty"`     // vmess alterId
	Security    string `json:"security,omitempty"`     // vmess 加密，auto / aes-128-gcm 等
	TLS         bool   `json:"tls,omitempty"`          // vless / vmess 是否启用 TLS
	SNI         string `json:"sni,omitempty"`          // TLS server_name
	ALPN        string `json:"alpn,omitempty"`         // 逗号分隔，如 h2,http/1.1
	Insecure    bool   `json:"insecure,omitempty"`     // 跳过证书校验
	Fingerprint string `json:"fingerprint,omitempty"`  // uTLS 指纹
	PublicKey   string `json:"public_key,omitempty"`   // reality public_key
	ShortID     string `json:"short_id,omitempty"`     // reality short_id
	Network     string `json:"network,omitempty"`      // tcp / ws / grpc / h2
	Path        string `json:"path,omitempty"`         // ws / h2 路径
	Host        string `json:"host,omitempty"`         // ws / h2 Host
	ServiceName string `json:"service_name,omitempty"` // grpc service_name
	ObfsType    string `json:"obfs_type,omitempty"`    // hysteria2 obfs
	ObfsPass    string `json:"obfs_pass,omitempty"`
	Congestion  string `json:"congestion,omitempty"` // tuic 拥塞控制
	UDPRelay    string `json:"udp_relay,omitempty"`  // tuic udp_relay_mode
	Multiplex   bool   `json:"multiplex,omitempty"`
	Source      string `json:"source,omitempty"` // 来源：manual / 订阅前缀
}

// Settings 是应用设置。
type Settings struct {
	ListenAddr           string   `json:"listen_addr"`    // 混合代理监听地址（HTTP + SOCKS5）
	Mode                 string   `json:"mode"`           // rule / global
	Selected             string   `json:"selected"`       // 当前选中的节点 ID
	SystemProxy          bool     `json:"system_proxy"`   // 桌面端：启动时自动设置系统代理
	GitProxy             bool     `json:"git_proxy"`      // 启动时自动设置 Git 全局代理（git config --global http.proxy）
	ClashAPI             bool     `json:"clash_api"`      // 是否开启 Clash API
	ClashAPIAddr         string   `json:"clash_api_addr"` // Clash API 监听地址
	ClashAPISecret       string   `json:"clash_api_secret"`
	TestURL              string   `json:"test_url"`               // 延迟测试 URL
	SpeedTestURL         string   `json:"speed_test_url"`         // 下行测速 URL（为空用默认 Cloudflare 测速地址）
	DelayTestConcurrency int      `json:"delay_test_concurrency"` // 延迟测速并发数（<=0 用默认值）
	SpeedTestConcurrency int      `json:"speed_test_concurrency"` // 下行测速并发数（<=0 用默认值）
	AutoDelayInterval    int      `json:"auto_delay_interval"`    // 后台实时延迟测试间隔（秒），0 表示关闭
	LogLevel             string   `json:"log_level"`
	AutoStart            bool     `json:"auto_start"`
	AutoLaunch           bool     `json:"auto_launch"`          // 开机自启动（随系统启动）
	SilentStart          bool     `json:"silent_start"`         // 静默启动（启动时不显示主窗口）
	HideInvalid          bool     `json:"hide_invalid"`         // 隐藏测速失败的节点
	SortBy               string   `json:"sort_by"`              // 排序：default / delay / speed
	AutoSwitchBest       bool     `json:"auto_switch_best"`     // 定时测速并自动切换到最佳节点
	AutoSwitchInterval   int      `json:"auto_switch_interval"` // 自动切换巡检间隔（分钟）
	Theme                string   `json:"theme"`                // 界面主题：light / dark
	DirectDomains        []string `json:"direct_domains"`       // 直连域名后缀（内置 + 自定义）
	SmartRoute           bool     `json:"smart_route"`          // 智能分流：国内域名/IP 规则集直连、国外域名走代理
	AutoCheckUpdate      bool     `json:"auto_check_update"`    // 启动时自动检查更新
}

// DefaultSettings 返回默认设置。
func DefaultSettings() Settings {
	return Settings{
		ListenAddr:           "127.0.0.1:7890",
		Mode:                 "rule",
		SystemProxy:          true,
		ClashAPI:             true,
		ClashAPIAddr:         "127.0.0.1:9090",
		TestURL:              "https://www.gstatic.com/generate_204",
		SpeedTestURL:         DefaultSpeedTestURL,
		DelayTestConcurrency: DefaultDelayTestConcurrency,
		SpeedTestConcurrency: DefaultSpeedTestConcurrency,
		AutoDelayInterval:    DefaultAutoDelayInterval,
		LogLevel:             "info",
		SortBy:               "default",
		AutoSwitchInterval:   10,
		Theme:                "light",
		DirectDomains:        BuiltinDirectDomains(),
		SmartRoute:           true,
		AutoCheckUpdate:      true,
	}
}

// Store 是 JSON 文件持久化存储。
type Store struct {
	mu       sync.RWMutex
	dir      string
	profiles []Profile
	settings Settings
}

// NewStore 打开（或创建）数据目录下的配置。
func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, settings: DefaultSettings()}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir 返回数据目录。
func (s *Store) Dir() string { return s.dir }

func (s *Store) profilesPath() string { return filepath.Join(s.dir, "profiles.json") }
func (s *Store) settingsPath() string { return filepath.Join(s.dir, "settings.json") }

func (s *Store) load() error {
	if b, err := os.ReadFile(s.profilesPath()); err == nil {
		_ = json.Unmarshal(b, &s.profiles)
	} else if !os.IsNotExist(err) {
		return err
	}
	if b, err := os.ReadFile(s.settingsPath()); err == nil {
		_ = json.Unmarshal(b, &s.settings)
		// 旧版本设置文件里没有 auto_delay_interval 字段：视为未配置，启用默认间隔；
		// 显式写入的 0 表示用户关闭了后台实时延迟刷新。
		var raw map[string]json.RawMessage
		if json.Unmarshal(b, &raw) == nil {
			if _, ok := raw["auto_delay_interval"]; !ok {
				s.settings.AutoDelayInterval = DefaultAutoDelayInterval
			}
			// 旧版本默认不设置系统代理；新版本默认开启，让「启动/停止代理」成为一键总开关。
			if _, ok := raw["system_proxy"]; !ok {
				s.settings.SystemProxy = true
			}
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if s.settings.ListenAddr == "" {
		def := DefaultSettings()
		s.settings.ListenAddr = def.ListenAddr
	}
	if s.settings.ClashAPIAddr == "" {
		s.settings.ClashAPIAddr = "127.0.0.1:9090"
	}
	if s.settings.TestURL == "" {
		s.settings.TestURL = DefaultSettings().TestURL
	}
	if s.settings.SpeedTestURL == "" || s.settings.SpeedTestURL == legacySpeedTestURL {
		s.settings.SpeedTestURL = DefaultSpeedTestURL
	}
	if s.settings.DelayTestConcurrency <= 0 {
		s.settings.DelayTestConcurrency = DefaultDelayTestConcurrency
	}
	if s.settings.SpeedTestConcurrency <= 0 {
		s.settings.SpeedTestConcurrency = DefaultSpeedTestConcurrency
	}
	if s.settings.AutoDelayInterval < 0 {
		s.settings.AutoDelayInterval = DefaultAutoDelayInterval
	}
	if s.settings.LogLevel == "" {
		s.settings.LogLevel = "info"
	}
	if s.settings.Mode == "" {
		s.settings.Mode = "rule"
	}
	if s.settings.SortBy == "" {
		s.settings.SortBy = "default"
	}
	if s.settings.AutoSwitchInterval <= 0 {
		s.settings.AutoSwitchInterval = 10
	}
	if s.settings.Theme != "dark" {
		s.settings.Theme = "light"
	}
	return nil
}

func (s *Store) saveProfilesLocked() error {
	b, err := json.MarshalIndent(s.profiles, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.profilesPath(), b)
}

func (s *Store) saveSettingsLocked() error {
	b, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.settingsPath(), b)
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Profiles 返回所有节点副本。
func (s *Store) Profiles() []Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Profile, len(s.profiles))
	copy(out, s.profiles)
	return out
}

// AddProfile 添加节点，ID 为空时自动分配。名称重复时自动加后缀。
func (s *Store) AddProfile(p Profile) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID == "" {
		p.ID = generateID()
	}
	p.Name = uniqueName(p.Name, s.profiles, p.ID)
	s.profiles = append(s.profiles, p)
	if err := s.saveProfilesLocked(); err != nil {
		return p, err
	}
	return p, nil
}

// UpdateProfile 按 ID 更新节点。
func (s *Store) UpdateProfile(p Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.profiles {
		if s.profiles[i].ID == p.ID {
			s.profiles[i] = p
			return s.saveProfilesLocked()
		}
	}
	return os.ErrNotExist
}

// RemoveProfile 按 ID 删除节点；若删除的是当前选中节点则清空选中。
func (s *Store) RemoveProfile(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.profiles {
		if s.profiles[i].ID == id {
			s.profiles = append(s.profiles[:i], s.profiles[i+1:]...)
			if s.settings.Selected == id {
				s.settings.Selected = ""
				_ = s.saveSettingsLocked()
			}
			return s.saveProfilesLocked()
		}
	}
	return os.ErrNotExist
}

// RemoveProfilesBySource 删除某来源（订阅）的全部节点。
func (s *Store) RemoveProfilesBySource(source string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.profiles[:0]
	for _, p := range s.profiles {
		if p.Source == source {
			if s.settings.Selected == p.ID {
				s.settings.Selected = ""
				_ = s.saveSettingsLocked()
			}
			continue
		}
		kept = append(kept, p)
	}
	s.profiles = kept
	return s.saveProfilesLocked()
}

// RenameSourceProfiles 重命名某来源（订阅）的全部节点。
func (s *Store) RenameSourceProfiles(oldSource, newSource string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if oldSource == newSource {
		return nil
	}
	for _, p := range s.profiles {
		if p.Source == newSource {
			return errors.New("已存在同名订阅")
		}
	}
	changed := false
	for i := range s.profiles {
		if s.profiles[i].Source == oldSource {
			s.profiles[i].Source = newSource
			changed = true
		}
	}
	if !changed {
		return os.ErrNotExist
	}
	return s.saveProfilesLocked()
}

// GetProfile 按 ID 取节点。
func (s *Store) GetProfile(id string) (Profile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// ReplaceSourceProfiles 用新列表替换某来源的全部节点（订阅刷新）。
func (s *Store) ReplaceSourceProfiles(source string, list []Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]Profile, 0, len(s.profiles)+len(list))
	for _, p := range s.profiles {
		if p.Source == source {
			continue
		}
		kept = append(kept, p)
	}
	for i := range list {
		list[i].Source = source
		if list[i].ID == "" {
			list[i].ID = generateID()
		}
		list[i].Name = uniqueName(list[i].Name, kept, "")
		kept = append(kept, list[i])
	}
	s.profiles = kept
	if s.settings.Selected != "" {
		if _, ok := s.findLocked(s.settings.Selected); !ok {
			s.settings.Selected = ""
			_ = s.saveSettingsLocked()
		}
	}
	return s.saveProfilesLocked()
}

func (s *Store) findLocked(id string) (Profile, bool) {
	for _, p := range s.profiles {
		if p.ID == id {
			return p, true
		}
	}
	return Profile{}, false
}

// Sources 返回所有订阅来源（去重）。
func (s *Store) Sources() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := map[string]bool{}
	var out []string
	for _, p := range s.profiles {
		if p.Source != "" && p.Source != SourceManual && !seen[p.Source] {
			seen[p.Source] = true
			out = append(out, p.Source)
		}
	}
	return out
}

// Settings 返回设置副本。
func (s *Store) Settings() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings
}

// UpdateSettings 更新设置。
func (s *Store) UpdateSettings(fn func(*Settings)) Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.settings)
	_ = s.saveSettingsLocked()
	return s.settings
}

// AddSourceProfiles 追加某来源的节点，并去掉同一来源下的重复项（按 类型+服务器+端口+凭证）。
func (s *Store) AddSourceProfiles(source string, list []Profile) (added int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := map[string]bool{}
	for _, p := range s.profiles {
		if p.Source == source {
			existing[profileKey(p)] = true
		}
	}
	for i := range list {
		p := list[i]
		key := profileKey(p)
		if existing[key] {
			continue
		}
		existing[key] = true
		p.Source = source
		p.ID = generateID()
		p.Name = uniqueName(p.Name, s.profiles, "")
		s.profiles = append(s.profiles, p)
		added++
	}
	return added, s.saveProfilesLocked()
}

// Sorted 按名称排序返回副本（不修改内部顺序）。
func (s *Store) Sorted() []Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Profile, len(s.profiles))
	copy(out, s.profiles)
	// 稳定：按来源分组保持添加顺序，不排序，保持 list 中显示顺序即添加顺序
	return out
}

// LogPath 返回日志文件路径。
func (s *Store) LogPath() string { return filepath.Join(s.dir, "cuntrubo.log") }

// CachePath 返回 sing-box 缓存文件路径。
func (s *Store) CachePath() string { return filepath.Join(s.dir, "cache.db") }
