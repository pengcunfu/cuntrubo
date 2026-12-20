package engine

import (
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	C "github.com/sagernet/sing-box/constant"
)

// ConnectionInfo 是一条代理连接的详细数据快照。
type ConnectionInfo struct {
	ID            string   `json:"id"`
	State         string   `json:"state"` // active / closed
	Network       string   `json:"network"`
	Inbound       string   `json:"inbound"`
	InboundType   string   `json:"inbound_type"`
	Source        string   `json:"source"`
	SourceIP      string   `json:"source_ip"`
	SourcePort    int      `json:"source_port"`
	Destination   string   `json:"destination"` // 域名优先的 host:port
	DestinationIP string   `json:"destination_ip"`
	Domain        string   `json:"domain"`
	Port          int      `json:"port"`
	Protocol      string   `json:"protocol"` // 嗅探出的协议
	Rule          string   `json:"rule"`     // 匹配的规则条件
	Action        string   `json:"action"`   // 规则动作，如 route(proxy)
	Outbound      string   `json:"outbound"`
	OutboundName  string   `json:"outbound_name"`
	OutboundType  string   `json:"outbound_type"`
	Chain         []string `json:"chain"`
	ChainNames    []string `json:"chain_names"`
	Upload        int64    `json:"upload"`
	Download      int64    `json:"download"`
	CreatedAt     int64    `json:"created_at"` // unix 毫秒
	ClosedAt      int64    `json:"closed_at,omitempty"`
	DurationMs    int64    `json:"duration_ms"`
	Process       string   `json:"process,omitempty"`
}

// ConnectionSnapshot 是连接快照：当前活动连接 + 最近关闭的连接。
type ConnectionSnapshot struct {
	Active []ConnectionInfo `json:"active"`
	Closed []ConnectionInfo `json:"closed"`
}

// Connections 返回当前活动连接与最近关闭的连接（均按时间倒序）。
func (e *Engine) Connections() ConnectionSnapshot {
	snap := ConnectionSnapshot{Active: []ConnectionInfo{}, Closed: []ConnectionInfo{}}
	e.mu.Lock()
	mgr := e.trafficMgr
	e.mu.Unlock()
	if mgr == nil {
		return snap
	}
	now := time.Now()
	for _, m := range mgr.Connections() {
		if m.OutboundType == C.TypeDNS {
			continue
		}
		snap.Active = append(snap.Active, e.connInfo(m, "active", now))
	}
	for _, m := range mgr.ClosedConnections() {
		if m.OutboundType == C.TypeDNS {
			continue
		}
		snap.Closed = append(snap.Closed, e.connInfo(m, "closed", now))
	}
	sort.SliceStable(snap.Active, func(i, j int) bool {
		return snap.Active[i].CreatedAt > snap.Active[j].CreatedAt
	})
	sort.SliceStable(snap.Closed, func(i, j int) bool {
		return snap.Closed[i].ClosedAt > snap.Closed[j].ClosedAt
	})
	return snap
}

func (e *Engine) connInfo(m *trafficcontrol.TrackerMetadata, state string, now time.Time) ConnectionInfo {
	md := &m.Metadata
	info := ConnectionInfo{
		ID:           m.ID.String(),
		State:        state,
		Network:      md.Network,
		Inbound:      md.Inbound,
		InboundType:  md.InboundType,
		Protocol:     md.Protocol,
		Port:         int(md.Destination.Port),
		Outbound:     m.Outbound,
		OutboundName: e.outboundName(m.Outbound),
		OutboundType: m.OutboundType,
		Upload:       m.Upload.Load(),
		Download:     m.Download.Load(),
		Chain:        append([]string{}, m.Chain...),
	}
	if md.Source.IsValid() {
		info.Source = md.Source.String()
		info.SourceIP = md.Source.AddrString()
		info.SourcePort = int(md.Source.Port)
	}
	if md.Destination.Addr.IsValid() {
		info.DestinationIP = md.Destination.Addr.Unmap().String()
	}
	info.Domain = md.Domain
	if info.Domain == "" {
		info.Domain = md.Destination.Fqdn
	}
	host := info.Domain
	if host == "" {
		host = info.DestinationIP
	}
	if host != "" {
		info.Destination = net.JoinHostPort(host, strconv.Itoa(info.Port))
	}
	for _, tag := range info.Chain {
		info.ChainNames = append(info.ChainNames, e.outboundName(tag))
	}
	if m.Rule != nil {
		info.Rule = m.Rule.String()
		if act := m.Rule.Action(); act != nil {
			info.Action = act.String()
		}
	} else if md.RouteRule != "" {
		info.Rule = md.RouteRule
	} else {
		info.Rule = "final"
	}
	if md.ProcessInfo != nil {
		if md.ProcessInfo.ProcessPath != "" {
			info.Process = md.ProcessInfo.ProcessPath
		}
	}
	if !m.CreatedAt.IsZero() {
		info.CreatedAt = m.CreatedAt.UnixMilli()
	}
	if state == "closed" {
		if !m.ClosedAt.IsZero() {
			info.ClosedAt = m.ClosedAt.UnixMilli()
			info.DurationMs = m.ClosedAt.Sub(m.CreatedAt).Milliseconds()
		}
	} else {
		info.DurationMs = now.Sub(m.CreatedAt).Milliseconds()
	}
	return info
}

// outboundName 把出站 tag 解析为可展示的名称（节点 tag 还原为节点名）。
func (e *Engine) outboundName(tag string) string {
	if strings.HasPrefix(tag, outTagPrefix) {
		if p, ok := e.Store.GetProfile(strings.TrimPrefix(tag, outTagPrefix)); ok && p.Name != "" {
			return p.Name
		}
	}
	return tag
}

// CloseConnection 断开指定的一条活动连接。
func (e *Engine) CloseConnection(id string) error {
	e.mu.Lock()
	mgr := e.trafficMgr
	e.mu.Unlock()
	if mgr == nil {
		return errors.New("代理未运行")
	}
	uid, err := uuid.FromString(id)
	if err != nil {
		return errors.New("连接 ID 无效")
	}
	tracker := mgr.Connection(uid)
	if tracker == nil {
		return errors.New("连接不存在或已断开")
	}
	return tracker.Close()
}

// CloseAllConnections 断开全部活动连接，返回断开数量。
func (e *Engine) CloseAllConnections() int {
	e.mu.Lock()
	mgr := e.trafficMgr
	e.mu.Unlock()
	if mgr == nil {
		return 0
	}
	n := mgr.ConnectionsLen()
	mgr.CloseAllConnections()
	return n
}
