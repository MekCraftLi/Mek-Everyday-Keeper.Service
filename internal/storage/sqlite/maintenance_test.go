package sqlite

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

func TestMaintenanceRollupPruneAndQueryFallback(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "maint.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	old100d := now.Add(-100 * 24 * time.Hour).Truncate(time.Hour).UnixMilli()
	old20d := now.Add(-20 * 24 * time.Hour).Truncate(5 * time.Minute).UnixMilli()
	recent1d := now.Add(-24 * time.Hour).Truncate(time.Minute).UnixMilli()

	samples := []model.MetricSample{
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: old100d + 10_000, Value: 10},
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: old100d + 40_000, Value: 30},
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: old20d + 10_000, Value: 20},
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: old20d + 70_000, Value: 40},
		{DeviceID: "win-main", Metric: "cpu.usage_pct", TS: recent1d + 10_000, Value: 50},
	}
	if _, err := db.IngestMetrics(ctx, samples); err != nil {
		t.Fatalf("IngestMetrics: %v", err)
	}

	// Insert two old energy AC samples; latest row must keep raw_json even if older than 7d.
	oldEnergyTS := now.Add(-10 * 24 * time.Hour).Unix()
	if _, err := db.Write().ExecContext(ctx, `
		INSERT INTO energy_ac_samples(sampled_at, ts, ok, raw_json) VALUES
			('2026-12-17T00:00:00Z', ?, 1, '{"k":1}'),
			('2026-12-17T00:01:00Z', ?, 1, '{"k":2}')
	`, oldEnergyTS, oldEnergyTS+60); err != nil {
		t.Fatalf("insert energy samples: %v", err)
	}

	rep, err := db.RunMaintenanceAt(ctx, DefaultMaintenancePolicy(), now)
	if err != nil {
		t.Fatalf("RunMaintenanceAt: %v", err)
	}
	if rep.RawMetricsPruned != 4 || rep.Rollup1hInserted == 0 || rep.Rollup5mPruned == 0 || rep.AcRawTrimmed != 1 {
		t.Fatalf("unexpected maintenance report: %+v", rep)
	}

	// Verify latest energy raw_json preserved.
	var nonNullRaw int
	if err := db.Read().QueryRowContext(ctx, `SELECT COUNT(1) FROM energy_ac_samples WHERE raw_json IS NOT NULL`).Scan(&nonNullRaw); err != nil {
		t.Fatalf("check raw_json: %v", err)
	}
	if nonNullRaw != 1 {
		t.Fatalf("expected 1 retained raw_json row, got %d", nonNullRaw)
	}

	// Verify QueryMetricsBucketed transparently blends 1h rollup, 5m rollup, and raw samples.
	buckets, err := db.QueryMetricsBucketed(ctx, "win-main", "cpu.usage_pct", old100d, now.UnixMilli(), Bucket1hMs)
	if err != nil {
		t.Fatalf("QueryMetricsBucketed: %v", err)
	}
	if len(buckets) != 3 {
		t.Fatalf("expected 3 hourly buckets across rollup+raw, got %d: %+v", len(buckets), buckets)
	}
	if buckets[0].Avg != 20 || buckets[1].Avg != 30 || buckets[2].Avg != 50 {
		t.Fatalf("unexpected bucket averages: %+v", buckets)
	}
}

func TestAssetShardJoinAndArchiveURIResolution(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "shards.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	shard := model.ArchiveShard{
		ShardID:          "cold-2026-12-01",
		MinTS:            1796000000000,
		MaxTS:            1796000060000,
		CompressionCodec: "tar.zst",
		ArchiveURI:       "baidupcs:///MekEverydayKeeper/cold/shards/2026-12-01.tar.zst",
		SHA256:           "deadbeef",
	}
	if err := db.UpsertArchiveShard(ctx, shard); err != nil {
		t.Fatalf("UpsertArchiveShard: %v", err)
	}
	asset := model.Asset{
		ID:               "01JSHARDASSET0000000000001",
		Kind:             "screenshot",
		DeviceID:         "win-main",
		SHA256:           "abc123",
		MimeType:         "image/jpeg",
		SizeBytes:        1234,
		FilePath:         "2026/12/ab/01JSHARDASSET0000000000001.jpg",
		StorageTier:      "hot",
		CompressionCodec: "none",
		CapturedAt:       1796000010000,
	}
	if _, err := db.InsertAsset(ctx, asset); err != nil {
		t.Fatalf("InsertAsset: %v", err)
	}
	sz := int64(1234)
	if _, err := db.UpdateAssetsShardBySHA256(ctx, "abc123", "cold", "tar.zst", shard.ShardID, &sz); err != nil {
		t.Fatalf("UpdateAssetsShardBySHA256: %v", err)
	}
	got, err := db.GetAssetByID(ctx, asset.ID)
	if err != nil || got == nil {
		t.Fatalf("GetAssetByID: %v %+v", err, got)
	}
	wantURI := shard.ArchiveURI + "#" + asset.FilePath
	if got.ShardID != shard.ShardID || got.ArchiveURI != wantURI {
		t.Fatalf("got shard=%q uri=%q, want shard=%q uri=%q", got.ShardID, got.ArchiveURI, shard.ShardID, wantURI)
	}
}
