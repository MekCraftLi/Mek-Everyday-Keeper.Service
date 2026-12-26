package api

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/netlinks"
)

func netFloatPtr(v float64) *float64 { return &v }
func netInt64Ptr(v int64) *int64     { return &v }

func writeNetFixtures(t *testing.T, dir string) int64 {
	t.Helper()
	baseTS := int64(1797269478)

	// --- snapshot.json (mirrors /opt/mek-net/src/mek_net.py output) ---
	snap := netlinks.Snapshot{
		UpdatedAt: "2026-12-14T17:31:18Z",
		UpdatedTS: baseTS,
		Meta: map[string]any{
			"station_host": "Mek-Station",
			"station_user": "mekli",
			"peer_host":    "Mek-Host",
			"peer_user":    "jiaha",
			"ssh_port":     22,
			"ipv6_table":   206,
		},
		ActiveDefaultLink: "fastp2p",
		IPv6Route: map[string]any{
			"iface":         "wlp0s20f0u8",
			"table":         206,
			"table_default": "default via fe80::723a:a6ff:feac:1802 dev wlp0s20f0u8 proto ra",
		},
		Links: []netlinks.Link{
			{
				ID:                "fastp2p",
				Name:              "FastP2P IPv4 直连",
				ShortName:         "FastP2P",
				Priority:          1,
				Transport:         "ipv4-direct",
				Protocol:          "fastp2p",
				BandwidthMbps:     200,
				MTU:               1400,
				Color:             "#10b981",
				StationIface:      "fastp2p0",
				StationIP:         "192.168.129.2",
				StationSubnet:     "192.168.129.0/24",
				StationPort:       "8161/tcp+udp",
				StationService:    []string{"fastp2p-client.service"},
				StationConfig:     "/etc/fastp2p/config.conf",
				PeerIface:         "fastp2p0",
				PeerIP:            "192.168.129.1",
				PeerPort:          "1032/tcp+udp",
				PeerService:       "fastp2p",
				PeerConfig:        `C:\ProgramData\fastp2p\config.conf`,
				SSHAliasToPeer:    "Mek-Host-FastP2P",
				SSHAliasToStation: "Mek-Station-FastP2P",
				WarnRTTMs:         60,
				WarnLossPct:       2,
				Live: netlinks.LinkLive{
					TS:            baseTS - 2,
					LinkID:        "fastp2p",
					Up:            1,
					IfaceUp:       1,
					ServiceActive: 1,
					ICMPRTTMs:     netFloatPtr(20.5),
					ICMPP95Ms:     netFloatPtr(25),
					ICMPJitterMs:  netFloatPtr(0.3),
					LossPct:       netFloatPtr(0),
					TCPRTTMs:      netFloatPtr(27),
					RxBytes:       54392379,
					TxBytes:       307165243,
					RxBps:         2477.8,
					TxBps:         2494.7,
					ProtoState:    "p2p-direct-ipv4",
					Endpoint:      "192.168.129.1:1032",
					Detail:        map[string]any{"services": map[string]any{"fastp2p-client.service": "active"}},
				},
			},
			{
				ID:                "tailscale",
				Name:              "Tailscale IPv6 直连",
				ShortName:         "Tailscale",
				Priority:          2,
				Transport:         "ipv6-direct",
				Protocol:          "tailscale",
				BandwidthMbps:     100,
				MTU:               1280,
				Color:             "#6366f1",
				StationIface:      "tailscale0",
				StationIP:         "100.77.106.126",
				StationService:    []string{"tailscaled.service"},
				PeerIP:            "100.119.227.40",
				PeerPort:          "41641/udp",
				SSHAliasToPeer:    "Mek-Host-TS",
				SSHAliasToStation: "Mek-Station-TS",
				WarnRTTMs:         80,
				WarnLossPct:       2,
				Live: netlinks.LinkLive{
					TS:            baseTS - 2,
					LinkID:        "tailscale",
					Up:            1,
					IfaceUp:       1,
					ServiceActive: 1,
					LossPct:       netFloatPtr(0),
					TCPRTTMs:      netFloatPtr(44.9),
					ProtoState:    "direct-ipv6",
					Endpoint:      "[2409:8a70::1]:41641",
				},
			},
			{
				ID:                "sakurafrp",
				Name:              "SakuraFRP WireGuard",
				ShortName:         "SakuraFRP",
				Priority:          3,
				Transport:         "frp-wg",
				Protocol:          "wireguard",
				BandwidthMbps:     10,
				MTU:               1280,
				Color:             "#f59e0b",
				StationIface:      "sakurafrp",
				StationIP:         "10.88.0.1",
				StationService:    []string{"wg-quick@sakurafrp.service", "frpc-sakurafrp.service"},
				PeerIP:            "10.88.0.2",
				PeerPort:          "50142/udp",
				SSHAliasToPeer:    "Mek-Host-Sakura",
				SSHAliasToStation: "Mek-Station-Sakura",
				WarnRTTMs:         120,
				WarnLossPct:       3,
				Live: netlinks.LinkLive{
					TS:              baseTS - 2,
					LinkID:          "sakurafrp",
					Up:              1,
					IfaceUp:         1,
					ServiceActive:   1,
					ICMPRTTMs:       netFloatPtr(50),
					ICMPP95Ms:       netFloatPtr(80),
					ICMPJitterMs:    netFloatPtr(20),
					LossPct:         netFloatPtr(1.5),
					TCPRTTMs:        netFloatPtr(31),
					ProtoState:      "wg-handshake-ok",
					Endpoint:        "127.0.0.1:37163",
					HandshakeAgeSec: netInt64Ptr(124),
				},
			},
			{
				ID:                "relay",
				Name:              "公网中继 WireGuard",
				ShortName:         "Relay",
				Priority:          4,
				Transport:         "public-wg",
				Protocol:          "wireguard",
				BandwidthMbps:     3,
				MTU:               1420,
				Color:             "#8b5cf6",
				StationIface:      "relay",
				StationIP:         "192.168.99.3",
				StationService:    []string{"wg-quick@relay.service"},
				PeerIP:            "192.168.99.2",
				PeerPort:          "57806/udp",
				SSHAliasToPeer:    "Mek-Host-Relay",
				SSHAliasToStation: "Mek-Station-Relay",
				WarnRTTMs:         150,
				WarnLossPct:       3,
				Live: netlinks.LinkLive{
					TS:            baseTS - 2,
					LinkID:        "relay",
					Up:            0,
					IfaceUp:       1,
					ServiceActive: 0,
					LossPct:       netFloatPtr(100),
					ProtoState:    "wg-no-handshake",
					Endpoint:      "111.228.13.105:51820",
				},
			},
		},
		Audit: []netlinks.AuditCheck{
			{ID: "no-zombie-p2p6", Title: "无僵尸 p2p6 隧道", Status: "pass", Detail: "p2p6 接口已清理"},
			{ID: "ssh-managed", Title: "SSH 托管选路配置", Status: "warn", Detail: "尚未运行 mek-net sync --apply"},
		},
	}
	snapBytes, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), snapBytes, 0o644); err != nil {
		t.Fatalf("write snapshot: %v", err)
	}

	// --- metrics.db ---
	dbPath := filepath.Join(dir, "metrics.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatalf("open metrics db: %v", err)
	}
	defer db.Close()
	schema := `
CREATE TABLE probe_samples (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  link_id TEXT NOT NULL,
  up INTEGER NOT NULL,
  iface_up INTEGER NOT NULL,
  service_active INTEGER NOT NULL,
  icmp_rtt_ms REAL,
  icmp_p95_ms REAL,
  icmp_jitter_ms REAL,
  loss_pct REAL,
  tcp_rtt_ms REAL,
  rx_bytes INTEGER DEFAULT 0,
  tx_bytes INTEGER DEFAULT 0,
  rx_bps REAL DEFAULT 0,
  tx_bps REAL DEFAULT 0,
  rx_errors INTEGER DEFAULT 0,
  tx_errors INTEGER DEFAULT 0,
  proto_state TEXT DEFAULT '',
  endpoint TEXT DEFAULT '',
  handshake_age_sec INTEGER,
  detail_json TEXT DEFAULT '{}'
);
CREATE TABLE bench_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  link_id TEXT NOT NULL,
  duration_sec INTEGER NOT NULL,
  tx_mbps REAL,
  rx_mbps REAL,
  retransmits INTEGER,
  jitter_ms REAL,
  rtt_ms REAL,
  ok INTEGER NOT NULL,
  error TEXT DEFAULT ''
);
CREATE TABLE events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts INTEGER NOT NULL,
  level TEXT NOT NULL,
  link_id TEXT NOT NULL,
  category TEXT NOT NULL,
  message TEXT NOT NULL,
  detail_json TEXT DEFAULT '{}'
);`
	if _, err := db.Exec(schema); err != nil {
		t.Fatalf("create metrics schema: %v", err)
	}

	insertProbe := func(ts int64, linkID string, up int, icmp, p95, jitter, loss, tcp, rxBps, txBps any) {
		t.Helper()
		_, err := db.Exec(`
			INSERT INTO probe_samples(ts, link_id, up, iface_up, service_active,
				icmp_rtt_ms, icmp_p95_ms, icmp_jitter_ms, loss_pct, tcp_rtt_ms,
				rx_bytes, tx_bytes, rx_bps, tx_bps, proto_state, endpoint)
			VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?, 0, 0, ?, ?, 'test-state', '')`,
			ts, linkID, up, up, icmp, p95, jitter, loss, tcp, rxBps, txBps)
		if err != nil {
			t.Fatalf("insert probe %s: %v", linkID, err)
		}
	}
	// fastp2p: 3 in-window samples.
	insertProbe(baseTS-3600, "fastp2p", 1, 18.0, 22.0, 0.5, 0.0, 25.0, 1_000_000.0, 2_000_000.0)
	insertProbe(baseTS-1800, "fastp2p", 1, 20.0, 24.0, 1.2, 0.0, 26.0, 2_500_000.0, 3_000_000.0)
	insertProbe(baseTS-600, "fastp2p", 1, 20.5, 25.0, 0.3, 0.0, 27.0, 1_500_000.0, 2_500_000.0)
	// tailscale: one in-window sample with NULL ICMP + one old sample outside 24h.
	insertProbe(baseTS-900, "tailscale", 1, nil, nil, nil, 0.0, 44.9, 310_000.0, 16_976_000.0)
	insertProbe(baseTS-3*86400, "tailscale", 0, 500.0, 500.0, 0.0, 100.0, nil, 0.0, 0.0)
	insertProbe(baseTS-500, "sakurafrp", 1, 50.0, 80.0, 20.0, 1.5, 31.0, 500_000.0, 400_000.0)
	insertProbe(baseTS-650, "relay", 0, nil, nil, nil, 100.0, nil, 0.0, 0.0)

	if _, err := db.Exec(`
		INSERT INTO bench_runs(ts, link_id, duration_sec, tx_mbps, rx_mbps, retransmits, jitter_ms, rtt_ms, ok, error)
		VALUES (?, 'fastp2p', 4, 180.0, 150.0, 2, 1.1, 22.0, 1, '')`, baseTS-1200); err != nil {
		t.Fatalf("insert successful bench: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO bench_runs(ts, link_id, duration_sec, tx_mbps, rx_mbps, retransmits, jitter_ms, rtt_ms, ok, error)
		VALUES (?, 'fastp2p', 4, NULL, NULL, NULL, NULL, NULL, 0, 'tx failed')`, baseTS-60); err != nil {
		t.Fatalf("insert failed bench: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO events(ts, level, link_id, category, message, detail_json)
		VALUES
		  (?, 'info', 'fastp2p', 'state_change', '链路 fastp2p 已恢复', '{"rtt":18}'),
		  (?, 'warn', 'tailscale', 'derp_fallback', 'Tailscale 降级至中继', '{}'),
		  (?, 'error', 'relay', 'state_change', '链路 relay 离线', '{}')`,
		baseTS-300, baseTS-200, baseTS-100); err != nil {
		t.Fatalf("insert events: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close metrics db: %v", err)
	}

	// --- diag snapshots ---
	diagDir := filepath.Join(dir, "diag")
	if err := os.MkdirAll(diagDir, 0o755); err != nil {
		t.Fatalf("mkdir diag: %v", err)
	}
	writeDiag := func(name string, netcheck string) {
		t.Helper()
		doc := map[string]any{
			"ts":                 baseTS - 100,
			"created_at":         "2026-12-14T17:29:20Z",
			"tailscale_netcheck": netcheck,
			"ipv6_route":         map[string]any{"iface": "wlp0s20f0u8", "table": 206},
			"ip_route_v4":        "default via 192.168.0.1 dev enp6s0",
			"ip_rule_v6":         "5222:\tfrom 2000::/3 lookup 206 proto static",
			"audit":              []map[string]any{{"id": "no-zombie-p2p6", "status": "pass"}},
		}
		b, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			t.Fatalf("marshal diag: %v", err)
		}
		if err := os.WriteFile(filepath.Join(diagDir, name), b, 0o644); err != nil {
			t.Fatalf("write diag: %v", err)
		}
	}
	writeDiag("diag-20261215-010000.json", "UDP: true")
	writeDiag("diag-20261215-020000.json", "UDP: false")

	return baseTS
}

