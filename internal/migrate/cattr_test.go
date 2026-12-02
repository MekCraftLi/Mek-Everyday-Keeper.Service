package migrate

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestMigrateCattrDumpLosslessWithTZAndCASDedup(t *testing.T) {
	dir := t.TempDir()
	dumpPath := filepath.Join(dir, "cattr.sql")
	scrDir := filepath.Join(dir, "screenshots")
	if err := os.MkdirAll(filepath.Join(scrDir, "thumbs"), 0o755); err != nil {
		t.Fatalf("mkdir screenshots: %v", err)
	}

	// Simulate Cattr MySQL dump:
	// - time_intervals stored in Asia/Shanghai (UTC+8)
	// - tracked_applications stored in UTC (different TZ, matching Cattr's real quirk!)
	// - interval 102 is soft-deleted and must be skipped
	dumpSQL := `
INSERT INTO ` + "`projects`" + ` (` + "`id`,`name`,`deleted_at`" + `) VALUES (1,'Everyday Keeper',NULL),(2,'Deleted Proj','2026-01-01 00:00:00');
INSERT INTO ` + "`tasks`" + ` (` + "`id`,`project_id`,`task_name`,`deleted_at`" + `) VALUES (10,1,'Refactor Collector',NULL);
INSERT INTO ` + "`time_intervals`" + ` (` + "`id`,`task_id`,`user_id`,`start_at`,`end_at`,`is_manual`,`activity_fill`,`deleted_at`" + `) VALUES (101,10,1,'2026-11-01 10:00:00','2026-11-01 10:10:00',0,88,NULL),(102,10,1,'2026-11-01 10:10:00','2026-11-01 10:20:00',0,50,'2026-11-01 11:00:00'),(103,10,1,'2026-11-01 10:20:00','2026-11-01 10:30:00',1,NULL,NULL);
INSERT INTO ` + "`tracked_applications`" + ` (` + "`id`,`title`,`executable`,`time_interval_id`,`user_id`,`created_at`,`deleted_at`" + `) VALUES (501,'main.go - VS Code','C:\\Users\\jiaha\\Code.exe',101,1,'2026-11-01 02:00:00',NULL),(502,'GitHub - Chrome','C:\\Program Files\\Chrome\\chrome.exe',101,1,'2026-11-01 02:06:00',NULL);
`
	if err := os.WriteFile(dumpPath, []byte(dumpSQL), 0o644); err != nil {
		t.Fatalf("write dump: %v", err)
	}

	// Place identical screenshot bytes for intervals 101 and 103 to verify CAS deduplication + thumb skip.
	sameJPG := []byte("\xff\xd8\xff\xe0dummy-jpeg-bytes-native-resolution")
	_ = os.WriteFile(filepath.Join(scrDir, sha256String("101")+".jpg"), sameJPG, 0o644)
	_ = os.WriteFile(filepath.Join(scrDir, sha256String("103")+".jpg"), sameJPG, 0o644)
	_ = os.WriteFile(filepath.Join(scrDir, "thumbs", sha256String("101")+".jpg"), []byte("thumb"), 0o644)

	// 1. Dry-run verification.
	dryReport, err := MigrateCattrDump(context.Background(), nil, nil, Options{
		DumpPath:       dumpPath,
		ScreenshotsDir: scrDir,
		CoreTZ:         "Asia/Shanghai",
		AppTZ:          "UTC",
		DryRun:         true,
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if dryReport.IntervalsActive != 2 || dryReport.IntervalsSoftDeleted != 1 {
		t.Fatalf("unexpected interval counts: %+v", dryReport)
	}
	if dryReport.TotalDurationMs != 20*60*1000 {
		t.Fatalf("expected 20m total duration (1200000ms), got %d", dryReport.TotalDurationMs)
	}
	if dryReport.WindowEventsBuilt != 2 || dryReport.ScreenshotsFound != 2 || dryReport.ScreenshotsDeduped != 1 {
		t.Fatalf("unexpected dry-run details: %+v", dryReport)
	}

	// 2. Full migration into real SQLite + CAS store.
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	store, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	report, err := MigrateCattrDump(context.Background(), db, store, Options{
		DumpPath:       dumpPath,
		ScreenshotsDir: scrDir,
		DeviceID:       "win-cattr",
		CoreTZ:         "Asia/Shanghai",
		AppTZ:          "UTC",
		DryRun:         false,
	})
	if err != nil {
		t.Fatalf("full migration failed: %v", err)
	}
	if report.SessionsImported != 2 || report.WindowEventsImported != 2 || report.ScreenshotsImported != 2 || report.ScreenshotsDeduped != 1 {
		t.Fatalf("unexpected migration report: %+v", report)
	}

	// Verify timezone alignment: Asia/Shanghai 10:00 == UTC 02:00.
	utcStart := time.Date(2026, 11, 1, 2, 0, 0, 0, time.UTC).UnixMilli()
	utcEnd := time.Date(2026, 11, 1, 2, 10, 0, 0, time.UTC).UnixMilli()
	evs, err := db.QueryWindowEventsRange(context.Background(), utcStart, utcEnd, "win-cattr")
	if err != nil || len(evs) != 2 {
		t.Fatalf("expected 2 reconstructed window events in UTC 02:00-02:10, got %d err=%v", len(evs), err)
	}
	if evs[0].ProcessName != "Code.exe" || evs[0].DurationMs != 6*60*1000 {
		t.Fatalf("unexpected reconstructed event 0: %+v", evs[0])
	}
	if evs[1].ProcessName != "chrome.exe" || evs[1].DurationMs != 4*60*1000 {
		t.Fatalf("unexpected reconstructed event 1: %+v", evs[1])
	}
}
