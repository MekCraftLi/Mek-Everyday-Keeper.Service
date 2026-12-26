package api

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestClassifyTailscalePeer(t *testing.T) {
	doc := &tailscaleStatusDoc{
		TailscaleIPs: []string{"100.77.106.126"},
		Self: &tailscalePeerNode{
			HostName:     "mek-ubuntu",
			OS:           "linux",
			TailscaleIPs: []string{"100.77.106.126"},
		},
		Peer: map[string]*tailscalePeerNode{
			"p1": {
				HostName:     "RMX3700",
				OS:           "android",
				TailscaleIPs: []string{"100.109.240.13"},
				CurAddr:      "192.168.10.148:47125",
				Relay:        "tok",
				Online:       true,
			},
			"p2": {
				HostName:     "RemoteLaptop",
				OS:           "windows",
				TailscaleIPs: []string{"100.119.227.40"},
				CurAddr:      "",
				Relay:        "hkg",
				Online:       true,
			},
		},
	}

	direct := classifyTailscalePeer(doc, "100.109.240.13")
	if !direct.Detected || direct.Mode != "direct" || direct.CurAddr != "192.168.10.148:47125" {
		t.Fatalf("unexpected direct classify result: %+v", direct)
	}

	relay := classifyTailscalePeer(doc, "100.119.227.40")
	if !relay.Detected || relay.Mode != "relay" || relay.Relay != "hkg" {
		t.Fatalf("unexpected relay classify result: %+v", relay)
	}

	local := classifyTailscalePeer(doc, "127.0.0.1")
	if !local.Detected || local.Mode != "local" {
		t.Fatalf("unexpected local classify result: %+v", local)
	}

	unknown := classifyTailscalePeer(doc, "10.0.0.5")
	if unknown.Detected || unknown.Mode != "unknown" {
		t.Fatalf("unexpected unknown classify result: %+v", unknown)
	}
}

func TestNetProbeEndpointsWithMockTailscaleSocket(t *testing.T) {
	tmp := t.TempDir()
	db, err := sqlite.Open(filepath.Join(tmp, "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	store, err := assets.NewStore(filepath.Join(tmp, "assets"))
	if err != nil {
		t.Fatalf("new asset store: %v", err)
	}

	// Unix socket paths are capped at ~108 bytes, which t.TempDir() can exceed under a
	// deep TMPDIR, so the listening socket gets its own short scratch directory.
	sockDir, err := os.MkdirTemp("", "tsprobe")
	if err != nil {
		t.Fatalf("mkdir socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "ts.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	mockMux := http.NewServeMux()
	mockMux.HandleFunc("/localapi/v0/status", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(tailscaleStatusDoc{
			TailscaleIPs: []string{"100.77.106.126"},
			Peer: map[string]*tailscalePeerNode{
				"phone": {
					HostName:     "RMX3700",
					OS:           "android",
					TailscaleIPs: []string{"100.109.240.13"},
					CurAddr:      "[2409:8a70::1]:47125",
					Relay:        "tok",
					Online:       true,
				},
			},
		})
	})
	go func() { _ = http.Serve(ln, mockMux) }()

	cfg := config.Config{
		Server: config.ServerConfig{AuthToken: "secret", MaxBodyBytes: 8 * 1024 * 1024},
	}
	srv := NewServer(cfg, db, store)
	srv.tailscaledSock = sockPath
	h := srv.Handler()

	// 1. Info probe
	req := httptest.NewRequest(http.MethodGet, "/api/v1/net/probe?mode=info", nil)
	req.Header.Set("Authorization", "Bearer secret")
	req.RemoteAddr = "100.109.240.13:51234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("info probe status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Keeper-Tailscale-Mode") != "direct" {
		t.Fatalf("expected direct header, got %q", rec.Header().Get("X-Keeper-Tailscale-Mode"))
	}

	// 2. Download probe
	dlReq := httptest.NewRequest(http.MethodGet, "/api/v1/net/probe?mode=download&bytes=65536", nil)
	dlReq.Header.Set("Authorization", "Bearer secret")
	dlReq.RemoteAddr = "100.109.240.13:51234"
	dlRec := httptest.NewRecorder()
	h.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.Len() != 65536 {
		t.Fatalf("download probe code=%d len=%d", dlRec.Code, dlRec.Body.Len())
	}

	// 3. Upload probe
	payload := bytes.Repeat([]byte("A"), 32768)
	ulReq := httptest.NewRequest(http.MethodPost, "/api/v1/net/probe", bytes.NewReader(payload))
	ulReq.Header.Set("Authorization", "Bearer secret")
	ulReq.RemoteAddr = "100.109.240.13:51234"
	ulRec := httptest.NewRecorder()
	h.ServeHTTP(ulRec, ulReq)
	if ulRec.Code != http.StatusOK {
		t.Fatalf("upload probe status=%d body=%s", ulRec.Code, ulRec.Body.String())
	}
	var ulJSON struct {
		ReceivedBytes int64             `json:"received_bytes"`
		Tailscale     TailscalePeerInfo `json:"tailscale"`
	}
	if err := json.Unmarshal(ulRec.Body.Bytes(), &ulJSON); err != nil {
		t.Fatalf("decode upload resp: %v", err)
	}
	if ulJSON.ReceivedBytes != 32768 || ulJSON.Tailscale.Mode != "direct" {
		t.Fatalf("unexpected upload response: %+v", ulJSON)
	}

	// 4. Enrich device status (standby/active/off_or_sleep)
	nowMs := int64(1796285000000)
	if _, _, err := db.IngestEvents(t.Context(), &model.Device{ID: "android-rmx3700", Name: "RMX3700", OS: "android", LastSeenAt: nowMs - 30_000}, []model.WindowEvent{
		{ID: "01TESTEV000000000000000001", DeviceID: "android-rmx3700", StartAt: nowMs - 60_000, EndAt: nowMs - 10_000, DurationMs: 50_000, ProcessName: "tv.danmaku.bili", WindowTitle: "哔哩哔哩"},
	}, nil); err != nil {
		t.Fatalf("ingest test android event: %v", err)
	}
	enriched := srv.enrichDevicesStatus(t.Context(), []EnrichedDevice{
		{ID: "android-rmx3700", Name: "RMX3700", OS: "android", LastSeenAt: nowMs - 30_000},
		{ID: "win-old", Name: "OldPC", OS: "windows", LastSeenAt: nowMs - 3600_000},
	}, nowMs)
	if enriched[0].PowerState != "screen_on" || enriched[0].ActivityState != "active" || enriched[0].TailscaleMode != "direct" {
		t.Fatalf("unexpected enriched android device: %+v", enriched[0])
	}
	if enriched[1].PowerState != "off_or_sleep" || enriched[1].ActivityState != "offline" || enriched[1].TailscaleOnline {
		t.Fatalf("unexpected enriched offline device: %+v", enriched[1])
	}
}
