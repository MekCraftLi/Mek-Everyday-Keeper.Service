package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/routers"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestRoutersEndpointsAndDeviceEnrichment(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	store, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("assets store: %v", err)
	}

	cfg := config.Default()
	cfg.Server.AuthToken = "tok"
	srv := NewServer(cfg, db, store)
	rSvc := routers.NewService(db, filepath.Join(dir, "routers"))
	rSvc.SetProbeFunc(func(_ context.Context, target routers.RouterTarget) (string, error) {
		return "STAT 100 0 100 1800 0 0 0 0\nMEM MemTotal: 400000\nMEM MemAvailable: 200000\nLOAD 0.42 0.30 0.25 1/80\nUP 1234.5\nTEMP 52000\nCONN 88\nDF 10000 2000 20%\nNET eth2 1000 2000\nNET f2p-lan 500 500\n", nil
	})
	srv.SetRoutersService(rSvc)

	req := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		httpReq := httptest.NewRequest(method, path, rdr)
		httpReq.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httpReq)
		return rec
	}

	// Probe triggers collection & registers devices.
	rec := req(http.MethodPost, "/api/v1/routers/probe", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /routers/probe = %d: %s", rec.Code, rec.Body.String())
	}

	// Overview returns both routers online with parsed telemetry.
	rec = req(http.MethodGet, "/api/v1/routers/overview", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /routers/overview = %d: %s", rec.Code, rec.Body.String())
	}
	var ov routers.OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(ov.Routers) != 2 || !ov.Routers[0].Online || ov.Routers[0].MemPct == nil {
		t.Fatalf("unexpected overview payload: %+v", ov)
	}

	// /api/v1/devices includes both routers as collecting/active with enriched metrics.
	rec = req(http.MethodGet, "/api/v1/devices", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /devices = %d: %s", rec.Code, rec.Body.String())
	}
	var devResp struct {
		Count   int              `json:"count"`
		Devices []EnrichedDevice `json:"devices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &devResp); err != nil {
		t.Fatalf("decode devices: %v", err)
	}
	if devResp.Count != 2 {
		t.Fatalf("expected 2 router devices, got %d", devResp.Count)
	}
	for _, d := range devResp.Devices {
		if d.OS != routers.DeviceOS || !d.Collecting || d.ActivityState != "active" || d.MemPct == nil || d.TempC == nil {
			t.Fatalf("unexpected enriched router device: %+v", d)
		}
	}
}
