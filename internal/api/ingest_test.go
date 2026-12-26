package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

func setupTestServer(t *testing.T) (*Server, *sqlite.DB, *assets.Store, string) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Server.AuthToken = "test-secret-token"
	cfg.Storage.DataDir = dir
	cfg.Storage.DBPath = filepath.Join(dir, "keeper.db")
	cfg.Storage.AssetsDir = filepath.Join(dir, "assets")

	db, err := sqlite.Open(cfg.Storage.DBPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	store, err := assets.NewStore(cfg.Storage.AssetsDir)
	if err != nil {
		t.Fatalf("new asset store: %v", err)
	}

	return NewServer(cfg, db, store), db, store, cfg.Server.AuthToken
}

func TestAuthMiddleware(t *testing.T) {
	srv, _, _, token := setupTestServer(t)
	h := srv.Handler()

	// Missing token -> 401.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Wrong token -> 401.
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req2.Header.Set("Authorization", "Bearer wrong-token")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", rec2.Code)
	}

	// Root Web UI shell & static assets are accessible without Bearer auth (API calls remain protected).
	webReq := httptest.NewRequest(http.MethodGet, "/", nil)
	webRec := httptest.NewRecorder()
	h.ServeHTTP(webRec, webReq)
	if webRec.Code != http.StatusOK || !bytes.Contains(webRec.Body.Bytes(), []byte("Everyday Keeper")) {
		t.Fatalf("expected 200 Web UI HTML on /, got %d", webRec.Code)
	}
	for _, assetPath := range []string{"/css/tokens.css", "/css/components.css", "/js/main.js", "/vendor/echarts.min.js"} {
		r := httptest.NewRequest(http.MethodGet, assetPath, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("expected 200 on %s, got %d", assetPath, rec.Code)
		}
	}

	// Valid token -> 200.
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	req3.Header.Set("Authorization", "Bearer "+token)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid token, got %d: %s", rec3.Code, rec3.Body.String())
	}
}

