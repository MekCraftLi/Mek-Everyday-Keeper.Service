package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const defaultTailscaledSock = "/run/tailscale/tailscaled.sock"

// TailscalePeerInfo describes whether the requesting client reaches this server directly or via DERP relay.
type TailscalePeerInfo struct {
	Detected bool   `json:"detected"`
	Mode     string `json:"mode"` // "direct", "relay", "local", or "unknown"
	PeerName string `json:"peer_name,omitempty"`
	OS       string `json:"os,omitempty"`
	CurAddr  string `json:"cur_addr,omitempty"`
	Relay    string `json:"relay,omitempty"`
	Online   bool   `json:"online,omitempty"`
	RxBytes  int64  `json:"rx_bytes,omitempty"`
	TxBytes  int64  `json:"tx_bytes,omitempty"`
	ClientIP string `json:"client_ip,omitempty"`
	Error    string `json:"error,omitempty"`
}

type tailscalePeerNode struct {
	HostName     string   `json:"HostName"`
	DNSName      string   `json:"DNSName"`
	OS           string   `json:"OS"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	CurAddr      string   `json:"CurAddr"`
	Relay        string   `json:"Relay"`
	Online       bool     `json:"Online"`
	RxBytes      int64    `json:"RxBytes"`
	TxBytes      int64    `json:"TxBytes"`
}

type tailscaleStatusDoc struct {
	TailscaleIPs []string                      `json:"TailscaleIPs"`
	Self         *tailscalePeerNode            `json:"Self"`
	Peer         map[string]*tailscalePeerNode `json:"Peer"`
}

func extractClientIP(r *http.Request) string {
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

func ipInList(ipStr string, list []string) bool {
	target := net.ParseIP(strings.TrimSpace(ipStr))
	for _, item := range list {
		if cand := net.ParseIP(strings.TrimSpace(item)); cand != nil && target != nil {
			if cand.Equal(target) {
				return true
			}
		} else if strings.EqualFold(strings.TrimSpace(item), strings.TrimSpace(ipStr)) {
			return true
		}
	}
	return false
}

func classifyTailscalePeer(doc *tailscaleStatusDoc, clientIP string) TailscalePeerInfo {
	info := TailscalePeerInfo{
		Mode:     "unknown",
		ClientIP: clientIP,
	}
	if doc == nil {
		return info
	}

	if ip := net.ParseIP(clientIP); (ip != nil && ip.IsLoopback()) ||
		(doc.Self != nil && (ipInList(clientIP, doc.Self.TailscaleIPs) || ipInList(clientIP, doc.TailscaleIPs))) {
		info.Detected = true
		info.Mode = "local"
		if doc.Self != nil {
			info.PeerName = doc.Self.HostName
			info.OS = doc.Self.OS
			info.Online = true
		}
		return info
	}

	for _, peer := range doc.Peer {
		if peer == nil || !ipInList(clientIP, peer.TailscaleIPs) {
			continue
		}
		info.Detected = true
		info.PeerName = peer.HostName
		info.OS = peer.OS
		info.CurAddr = strings.TrimSpace(peer.CurAddr)
		info.Relay = strings.TrimSpace(peer.Relay)
		info.Online = peer.Online
		info.RxBytes = peer.RxBytes
		info.TxBytes = peer.TxBytes
		if info.CurAddr != "" {
			info.Mode = "direct"
		} else if info.Relay != "" {
			info.Mode = "relay"
		}
		return info
	}
	return info
}

func queryTailscaleStatus(ctx context.Context, sockPath string) (*tailscaleStatusDoc, error) {
	if sockPath == "" {
		sockPath = defaultTailscaledSock
	}
	client := &http.Client{
		Timeout: 800 * time.Millisecond,
		Transport: &http.Transport{
			DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(dialCtx, "unix", sockPath)
			},
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/status", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, io.ErrUnexpectedEOF
	}
	var doc tailscaleStatusDoc
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4*1024*1024)).Decode(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func (s *Server) inspectTailscalePeer(ctx context.Context, clientIP string) TailscalePeerInfo {
	sock := s.tailscaledSock
	if sock == "" {
		sock = defaultTailscaledSock
	}
	doc, err := queryTailscaleStatus(ctx, sock)
	if err != nil {
		return TailscalePeerInfo{
			Mode:     "unknown",
			ClientIP: clientIP,
			Error:    err.Error(),
		}
	}
	return classifyTailscalePeer(doc, clientIP)
}

type EnrichedDevice struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	OS              string   `json:"os"`
	LastSeenAt      int64    `json:"last_seen_at"`
	Status          string   `json:"status"`         // "collecting", "online", "offline"
	PowerState      string   `json:"power_state"`    // powered_on, powered_on_agent_stopped, off_or_sleep, screen_on, standby, offline
	ActivityState   string   `json:"activity_state"` // active, meeting, idle, standby, offline
	ActivitySummary string   `json:"activity_summary"`
	Collecting      bool     `json:"collecting"`
	TailscaleOnline bool     `json:"tailscale_online"`
	TailscaleMode   string   `json:"tailscale_mode,omitempty"` // "direct", "relay", "offline", "unknown"
	TailscaleRelay  string   `json:"tailscale_relay,omitempty"`
	TailscaleIP     string   `json:"tailscale_ip,omitempty"`
	CurAddr         string   `json:"cur_addr,omitempty"`
	LastEventAt     int64    `json:"last_event_at,omitempty"`
	LastMetricAt    int64    `json:"last_metric_at,omitempty"`
	LastProcess     string   `json:"last_process,omitempty"`
	LastTitle       string   `json:"last_title,omitempty"`
	LastDocument    string   `json:"last_document,omitempty"`
	LastDomain      string   `json:"last_domain,omitempty"`
	LastActivityPct int      `json:"last_activity_pct,omitempty"`
	CpuPct          *float64 `json:"cpu_pct,omitempty"`
	MemPct          *float64 `json:"mem_pct,omitempty"`
	TempC           *float64 `json:"temp_c,omitempty"`
	Load1           *float64 `json:"load1,omitempty"`
	DiskPct         *float64 `json:"disk_pct,omitempty"`
	BatteryPct      *float64 `json:"battery_pct,omitempty"`
	BatteryCharging *float64 `json:"battery_charging,omitempty"`
	BatteryTempC    *float64 `json:"battery_temp_c,omitempty"`
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func shortCtx(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func matchTailscalePeerForDevice(doc *tailscaleStatusDoc, devName, devID, devOS string) *tailscalePeerNode {
	if doc == nil {
		return nil
	}
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	nName, nID, nOS := norm(devName), norm(devID), norm(devOS)

	for _, p := range doc.Peer {
		if p == nil {
			continue
		}
		ph := norm(p.HostName)
		pd := norm(strings.Split(p.DNSName, ".")[0])
		if (nName != "" && (ph == nName || pd == nName)) || (nID != "" && (ph == nID || pd == nID)) {
			return p
		}
	}
	// Fallback: unique peer matching device OS (e.g. phone host name differs from Build.MODEL)
	var osMatches []*tailscalePeerNode
	for _, p := range doc.Peer {
		if p != nil && nOS != "" && norm(p.OS) == nOS {
			osMatches = append(osMatches, p)
		}
	}
	if len(osMatches) == 1 {
		return osMatches[0]
	}
	for _, p := range osMatches {
		if p.Online {
			return p
		}
	}
	return nil
}

func (s *Server) enrichDevicesStatus(ctx context.Context, devices []EnrichedDevice, nowMs int64) []EnrichedDevice {
	sock := s.tailscaledSock
	if sock == "" {
		sock = defaultTailscaledSock
	}
	doc, _ := queryTailscaleStatus(ctx, sock)

	var signals map[string]sqlite.DeviceLiveSignal
	if s.db != nil && len(devices) > 0 {
		ids := make([]string, len(devices))
		for i, d := range devices {
			ids[i] = d.ID
		}
		signals, _ = s.db.QueryDeviceLiveSignals(ctx, ids)
	}

	const activeEventWindowMs = 3 * 60 * 1000
	const collectingWindowMs = 5 * 60 * 1000
	const mobileStandbyWindowMs = 25 * 60 * 1000

	for i := range devices {
		d := &devices[i]
		sig := signals[d.ID]
		d.LastEventAt = sig.LastEventAt
		d.LastMetricAt = sig.LastMetricAt
		d.LastProcess = sig.LastProcess
		d.LastTitle = sig.LastTitle
		d.LastDocument = sig.LastDocument
		d.LastDomain = sig.LastDomain
		d.LastActivityPct = sig.LastActivityPct
		d.CpuPct = sig.CpuPct
		d.MemPct = sig.MemPct
		d.TempC = sig.TempC
		d.Load1 = sig.Load1
		d.DiskPct = sig.DiskPct
		d.BatteryPct = sig.BatteryPct
		d.BatteryCharging = sig.BatteryCharging
		d.BatteryTempC = sig.BatteryTempC

		lastTelemetryAt := d.LastSeenAt
		if sig.LastEventAt > lastTelemetryAt {
			lastTelemetryAt = sig.LastEventAt
		}
		if sig.LastMetricAt > lastTelemetryAt {
			lastTelemetryAt = sig.LastMetricAt
		}
		d.Collecting = lastTelemetryAt > 0 && (nowMs-lastTelemetryAt) <= collectingWindowMs

		peer := matchTailscalePeerForDevice(doc, d.Name, d.ID, d.OS)
		if peer != nil {
			d.TailscaleOnline = peer.Online
			if len(peer.TailscaleIPs) > 0 {
				d.TailscaleIP = peer.TailscaleIPs[0]
			}
			d.CurAddr = strings.TrimSpace(peer.CurAddr)
			d.TailscaleRelay = strings.TrimSpace(peer.Relay)
			switch {
			case !peer.Online:
				d.TailscaleMode = "offline"
			case d.CurAddr != "":
				d.TailscaleMode = "direct"
			case d.TailscaleRelay != "":
				d.TailscaleMode = "relay"
			default:
				d.TailscaleMode = "unknown"
			}
		} else {
			d.TailscaleMode = "unknown"
		}

		isRouter := strings.EqualFold(d.OS, "openwrt")
		if isRouter {
			var parts []string
			if sig.Load1 != nil {
				parts = append(parts, fmt.Sprintf("负载 %.2f", *sig.Load1))
			}
			if sig.MemPct != nil {
				parts = append(parts, fmt.Sprintf("内存 %.0f%%", *sig.MemPct))
			}
			if sig.TempC != nil {
				parts = append(parts, fmt.Sprintf("%.1f°C", *sig.TempC))
			}
			summary := strings.Join(parts, " · ")
			if summary == "" {
				summary = "等待首次遥测采集"
			}
			if d.Collecting {
				d.PowerState = "powered_on"
				d.ActivityState = "active"
				d.Status = "collecting"
				if d.LastProcess == "" {
					d.LastProcess = "OpenWrt · IPIP 网关"
				}
				d.ActivitySummary = summary
			} else {
				d.PowerState = "offline"
				d.ActivityState = "offline"
				d.Status = "offline"
				d.ActivitySummary = fmt.Sprintf("路由器离线（%s）", summary)
			}
			continue
		}

		isAndroid := strings.EqualFold(d.OS, "android")
		eventRecent := sig.LastEventAt > 0 && (nowMs-sig.LastEventAt) <= activeEventWindowMs

		if isAndroid {
			appName := firstNonEmpty(sig.LastTitle, sig.LastProcess, "未知应用")
			batSuffix := ""
			if sig.BatteryPct != nil {
				chgTxt := ""
				if sig.BatteryCharging != nil && *sig.BatteryCharging >= 0.5 {
					chgTxt = " ⚡充电"
				}
				batSuffix = fmt.Sprintf(" · 电量 %.0f%%%s", *sig.BatteryPct, chgTxt)
			}

			switch {
			case eventRecent && !sig.LastIsIdle:
				d.PowerState = "screen_on"
				d.ActivityState = "active"
				d.Status = "collecting"
				d.ActivitySummary = fmt.Sprintf("开机·亮屏使用 %s%s", shortCtx(appName, 18), batSuffix)
			case d.TailscaleOnline || (lastTelemetryAt > 0 && (nowMs-lastTelemetryAt) <= mobileStandbyWindowMs):
				d.PowerState = "standby"
				d.ActivityState = "standby"
				if d.Collecting {
					d.Status = "collecting"
				} else {
					d.Status = "online"
				}
				d.ActivitySummary = fmt.Sprintf("开机·息屏待机（上次:%s%s）", shortCtx(appName, 14), batSuffix)
			default:
				d.PowerState = "offline"
				d.ActivityState = "offline"
				d.Status = "offline"
				d.ActivitySummary = fmt.Sprintf("离线/休眠（上次:%s%s）", shortCtx(appName, 14), batSuffix)
			}
			continue
		}

		// Desktop / PC classification
		ctxLabel := firstNonEmpty(sig.LastDocument, sig.LastDomain, sig.LastTitle, sig.LastProcess)
		procLabel := firstNonEmpty(sig.LastProcess, "未知应用")
		cpuSuffix := ""
		if sig.CpuPct != nil {
			cpuSuffix = fmt.Sprintf(" · CPU %.0f%%", *sig.CpuPct)
		}

		if d.Collecting {
			d.PowerState = "powered_on"
			d.Status = "collecting"
			switch {
			case eventRecent && sig.LastInMeeting:
				d.ActivityState = "meeting"
				d.ActivitySummary = fmt.Sprintf("已开机·影音/会议中（%s）", shortCtx(firstNonEmpty(ctxLabel, procLabel), 20))
			case eventRecent && !sig.LastIsIdle:
				d.ActivityState = "active"
				actNote := ""
				if sig.LastActivityPct > 0 {
					actNote = fmt.Sprintf(" · 键鼠 %d%%", sig.LastActivityPct)
				}
				d.ActivitySummary = fmt.Sprintf("已开机·正在用 %s%s", shortCtx(procLabel, 18), actNote)
			default:
				d.ActivityState = "idle"
				d.ActivitySummary = fmt.Sprintf("已开机·人离开/锁屏待机%s", cpuSuffix)
			}
		} else if d.TailscaleOnline {
			d.PowerState = "powered_on_agent_stopped"
			d.ActivityState = "standby"
			d.Status = "online"
			d.ActivitySummary = fmt.Sprintf("已开机(未开采集)·上次:%s", shortCtx(procLabel, 16))
		} else {
			d.PowerState = "off_or_sleep"
			d.ActivityState = "offline"
			d.Status = "offline"
			d.ActivitySummary = fmt.Sprintf("已关机/休眠·上次:%s", shortCtx(procLabel, 16))
		}
	}
	return devices
}

var probePatternChunk = func() []byte {
	buf := make([]byte, 32*1024)
	var x uint32 = 0x12345678
	for i := range buf {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		buf[i] = byte(x)
	}
	return buf
}()

func setProbeHeaders(w http.ResponseWriter, ts TailscalePeerInfo) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Keeper-Client-IP", ts.ClientIP)
	w.Header().Set("X-Keeper-Tailscale-Mode", ts.Mode)
	if ts.CurAddr != "" {
		w.Header().Set("X-Keeper-Tailscale-Addr", ts.CurAddr)
	}
	if ts.Relay != "" {
		w.Header().Set("X-Keeper-Tailscale-Relay", ts.Relay)
	}
}

func (s *Server) handleNetProbeGet(w http.ResponseWriter, r *http.Request) {
	clientIP := extractClientIP(r)
	ts := s.inspectTailscalePeer(r.Context(), clientIP)
	setProbeHeaders(w, ts)

	mode := r.URL.Query().Get("mode")
	bytesParam, _ := strconv.Atoi(r.URL.Query().Get("bytes"))
	if mode == "download" && bytesParam <= 0 {
		bytesParam = 262144
	}
	if bytesParam > 0 {
		if bytesParam > 2*1024*1024 {
			bytesParam = 2 * 1024 * 1024
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.Itoa(bytesParam))
		w.WriteHeader(http.StatusOK)
		rem := bytesParam
		for rem > 0 {
			n := len(probePatternChunk)
			if rem < n {
				n = rem
			}
			if _, err := w.Write(probePatternChunk[:n]); err != nil {
				return
			}
			rem -= n
		}
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"server_time_ms": time.Now().UTC().UnixMilli(),
		"client_ip":      clientIP,
		"tailscale":      ts,
	})
}

func (s *Server) handleNetProbePost(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	clientIP := extractClientIP(r)
	n, err := io.Copy(io.Discard, io.LimitReader(r.Body, 4*1024*1024))
	if err != nil {
		writeError(w, http.StatusBadRequest, "read_failed", err.Error())
		return
	}
	elapsedMs := time.Since(start).Milliseconds()
	if elapsedMs <= 0 {
		elapsedMs = 1
	}
	ts := s.inspectTailscalePeer(r.Context(), clientIP)
	setProbeHeaders(w, ts)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"received_bytes": n,
		"server_recv_ms": elapsedMs,
		"server_time_ms": time.Now().UTC().UnixMilli(),
		"client_ip":      clientIP,
		"tailscale":      ts,
	})
}
