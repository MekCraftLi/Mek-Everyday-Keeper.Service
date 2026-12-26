package sqlite

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

func TestOpenWALAndSchemaIdempotency(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "keeper.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	var mode string
	if err := db.Read().QueryRow(`PRAGMA journal_mode;`).Scan(&mode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("expected WAL journal_mode, got %q", mode)
	}

	if err := db.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Re-open to verify migrations are idempotent.
	db2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open failed: %v", err)
	}
	defer db2.Close()

	counts, err := db2.GetStatusCounts(context.Background())
	if err != nil {
		t.Fatalf("GetStatusCounts failed: %v", err)
	}
	if counts.WindowEvents != 0 || counts.Assets != 0 {
		t.Fatalf("expected empty counts, got %+v", counts)
	}
}

func TestIngestIdempotencyAndMetricsRange(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "keeper.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	pct := 85
	ev := model.WindowEvent{
		ID:          "01JTESTEVENT00000000000001",
		DeviceID:    "win-main",
		StartAt:     1700000000000,
		EndAt:       1700000060000,
		DurationMs:  60000,
		ProcessName: "Code.exe",
		WindowTitle: "architecture.md - Visual Studio Code",
		Document:    "mek-everyday-keeper/architecture.md",
		ActivityPct: &pct,
		AutoTags:    []string{"dev", "project:keeper"},
	}
	sess := model.Session{
		ID:      "01JTESTSESS000000000000001",
		Project: "everyday-keeper",
		Title:   "Build Phase 1",
		Tags:    []string{"go", "sqlite"},
		StartAt: 1700000000000,
		Source:  "cli",
	}
	dev := &model.Device{ID: "win-main", Name: "Mek-Host", OS: "windows", LastSeenAt: 1700000060000}

	// Submit identical batch 3 times; only first should insert.
	for i := 0; i < 3; i++ {
		ae, as, err := db.IngestEvents(ctx, dev, []model.WindowEvent{ev}, []model.Session{sess})
		if err != nil {
			t.Fatalf("IngestEvents run %d failed: %v", i, err)
		}
		if i == 0 && (ae != 1 || as != 1) {
			t.Fatalf("first ingest expected 1/1, got %d/%d", ae, as)
		}
		if i > 0 && (ae != 0 || as != 0) {
			t.Fatalf("duplicate ingest run %d expected 0/0, got %d/%d", i, ae, as)
		}
	}

	// Metrics WITHOUT ROWID range query.
	samples := []model.MetricSample{
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: 1000, Value: 12.5},
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: 2000, Value: 25.0},
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: 3000, Value: 40.0},
		{DeviceID: "win-main", Metric: "net.rx_bps", TS: 2000, Value: 102400},
	}
	n, err := db.IngestMetrics(ctx, samples)
	if err != nil || n != 4 {
		t.Fatalf("IngestMetrics expected 4, got %d, err=%v", n, err)
	}
	// Duplicate metrics ignored.
	n2, err := db.IngestMetrics(ctx, samples)
	if err != nil || n2 != 0 {
		t.Fatalf("duplicate IngestMetrics expected 0, got %d, err=%v", n2, err)
	}

	got, err := db.QueryMetricSamplesRange(ctx, "win-main", "cpu.usage_pct", 1500, 3500)
	if err != nil {
		t.Fatalf("QueryMetricSamplesRange: %v", err)
	}
	if len(got) != 2 || got[0].TS != 2000 || got[1].TS != 3000 {
		t.Fatalf("unexpected metric range result: %+v", got)
	}

	// Entities incremental hash upsert.
	ent := model.Entity{
		ID:          "01JENT00000000000000000001",
		Kind:        "contact",
		DeviceID:    "android-1",
		ExternalKey: "contact-42",
		DataHash:    "hash-v1",
		DataJSON:    json.RawMessage(`{"name":"Alice"}`),
		UpdatedAt:   1000,
	}
	u1, err := db.IngestEntities(ctx, []model.Entity{ent})
	if err != nil || u1 != 1 {
		t.Fatalf("first IngestEntities expected 1, got %d, err=%v", u1, err)
	}
	// Same hash should be a no-op.
	u2, err := db.IngestEntities(ctx, []model.Entity{ent})
	if err != nil || u2 != 0 {
		t.Fatalf("unchanged hash IngestEntities expected 0, got %d, err=%v", u2, err)
	}
	// New hash updates row.
	ent.DataHash = "hash-v2"
	ent.DataJSON = json.RawMessage(`{"name":"Alice B"}`)
	ent.UpdatedAt = 2000
	u3, err := db.IngestEntities(ctx, []model.Entity{ent})
	if err != nil || u3 != 1 {
		t.Fatalf("changed hash IngestEntities expected 1, got %d, err=%v", u3, err)
	}
}