func TestIngestGzipEventsMetricsEntitiesAndCASAssets(t *testing.T) {
	srv, _, store, token := setupTestServer(t)
	h := srv.Handler()

	// 1. Gzip-compressed POST /api/v1/ingest/events (twice to verify idempotency).
	payloadObj := ingestEventsRequest{
		Device: &model.Device{ID: "win-main", Name: "Mek-Host", OS: "windows", LastSeenAt: 1700000060000},
		WindowEvents: []model.WindowEvent{
			{
				ID:          "01JEV000000000000000000001",
				DeviceID:    "win-main",
				StartAt:     1700000000000,
				EndAt:       1700000060000,
				DurationMs:  60000,
				ProcessName: "chrome.exe",
				Domain:      "github.com",
			},
		},
		Sessions: []model.Session{
			{
				ID:      "01JSESS0000000000000000001",
				Title:   "Refactor",
				StartAt: 1700000000000,
				Source:  "cli",
			},
		},
	}
	rawJSON, _ := json.Marshal(payloadObj)
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(rawJSON)
	_ = gzw.Close()

	for attempt := 0; attempt < 2; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", bytes.NewReader(gzBuf.Bytes()))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Encoding", "gzip")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("ingest events attempt %d failed: %d %s", attempt, rec.Code, rec.Body.String())
		}
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		wantAccepted := float64(1)
		if attempt > 0 {
			wantAccepted = 0
		}
		if resp["accepted_events"] != wantAccepted || resp["accepted_sessions"] != wantAccepted {
			t.Fatalf("attempt %d unexpected accepted counts: %+v", attempt, resp)
		}
	}

	// 2. POST /api/v1/ingest/metrics.
	metricBody, _ := json.Marshal(ingestMetricsRequest{
		DeviceID: "win-main",
		Samples: []model.MetricSample{
			{Metric: "cpu.usage_pct", TS: 1700000010000, Value: 18.2},
			{Metric: "net.rx_bps", TS: 1700000010000, Value: 204800},
		},
	})
	mReq := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/metrics", bytes.NewReader(metricBody))
	mReq.Header.Set("Authorization", "Bearer "+token)
	mRec := httptest.NewRecorder()
	h.ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusOK {
		t.Fatalf("ingest metrics failed: %d %s", mRec.Code, mRec.Body.String())
	}

	// 3. HEAD + PUT /api/v1/ingest/assets/{id} + Zero-body CAS instant dedup.
	imgBytes := []byte("RIFFxxxxWEBPVP8L-dummy-lossless-webp-bytes")
	sum := sha256.Sum256(imgBytes)
	shaHex := hex.EncodeToString(sum[:])

	// HEAD before upload -> 404.
	headReq1 := httptest.NewRequest(http.MethodHead, "/api/v1/ingest/assets?sha256="+shaHex, nil)
	headReq1.Header.Set("Authorization", "Bearer "+token)
	headRec1 := httptest.NewRecorder()
	h.ServeHTTP(headRec1, headReq1)
	if headRec1.Code != http.StatusNotFound {
		t.Fatalf("expected 404 before upload, got %d", headRec1.Code)
	}

	// PUT first asset -> stores physical file.
	putReq1 := httptest.NewRequest(http.MethodPut, "/api/v1/ingest/assets/01JAST00000000000000000001", bytes.NewReader(imgBytes))
	putReq1.Header.Set("Authorization", "Bearer "+token)
	putReq1.Header.Set("Content-Type", "image/webp")
	putReq1.Header.Set("X-Device-Id", "win-main")
	putReq1.Header.Set("X-Asset-Kind", "screenshot")
	putReq1.Header.Set("X-Captured-At", "1700000060000")
	putReq1.Header.Set("X-Sha256", shaHex)
	putRec1 := httptest.NewRecorder()
	h.ServeHTTP(putRec1, putReq1)
	if putRec1.Code != http.StatusOK {
		t.Fatalf("put asset 1 failed: %d %s", putRec1.Code, putRec1.Body.String())
	}
	var putResp1 map[string]any
	_ = json.Unmarshal(putRec1.Body.Bytes(), &putResp1)
	if putResp1["deduplicated"] != false || putResp1["created"] != true {
		t.Fatalf("unexpected putResp1: %+v", putResp1)
	}

	// HEAD after upload -> 200.
	headReq2 := httptest.NewRequest(http.MethodHead, "/api/v1/ingest/assets?sha256="+shaHex, nil)
	headReq2.Header.Set("Authorization", "Bearer "+token)
	headRec2 := httptest.NewRecorder()
	h.ServeHTTP(headRec2, headReq2)
	if headRec2.Code != http.StatusOK || headRec2.Header().Get("X-Asset-Exists") != "true" {
		t.Fatalf("expected 200 with X-Asset-Exists=true, got %d", headRec2.Code)
	}

	// PUT second asset with different ULID and zero-byte instant dedup.
	putReq2 := httptest.NewRequest(http.MethodPut, "/api/v1/ingest/assets/01JAST00000000000000000002", nil)
	putReq2.Header.Set("Authorization", "Bearer "+token)
	putReq2.Header.Set("Content-Type", "image/webp")
	putReq2.Header.Set("X-Device-Id", "win-main")
	putReq2.Header.Set("X-Asset-Kind", "screenshot")
	putReq2.Header.Set("X-Captured-At", "1700000120000")
	putReq2.Header.Set("X-Sha256", shaHex)
	putReq2.Header.Set("X-Instant-Dedup", "true")
	putRec2 := httptest.NewRecorder()
	h.ServeHTTP(putRec2, putReq2)
	if putRec2.Code != http.StatusOK {
		t.Fatalf("put asset 2 instant dedup failed: %d %s", putRec2.Code, putRec2.Body.String())
	}
	var putResp2 map[string]any
	_ = json.Unmarshal(putRec2.Body.Bytes(), &putResp2)
	if putResp2["deduplicated"] != true || putResp2["file_path"] != putResp1["file_path"] {
		t.Fatalf("expected instant dedup to reuse %v, got %+v", putResp1["file_path"], putResp2)
	}

	// Verify only 1 physical file exists under assets root (excluding .tmp).
	var physicalFiles int
	_ = filepath.WalkDir(store.RootDir(), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			physicalFiles++
		}
		return nil
	})
	if physicalFiles != 1 {
		t.Fatalf("expected 1 physical file via CAS dedup, found %d", physicalFiles)
	}

	// 4. POST /api/v1/ingest/entities.
	entBody, _ := json.Marshal(ingestEntitiesRequest{
		DeviceID: "android-1",
		Entities: []model.Entity{
			{
				ID:          "01JENT00000000000000000001",
				Kind:        "contact",
				ExternalKey: "c-1",
				DataHash:    "h1",
				DataJSON:    json.RawMessage(`{"name":"Bob"}`),
			},
		},
	})
	eReq := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/entities", bytes.NewReader(entBody))
	eReq.Header.Set("Authorization", "Bearer "+token)
	eRec := httptest.NewRecorder()
	h.ServeHTTP(eRec, eReq)
	if eRec.Code != http.StatusOK {
		t.Fatalf("ingest entities failed: %d %s", eRec.Code, eRec.Body.String())
	}

	// 5. Verify final /api/v1/status counts.
	stReq := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	stReq.Header.Set("Authorization", "Bearer "+token)
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, stReq)
	if stRec.Code != http.StatusOK {
		t.Fatalf("status failed: %d %s", stRec.Code, stRec.Body.String())
	}
	var stResp struct {
		Counts model.StatusCounts `json:"counts"`
	}
	_ = json.Unmarshal(stRec.Body.Bytes(), &stResp)
	if stResp.Counts.Devices != 1 || stResp.Counts.WindowEvents != 1 || stResp.Counts.Sessions != 1 ||
		stResp.Counts.MetricSamples != 2 || stResp.Counts.Assets != 2 || stResp.Counts.Entities != 1 {
		t.Fatalf("unexpected final status counts: %+v", stResp.Counts)
	}
}
