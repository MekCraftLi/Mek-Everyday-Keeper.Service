package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/camera"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestCameraOverviewAndControlEndpoints(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.Server.AuthToken = "test-tok"
	srv := NewServer(cfg, db, store)
	cs := camera.NewService(db, store, filepath.Join(dir, "camera"))
	defer cs.Close()
	srv.SetCameraService(cs)
	h := srv.Handler()

	// 1. Embedded index.html includes home/camera subnav route.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-route="home/camera"`) {
		t.Fatalf("expected index.html with home/camera route, status=%d", rec.Code)
	}

	// 2. Embedded /js/views/home-camera.js serves 200 without legacy subnet fallbacks.
	req = httptest.NewRequest(http.MethodGet, "/js/views/home-camera.js", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "export function renderHomeCameraView") {
		t.Fatalf("expected /js/views/home-camera.js 200, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "192.168.10.143") {
		t.Fatalf("home-camera.js still contains legacy 192.168.10.143 fallback")
	}

	// 3. GET /api/v1/camera/overview returns 24 hourly slots and sanitized config.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/camera/overview?date=2026-12-21", nil)
	req.Header.Set("Authorization", "Bearer test-tok")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for camera/overview, got %d: %s", rec.Code, rec.Body.String())
	}
	var ov camera.OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if len(ov.Slots) != 24 {
		t.Fatalf("expected 24 slots, got %d", len(ov.Slots))
	}
	if !ov.Config.IR.AutoEnabled || ov.Config.IR.Mode != "auto" {
		t.Fatalf("expected auto IR enabled by default, got %+v", ov.Config.IR)
	}

	// 4. POST /api/v1/camera/control updates schedule & IR config without hardware call.
	body := bytes.NewBufferString(`{"hourly_enabled":false,"ir_mode":"always_off","night_start_hour":20,"night_end_hour":6}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/camera/control", body)
	req.Header.Set("Authorization", "Bearer test-tok")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for camera/control, got %d: %s", rec.Code, rec.Body.String())
	}
	var ctrlResp struct {
		OK     bool                `json:"ok"`
		Config camera.PublicConfig `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ctrlResp); err != nil {
		t.Fatalf("decode control response: %v", err)
	}
	if !ctrlResp.OK || ctrlResp.Config.Schedule.HourlyEnabled || ctrlResp.Config.IR.Mode != "always_off" || ctrlResp.Config.IR.NightStartHour != 20 {
		t.Fatalf("unexpected control config: %+v", ctrlResp.Config)
	}

	// 5. POST /api/v1/camera/push stores snapshot + battery telemetry.
	jpegStub := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 128)...)
	jpegStub = append(jpegStub, 0xFF, 0xD9)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/camera/push", bytes.NewReader(jpegStub))
	req.Header.Set("Authorization", "Bearer test-tok")
	req.Header.Set("X-Camera-Device", "cam-bk7252nl-01")
	req.Header.Set("X-Camera-FW", "0.6.0")
	req.Header.Set("X-Camera-Battery-MV", "2740")
	req.Header.Set("X-Camera-Charging", "0")
	req.Header.Set("X-Camera-Safe-Mode", "0")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for camera/push, got %d: %s", rec.Code, rec.Body.String())
	}
	var pushResp struct {
		OK      bool   `json:"ok"`
		AssetID string `json:"asset_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pushResp); err != nil {
		t.Fatalf("decode push response: %v", err)
	}
	if !pushResp.OK || pushResp.AssetID == "" {
		t.Fatalf("unexpected push response: %+v", pushResp)
	}
}