func netRequest(t *testing.T, h http.Handler, method, target, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeNetJSON[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode json: %v body=%s", err, rec.Body.String())
	}
	return out
}

func findNetLink(t *testing.T, links []netlinks.LinkOverview, id string) netlinks.LinkOverview {
	t.Helper()
	for _, l := range links {
		if l.ID == id {
			return l
		}
	}
	t.Fatalf("link %q not found in overview", id)
	return netlinks.LinkOverview{}
}

func approxEqual(got, want, tol float64) bool {
	d := got - want
	if d < 0 {
		d = -d
	}
	return d <= tol
}

func TestNetLinksEndpointsWithFixtures(t *testing.T) {
	dataDir := t.TempDir()
	baseTS := writeNetFixtures(t, dataDir)
	t.Setenv("KEEPER_MEKNET_DATA_DIR", dataDir)

	srv, _, _, token := setupTestServer(t)
	h := srv.Handler()

	// Auth is enforced by the shared API middleware.
	if rec := netRequest(t, h, http.MethodGet, "/api/v1/net/links/overview", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 1. Overview
	overview := decodeNetJSON[netlinks.OverviewResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/overview", token))
	if !overview.Available || !overview.SnapshotAvailable || !overview.DBAvailable {
		t.Fatalf("expected available overview, got %+v", overview)
	}
	if overview.UpdatedTS != baseTS || overview.ActiveDefaultLink != "fastp2p" {
		t.Fatalf("unexpected snapshot envelope: %+v", overview)
	}
	if len(overview.Links) != 4 || len(overview.Audit) != 2 {
		t.Fatalf("unexpected links/audit counts: %d/%d", len(overview.Links), len(overview.Audit))
	}
	if overview.Meta["station_host"] != "Mek-Station" {
		t.Fatalf("unexpected meta: %+v", overview.Meta)
	}

	fast := findNetLink(t, overview.Links, "fastp2p")
	if fast.Priority != 1 || fast.BandwidthMbps != 200 || fast.Live.Up != 1 {
		t.Fatalf("unexpected fastp2p link: %+v", fast)
	}
	if fast.SampleCount24h != 3 || fast.Uptime24hPct == nil || !approxEqual(*fast.Uptime24hPct, 100, 0.01) {
		t.Fatalf("unexpected fastp2p uptime stats: %+v", fast.LinkStats)
	}
	if fast.AvgRTT24hMs == nil || !approxEqual(*fast.AvgRTT24hMs, 19.5, 0.001) {
		t.Fatalf("unexpected avg rtt: %+v", fast.AvgRTT24hMs)
	}
	if fast.P95RTT24hMs == nil || !approxEqual(*fast.P95RTT24hMs, 23.67, 0.001) {
		t.Fatalf("unexpected p95 rtt: %+v", fast.P95RTT24hMs)
	}
	if fast.AvgLoss24hPct == nil || !approxEqual(*fast.AvgLoss24hPct, 0, 0.001) {
		t.Fatalf("unexpected loss: %+v", fast.AvgLoss24hPct)
	}
	wantSpark := []float64{18, 20, 20.5}
	if len(fast.SparklineRTT) != len(wantSpark) {
		t.Fatalf("sparkline = %v, want %v", fast.SparklineRTT, wantSpark)
	}
	for i, want := range wantSpark {
		if !approxEqual(fast.SparklineRTT[i], want, 0.001) {
			t.Fatalf("sparkline[%d] = %v, want %v", i, fast.SparklineRTT[i], want)
		}
	}
	if fast.LatestBench == nil || !fast.LatestBench.OK || fast.LatestBench.TS != baseTS-1200 {
		t.Fatalf("unexpected latest bench: %+v", fast.LatestBench)
	}
	if fast.LatestBench.TxMbps == nil || !approxEqual(*fast.LatestBench.TxMbps, 180, 0.01) {
		t.Fatalf("unexpected bench tx: %+v", fast.LatestBench.TxMbps)
	}
	if fast.LatestBench.RxMbps == nil || !approxEqual(*fast.LatestBench.RxMbps, 150, 0.01) {
		t.Fatalf("unexpected bench rx: %+v", fast.LatestBench.RxMbps)
	}
	if fast.LatestBench.Retransmits == nil || *fast.LatestBench.Retransmits != 2 {
		t.Fatalf("unexpected bench retransmits: %+v", fast.LatestBench.Retransmits)
	}

	tail := findNetLink(t, overview.Links, "tailscale")
	if tail.SampleCount24h != 1 || tail.AvgRTT24hMs != nil || tail.P95RTT24hMs != nil {
		t.Fatalf("unexpected tailscale stats: %+v", tail.LinkStats)
	}
	if len(tail.SparklineRTT) != 1 || !approxEqual(tail.SparklineRTT[0], 44.9, 0.001) {
		t.Fatalf("expected tcp sparkline fallback, got %v", tail.SparklineRTT)
	}
	if tail.LatestBench != nil {
		t.Fatalf("expected nil tailscale bench, got %+v", tail.LatestBench)
	}

	relay := findNetLink(t, overview.Links, "relay")
	if relay.Live.Up != 0 || relay.SampleCount24h != 1 || relay.Uptime24hPct == nil || *relay.Uptime24hPct != 0 {
		t.Fatalf("unexpected relay stats: %+v", relay.LinkStats)
	}
	if relay.AvgRTT24hMs != nil || relay.AvgLoss24hPct == nil || !approxEqual(*relay.AvgLoss24hPct, 100, 0.001) {
		t.Fatalf("unexpected relay rtt/loss: %+v", relay.LinkStats)
	}
	if len(relay.SparklineRTT) != 0 {
		t.Fatalf("expected empty relay sparkline, got %v", relay.SparklineRTT)
	}

	if overview.Summary.OnlineCount != 3 || overview.Summary.TotalCount != 4 {
		t.Fatalf("unexpected summary counts: %+v", overview.Summary)
	}
	if overview.Summary.BestRTTMs == nil || !approxEqual(*overview.Summary.BestRTTMs, 20.5, 0.001) {
		t.Fatalf("unexpected best rtt: %+v", overview.Summary.BestRTTMs)
	}
	if !approxEqual(overview.Summary.AggregateCapMbps, 313, 0.01) || overview.Summary.ActiveDefaultLink != "fastp2p" {
		t.Fatalf("unexpected summary: %+v", overview.Summary)
	}

	// 2. Series (24h default)
	series24 := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series", token))
	if !series24.Available || series24.Range != "24h" || series24.BucketSec != 300 {
		t.Fatalf("unexpected 24h series envelope: %+v", series24)
	}
	if series24.FromTS != baseTS-86400 || series24.ToTS != baseTS || len(series24.Links) != 4 {
		t.Fatalf("unexpected 24h series window/links: %+v", series24)
	}
	seriesLinkByID := func(resp netlinks.SeriesResponse, id string) netlinks.SeriesLink {
		t.Helper()
		for _, l := range resp.Links {
			if l.LinkID == id {
				return l
			}
		}
		t.Fatalf("series link %q not found", id)
		return netlinks.SeriesLink{}
	}
	fastSeries := seriesLinkByID(series24, "fastp2p")
	if len(fastSeries.Points) != 3 {
		t.Fatalf("expected 3 fastp2p buckets, got %d: %+v", len(fastSeries.Points), fastSeries.Points)
	}
	pt := fastSeries.Points[0]
	if pt.TS%300 != 0 {
		t.Fatalf("bucket ts %d not aligned to 300s", pt.TS)
	}
	if pt.ICMPRTTMs == nil || !approxEqual(*pt.ICMPRTTMs, 18, 0.001) ||
		pt.TCPRTTMs == nil || !approxEqual(*pt.TCPRTTMs, 25, 0.001) ||
		pt.ICMPP95Ms == nil || !approxEqual(*pt.ICMPP95Ms, 22, 0.001) ||
		pt.ICMPJitter == nil || !approxEqual(*pt.ICMPJitter, 0.5, 0.001) ||
		pt.LossPct == nil || !approxEqual(*pt.LossPct, 0, 0.001) ||
		pt.RxMbps == nil || !approxEqual(*pt.RxMbps, 1, 0.001) ||
		pt.TxMbps == nil || !approxEqual(*pt.TxMbps, 2, 0.001) ||
		!approxEqual(pt.Up, 1, 0.001) {
		t.Fatalf("unexpected first fastp2p point: %+v", pt)
	}
	tailSeries := seriesLinkByID(series24, "tailscale")
	if len(tailSeries.Points) != 1 {
		t.Fatalf("expected only in-window tailscale point, got %d", len(tailSeries.Points))
	}
	tp := tailSeries.Points[0]
	if tp.ICMPRTTMs != nil || tp.TCPRTTMs == nil || !approxEqual(*tp.TCPRTTMs, 44.9, 0.001) {
		t.Fatalf("unexpected tailscale point: %+v", tp)
	}
	if tp.RxMbps == nil || !approxEqual(*tp.RxMbps, 0.31, 0.001) || tp.TxMbps == nil || !approxEqual(*tp.TxMbps, 16.976, 0.001) {
		t.Fatalf("unexpected tailscale mbps conversion: %+v", tp)
	}
	relaySeries := seriesLinkByID(series24, "relay")
	if len(relaySeries.Points) != 1 || relaySeries.Points[0].Up != 0 || relaySeries.Points[0].LossPct == nil || *relaySeries.Points[0].LossPct != 100 {
		t.Fatalf("unexpected relay series: %+v", relaySeries.Points)
	}

	series1h := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series?range=1h", token))
	if series1h.Range != "1h" || series1h.BucketSec != 60 || series1h.FromTS != baseTS-3600 {
		t.Fatalf("unexpected 1h series envelope: %+v", series1h)
	}
	if len(seriesLinkByID(series1h, "fastp2p").Points) != 3 {
		t.Fatalf("expected 3 fastp2p points in 1h")
	}

	series6h := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series?range=6h", token))
	if series6h.Range != "6h" || series6h.BucketSec != 120 {
		t.Fatalf("unexpected 6h series envelope: %+v", series6h)
	}

	series7d := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series?range=7d", token))
	if series7d.Range != "7d" || series7d.BucketSec != 1800 || series7d.FromTS != baseTS-7*86400 {
		t.Fatalf("unexpected 7d series envelope: %+v", series7d)
	}
	if got := len(seriesLinkByID(series7d, "tailscale").Points); got < 2 {
		t.Fatalf("expected 7d series to include old tailscale sample, got %d points", got)
	}

	seriesDefault := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series?range=bogus", token))
	if seriesDefault.Range != "24h" || seriesDefault.BucketSec != 300 {
		t.Fatalf("expected bogus range to fall back to 24h, got %+v", seriesDefault)
	}

	// 3. Benchmarks
	bench := decodeNetJSON[netlinks.BenchmarksResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/benchmarks?limit=30", token))
	if !bench.Available || bench.Limit != 30 || len(bench.Links) != 4 || len(bench.Runs) != 2 {
		t.Fatalf("unexpected benchmarks response: %+v", bench)
	}
	var fastBench *netlinks.BenchLink
	for i := range bench.Links {
		if bench.Links[i].LinkID == "fastp2p" {
			fastBench = &bench.Links[i]
		}
	}
	if fastBench == nil || fastBench.BandwidthMbps != 200 || fastBench.Latest == nil || !fastBench.Latest.OK {
		t.Fatalf("unexpected fastp2p benchmark summary: %+v", fastBench)
	}
	if fastBench.TxPct == nil || !approxEqual(*fastBench.TxPct, 90, 0.01) {
		t.Fatalf("unexpected tx_pct: %+v", fastBench.TxPct)
	}
	if fastBench.RxPct == nil || !approxEqual(*fastBench.RxPct, 75, 0.01) {
		t.Fatalf("unexpected rx_pct: %+v", fastBench.RxPct)
	}
	if bench.Runs[0].LinkID != "fastp2p" || bench.Runs[0].OK || bench.Runs[0].Error != "tx failed" {
		t.Fatalf("expected newest failed run first, got %+v", bench.Runs[0])
	}
	if !bench.Runs[1].OK || bench.Runs[1].TxMbps == nil || !approxEqual(*bench.Runs[1].TxMbps, 180, 0.01) {
		t.Fatalf("unexpected second run: %+v", bench.Runs[1])
	}
	benchLimited := decodeNetJSON[netlinks.BenchmarksResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/benchmarks?limit=1", token))
	if benchLimited.Limit != 1 || len(benchLimited.Runs) != 1 {
		t.Fatalf("expected limit=1 to return 1 run, got %+v", benchLimited)
	}

	// 4. Events
	events := decodeNetJSON[netlinks.EventsResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/events?limit=50", token))
	if !events.Available || events.Limit != 50 || len(events.Events) != 3 {
		t.Fatalf("unexpected events response: %+v", events)
	}
	if events.Events[0].Level != "error" || events.Events[0].LinkID != "relay" || events.Events[0].LinkName != "Relay" {
		t.Fatalf("expected newest error event first, got %+v", events.Events[0])
	}
	if events.Events[1].Category != "derp_fallback" || events.Events[2].Category != "state_change" {
		t.Fatalf("unexpected event ordering: %+v", events.Events)
	}
	if rtt, ok := events.Events[2].Detail["rtt"].(float64); !ok || rtt != 18 {
		t.Fatalf("expected decoded detail_json rtt=18, got %+v", events.Events[2].Detail)
	}
	eventsLimited := decodeNetJSON[netlinks.EventsResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/events?limit=2", token))
	if len(eventsLimited.Events) != 2 || eventsLimited.Events[0].Level != "error" {
		t.Fatalf("unexpected limited events: %+v", eventsLimited)
	}

	// 5. Diagnostics
	diag := decodeNetJSON[netlinks.DiagResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/diagnostics", token))
	if !diag.Available || diag.LatestFile != "diag-20261215-020000.json" {
		t.Fatalf("unexpected diag latest file: %+v", diag)
	}
	if diag.Latest["tailscale_netcheck"] != "UDP: false" {
		t.Fatalf("unexpected diag latest content: %+v", diag.Latest)
	}
	if len(diag.Files) != 2 || diag.Files[0].Name != "diag-20261215-020000.json" {
		t.Fatalf("unexpected diag file list: %+v", diag.Files)
	}
	if diag.Files[0].SizeBytes <= 0 || diag.Files[0].ModifiedTS <= 0 {
		t.Fatalf("expected diag file metadata, got %+v", diag.Files[0])
	}
	auditList, ok := diag.Latest["audit"].([]any)
	if !ok || len(auditList) != 1 {
		t.Fatalf("expected audit array in latest diag: %+v", diag.Latest["audit"])
	}
}

func TestNetLinksGracefulDegradation(t *testing.T) {
	srv, _, _, token := setupTestServer(t)
	h := srv.Handler()

	t.Run("empty data dir", func(t *testing.T) {
		t.Setenv("KEEPER_MEKNET_DATA_DIR", t.TempDir())

		overview := decodeNetJSON[netlinks.OverviewResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/overview", token))
		if overview.Available || len(overview.Links) != 0 || len(overview.Audit) != 0 {
			t.Fatalf("expected empty overview, got %+v", overview)
		}
		if overview.Summary.TotalCount != 0 || overview.Summary.OnlineCount != 0 || overview.Summary.BestRTTMs != nil || overview.Summary.AggregateCapMbps != 0 {
			t.Fatalf("expected zero summary, got %+v", overview.Summary)
		}
		if overview.Links == nil || overview.Audit == nil {
			t.Fatalf("expected empty arrays, not nil")
		}

		series := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series?range=24h", token))
		if series.Available || series.Range != "24h" || series.BucketSec != 300 || len(series.Links) != 0 {
			t.Fatalf("unexpected empty series: %+v", series)
		}
		if series.Links == nil {
			t.Fatalf("expected empty series links array")
		}

		bench := decodeNetJSON[netlinks.BenchmarksResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/benchmarks", token))
		if bench.Available || len(bench.Links) != 0 || len(bench.Runs) != 0 || bench.Limit != 30 {
			t.Fatalf("unexpected empty benchmarks: %+v", bench)
		}
		if bench.Links == nil || bench.Runs == nil {
			t.Fatalf("expected empty benchmark arrays, not nil")
		}

		events := decodeNetJSON[netlinks.EventsResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/events", token))
		if events.Available || len(events.Events) != 0 || events.Limit != 50 || events.Events == nil {
			t.Fatalf("unexpected empty events: %+v", events)
		}

		diag := decodeNetJSON[netlinks.DiagResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/diagnostics", token))
		if diag.Available || diag.Latest != nil || diag.LatestFile != "" || len(diag.Files) != 0 || diag.Files == nil {
			t.Fatalf("unexpected empty diagnostics: %+v", diag)
		}
	})

	t.Run("missing data dir", func(t *testing.T) {
		t.Setenv("KEEPER_MEKNET_DATA_DIR", filepath.Join(t.TempDir(), "does-not-exist"))
		overview := decodeNetJSON[netlinks.OverviewResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/overview", token))
		if overview.Available || len(overview.Links) != 0 || overview.Summary.TotalCount != 0 {
			t.Fatalf("expected missing dir empty overview, got %+v", overview)
		}
		diag := decodeNetJSON[netlinks.DiagResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/diagnostics", token))
		if diag.Available || len(diag.Files) != 0 {
			t.Fatalf("expected missing dir empty diagnostics, got %+v", diag)
		}
	})

	t.Run("corrupt snapshot and missing db", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), []byte("{not-json"), 0o644); err != nil {
			t.Fatalf("write corrupt snapshot: %v", err)
		}
		t.Setenv("KEEPER_MEKNET_DATA_DIR", dir)

		rec := netRequest(t, h, http.MethodGet, "/api/v1/net/links/overview", token)
		overview := decodeNetJSON[netlinks.OverviewResponse](t, rec)
		if overview.Available || len(overview.Links) != 0 || overview.Error == "" {
			t.Fatalf("expected graceful corrupt overview, got %+v", overview)
		}
		series := decodeNetJSON[netlinks.SeriesResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/series", token))
		if series.Available || len(series.Links) != 0 {
			t.Fatalf("expected graceful corrupt series, got %+v", series)
		}
		bench := decodeNetJSON[netlinks.BenchmarksResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/benchmarks", token))
		if bench.Available || len(bench.Runs) != 0 {
			t.Fatalf("expected graceful corrupt benchmarks, got %+v", bench)
		}
		ev := decodeNetJSON[netlinks.EventsResponse](t, netRequest(t, h, http.MethodGet, "/api/v1/net/links/events", token))
		if ev.Available || len(ev.Events) != 0 {
			t.Fatalf("expected graceful corrupt events, got %+v", ev)
		}
	})
}
