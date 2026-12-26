package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/rules"
)

func makeTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestPhase2QueryJournalRulesSessionsAndAssets(t *testing.T) {
	srv, _, _, token := setupTestServer(t)
	eng, err := rules.NewEngine([]rules.Rule{
		{
			Name:             "keeper-dev",
			Process:          "Code.exe",
			DocumentContains: "everyday-keeper",
			Project:          "everyday-keeper",
			Tags:             []string{"dev", "go"},
		},
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	srv.SetRuleEngine(eng)
	h := srv.Handler()

	doReq := func(method, target string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, target, rdr)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Seed events + metrics + real JPEG asset.
	base := int64(1700000000000)
	rec := doReq(http.MethodPost, "/api/v1/ingest/events", ingestEventsRequest{
		WindowEvents: []model.WindowEvent{
			{ID: "01JE1", DeviceID: "win-main", StartAt: base, EndAt: base + 30000, DurationMs: 30000, ProcessName: "Code.exe", Document: "mek-everyday-keeper/main.go"},
			{ID: "01JE2", DeviceID: "win-main", StartAt: base + 35000, EndAt: base + 65000, DurationMs: 30000, ProcessName: "Code.exe", Document: "mek-everyday-keeper/main.go"},
			{ID: "01JE3", DeviceID: "win-main", StartAt: base + 70000, EndAt: base + 130000, DurationMs: 60000, ProcessName: "chrome.exe", Domain: "github.com"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed events: %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(http.MethodPost, "/api/v1/ingest/metrics", ingestMetricsRequest{
		DeviceID: "win-main",
		Samples: []model.MetricSample{
			{Metric: "cpu.usage_pct", TS: base + 1000, Value: 10},
			{Metric: "cpu.usage_pct", TS: base + 20000, Value: 30},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("seed metrics: %d", rec.Code)
	}

	jpg := makeTestJPEG(t, 800, 600)
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/ingest/assets/01JSHOT001", bytes.NewReader(jpg))
	putReq.Header.Set("Authorization", "Bearer "+token)
	putReq.Header.Set("Content-Type", "image/jpeg")
	putReq.Header.Set("X-Device-Id", "win-main")
	putReq.Header.Set("X-Asset-Kind", "screenshot")
	putReq.Header.Set("X-Captured-At", "1700000050000")
	putRec := httptest.NewRecorder()
	h.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("put jpeg: %d %s", putRec.Code, putRec.Body.String())
	}

	// 2. Apply AutoTagging rules (dry-run then real).
	rec = doReq(http.MethodPost, "/api/v1/rules/apply", applyRulesRequest{From: base, To: base + 200000, DryRun: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("rules dry-run: %d %s", rec.Code, rec.Body.String())
	}
	var ruleResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &ruleResp)
	if ruleResp["matched"] != float64(2) || ruleResp["updated"] != float64(0) {
		t.Fatalf("unexpected dry-run result: %+v", ruleResp)
	}

	rec = doReq(http.MethodPost, "/api/v1/rules/apply", applyRulesRequest{From: base, To: base + 200000, DryRun: false})
	_ = json.Unmarshal(rec.Body.Bytes(), &ruleResp)
	if ruleResp["updated"] != float64(2) {
		t.Fatalf("expected 2 updated events, got %+v", ruleResp)
	}

	// 3. Query timeline (should merge 01JE1 + 01JE2 and carry auto_tags).
	rec = doReq(http.MethodGet, "/api/v1/query/timeline?from=1700000000000&to=1700000200000&merge_gap_sec=60&min_duration_sec=5", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("timeline: %d %s", rec.Code, rec.Body.String())
	}
	var tlResp struct {
		BlockCount int `json:"block_count"`
		Blocks     []struct {
			ProcessName string   `json:"process_name"`
			DurationMs  int64    `json:"duration_ms"`
			AutoTags    []string `json:"auto_tags"`
		} `json:"blocks"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tlResp)
	if tlResp.BlockCount != 2 || tlResp.Blocks[0].DurationMs != 60000 || len(tlResp.Blocks[0].AutoTags) < 2 {
		t.Fatalf("unexpected timeline: %+v", tlResp)
	}

	// 3b. Boundary query should clamp overlapping events instead of leaking adjacent time.
	rec = doReq(http.MethodGet, "/api/v1/query/timeline?from=1700000010000&to=1700000050000&merge_gap_sec=60&min_duration_sec=1", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("boundary timeline: %d %s", rec.Code, rec.Body.String())
	}
	var boundaryResp struct {
		BlockCount int `json:"block_count"`
		Blocks     []struct {
			StartAt    int64 `json:"start_at"`
			EndAt      int64 `json:"end_at"`
			DurationMs int64 `json:"duration_ms"`
		} `json:"blocks"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &boundaryResp)
	if boundaryResp.BlockCount != 1 {
		t.Fatalf("expected 1 clamped block, got %+v", boundaryResp)
	}
	if b := boundaryResp.Blocks[0]; b.StartAt != 1700000010000 || b.EndAt != 1700000050000 || b.DurationMs != 35000 {
		t.Fatalf("unexpected clamped block: %+v", b)
	}

	// 4. Query summary by domain.
	rec = doReq(http.MethodGet, "/api/v1/query/summary?from=1700000000000&to=1700000200000&group_by=domain", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("summary: %d %s", rec.Code, rec.Body.String())
	}

	// 5. Query metrics bucketed.
	rec = doReq(http.MethodGet, "/api/v1/query/metrics?metric=cpu.usage_pct&from=1700000000000&to=1700000200000&step=60s", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: %d %s", rec.Code, rec.Body.String())
	}

	// 6. Annotate screenshot & query assets with annotations + download thumbnail.
	rec = doReq(http.MethodPost, "/api/v1/annotations", model.Annotation{
		TargetType: "asset",
		TargetID:   "01JSHOT001",
		Kind:       "ocr",
		Content:    "func main()",
		CreatedBy:  "agent",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("annotate: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(http.MethodGet, "/api/v1/query/assets?from=1700000000000&to=1700000200000&with_annotations=true", nil)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("func main()")) {
		t.Fatalf("query assets with annotations failed: %d %s", rec.Code, rec.Body.String())
	}

	// On-demand thumbnail should return smaller JPEG than 800x600 original.
	thumbRec := doReq(http.MethodGet, "/api/v1/assets/01JSHOT001?thumb=1", nil)
	if thumbRec.Code != http.StatusOK || thumbRec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb fetch failed: %d ct=%s", thumbRec.Code, thumbRec.Header().Get("Content-Type"))
	}
	decodedThumb, err := jpeg.Decode(bytes.NewReader(thumbRec.Body.Bytes()))
	if err != nil || decodedThumb.Bounds().Dx() != 360 {
		t.Fatalf("expected 360px wide thumb, got err=%v bounds=%v", err, decodedThumb.Bounds())
	}

	// 7. Create journal referencing asset -> verify bidirectional entity_links.
	rec = doReq(http.MethodPost, "/api/v1/journal", createJournalRequest{
		ID:         "01JJRN001",
		Title:      "Phase 2 Done",
		BodyMD:     "Checked screenshot keeper://asset/01JSHOT001 while coding in keeper://app/Code.exe",
		OccurredAt: base + 100000,
		Tags:       []string{"milestone"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create journal: %d %s", rec.Code, rec.Body.String())
	}

	linkRec := doReq(http.MethodGet, "/api/v1/query/links?target_type=asset&target_id=01JSHOT001", nil)
	if linkRec.Code != http.StatusOK || !bytes.Contains(linkRec.Body.Bytes(), []byte("01JJRN001")) {
		t.Fatalf("reverse link lookup failed: %d %s", linkRec.Code, linkRec.Body.String())
	}

	// 7b. Update journal, query with search filter, then delete.
	updRec := doReq(http.MethodPut, "/api/v1/journal/01JJRN001", createJournalRequest{
		Title:      "Phase 2 Updated",
		BodyMD:     "Updated note with keeper://app/Code.exe",
		OccurredAt: base + 100000,
		Tags:       []string{"milestone", "edited"},
	})
	if updRec.Code != http.StatusOK || !bytes.Contains(updRec.Body.Bytes(), []byte("Phase 2 Updated")) {
		t.Fatalf("update journal failed: %d %s", updRec.Code, updRec.Body.String())
	}
	searchRec := doReq(http.MethodGet, "/api/v1/journal?from=1700000000000&to=1700001000000&q=Updated", nil)
	if searchRec.Code != http.StatusOK || !bytes.Contains(searchRec.Body.Bytes(), []byte("01JJRN001")) {
		t.Fatalf("search journal failed: %d %s", searchRec.Code, searchRec.Body.String())
	}
	delRec := doReq(http.MethodDelete, "/api/v1/journal/01JJRN001", nil)
	if delRec.Code != http.StatusOK || !bytes.Contains(delRec.Body.Bytes(), []byte(`"deleted":true`)) {
		t.Fatalf("delete journal failed: %d %s", delRec.Code, delRec.Body.String())
	}
	// Re-create so overview count remains consistent.
	_ = doReq(http.MethodPost, "/api/v1/journal", createJournalRequest{
		ID:         "01JJRN002",
		Title:      "Phase 2 Final",
		BodyMD:     "Restored note",
		OccurredAt: base + 100000,
		Tags:       []string{"milestone"},
	})

	// 8. Sessions start -> stop -> backfill.
	if r := doReq(http.MethodPost, "/api/v1/sessions/start", model.Session{Title: "Deep Work", Project: "keeper"}); r.Code != http.StatusOK {
		t.Fatalf("session start: %d %s", r.Code, r.Body.String())
	}
	if r := doReq(http.MethodPost, "/api/v1/sessions/stop", map[string]string{"note": "done"}); r.Code != http.StatusOK {
		t.Fatalf("session stop: %d %s", r.Code, r.Body.String())
	}
	endBackfill := base + 900000
	if r := doReq(http.MethodPost, "/api/v1/sessions/backfill", model.Session{Title: "Offline Sync Meeting", StartAt: base, EndAt: &endBackfill}); r.Code != http.StatusOK {
		t.Fatalf("session backfill: %d %s", r.Code, r.Body.String())
	}

	// 9. Overview & Sessions list endpoints.
	ovRec := doReq(http.MethodGet, "/api/v1/query/overview?from=1700000000000&to=1700001000000", nil)
	if ovRec.Code != http.StatusOK || !bytes.Contains(ovRec.Body.Bytes(), []byte(`"active_ms":120000`)) {
		t.Fatalf("overview failed: %d %s", ovRec.Code, ovRec.Body.String())
	}
	sessRec := doReq(http.MethodGet, "/api/v1/sessions?from=1700000000000&to=1700001000000", nil)
	if sessRec.Code != http.StatusOK || !bytes.Contains(sessRec.Body.Bytes(), []byte("Offline Sync Meeting")) {
		t.Fatalf("sessions list failed: %d %s", sessRec.Code, sessRec.Body.String())
	}
}