func TestConcurrentWritesNoBusyError(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "concurrent.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	const workers = 20
	const perWorker = 10
	var wg sync.WaitGroup
	errCh := make(chan error, workers*2)

	for w := 0; w < workers; w++ {
		wg.Add(2)
		go func(workerID int) {
			defer wg.Done()
			events := make([]model.WindowEvent, 0, perWorker)
			for i := 0; i < perWorker; i++ {
				events = append(events, model.WindowEvent{
					ID:          fmt.Sprintf("01JCONC%02d%04d", workerID, i),
					DeviceID:    "win-main",
					StartAt:     1700000000000 + int64(workerID*10000+i*100),
					EndAt:       1700000000000 + int64(workerID*10000+i*100+50),
					DurationMs:  50,
					ProcessName: "Code.exe",
				})
			}
			if _, _, err := db.IngestEvents(context.Background(), nil, events, nil); err != nil {
				errCh <- err
			}
		}(w)

		go func(workerID int) {
			defer wg.Done()
			samples := make([]model.MetricSample, 0, perWorker)
			for i := 0; i < perWorker; i++ {
				samples = append(samples, model.MetricSample{
					DeviceID: "win-main",
					Metric:   "cpu.usage_pct",
					TS:       1700000000000 + int64(workerID*10000+i*100),
					Value:    float64(i),
				})
			}
			if _, err := db.IngestMetrics(context.Background(), samples); err != nil {
				errCh <- err
			}
		}(w)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent write error: %v", err)
	}

	counts, err := db.GetStatusCounts(context.Background())
	if err != nil {
		t.Fatalf("GetStatusCounts: %v", err)
	}
	if counts.WindowEvents != workers*perWorker || counts.MetricSamples != workers*perWorker {
		t.Fatalf("unexpected counts after concurrent writes: %+v", counts)
	}
}

func TestMangaSchemaAndPerfIndexesPresent(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "manga_schema.db")
	db, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	expectedTables := []string{
		"manga_categories",
		"manga_items",
		"manga_item_categories",
		"manga_chapters",
		"manga_reading_sessions",
	}
	for _, tbl := range expectedTables {
		var name string
		if err := db.Read().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&name); err != nil {
			t.Fatalf("expected table %s to exist: %v", tbl, err)
		}
		var count int
		if err := db.Read().QueryRow(`SELECT COUNT(1) FROM ` + tbl).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", tbl, err)
		}
		if count != 0 {
			t.Fatalf("expected empty table %s, got %d rows", tbl, count)
		}
	}

	expectedIndexes := []string{
		"idx_sessions_end_start",
		"idx_window_events_end_start",
		"idx_window_events_dev_end_start",
		"idx_metric_samples_metric_ts",
	}
	for _, idx := range expectedIndexes {
		var name string
		if err := db.Read().QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name=?`, idx).Scan(&name); err != nil {
			t.Fatalf("expected index %s to exist: %v", idx, err)
		}
	}
}

func TestQueryAssetsLargeLimitAndChronological(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "assets_limit.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	const total = 520
	for i := 0; i < total; i++ {
		if _, err := db.InsertAsset(ctx, model.Asset{
			ID:         fmt.Sprintf("01JASSET%04d", i),
			Kind:       "camera_snapshot",
			DeviceID:   "cam-1",
			SHA256:     fmt.Sprintf("sha-%04d", i),
			MimeType:   "image/jpeg",
			SizeBytes:  1024,
			FilePath:   fmt.Sprintf("2026/12/25/a_%04d.jpg", i),
			CapturedAt: int64(1700000000000 + i*1000),
		}); err != nil {
			t.Fatalf("InsertAsset %d: %v", i, err)
		}
	}

	// Limits above 500 must not silently fall back to 20.
	got2000, err := db.QueryAssets(ctx, "camera_snapshot", "", "cam-1", 1700000000000, 1700001000000, 2000, false)
	if err != nil {
		t.Fatalf("QueryAssets(2000): %v", err)
	}
	if len(got2000) != total {
		t.Fatalf("QueryAssets(2000) len = %d, want %d", len(got2000), total)
	}

	gotAll, err := db.QueryAssetsAllChronological(ctx, "camera_snapshot", "", "cam-1", 1700000000000, 1700001000000, false)
	if err != nil {
		t.Fatalf("QueryAssetsAllChronological: %v", err)
	}
	if len(gotAll) != total {
		t.Fatalf("QueryAssetsAllChronological len = %d, want %d", len(gotAll), total)
	}
	if gotAll[0].CapturedAt != 1700000000000 || gotAll[total-1].CapturedAt != int64(1700000000000+(total-1)*1000) {
		t.Fatalf("unexpected chronological order: first=%d last=%d", gotAll[0].CapturedAt, gotAll[total-1].CapturedAt)
	}
}
