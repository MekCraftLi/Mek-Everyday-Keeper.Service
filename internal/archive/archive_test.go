package archive

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/klauspost/compress/zstd"
)

func TestHSMArchivePointerRestoreAndShardRoundtrip(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	store, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	mgr, err := NewManager(db, store, filepath.Join(dir, "cold"), 30*time.Second)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	ctx := context.Background()

	// Create highly compressible lossless text/log asset + already-compressed video asset.
	textPayload := []byte(strings.Repeat("everyday-keeper lossless archive line 0123456789\n", 500))
	textSum := sha256.Sum256(textPayload)
	textSHA := hex.EncodeToString(textSum[:])
	capturedAt := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC).UnixMilli()

	wRes, err := store.WriteStream(bytes.NewReader(textPayload), "01JCOLDTXT1", "text/plain", capturedAt, textSHA, nil)
	if err != nil {
		t.Fatalf("WriteStream text: %v", err)
	}
	if _, err := db.InsertAsset(ctx, model.Asset{
		ID: "01JCOLDTXT1", Kind: "file", DeviceID: "win-main", SHA256: textSHA,
		MimeType: "text/plain", SizeBytes: wRes.SizeBytes, FilePath: wRes.RelPath,
		StorageTier: "hot", CompressionCodec: "none", CapturedAt: capturedAt,
	}); err != nil {
		t.Fatalf("InsertAsset text: %v", err)
	}

	// Video asset without ffmpeg should be skipped rather than pointlessly zstd-compressed.
	vidPayload := []byte("fake-mp4-high-entropy-bytes")
	vRes, err := store.WriteStream(bytes.NewReader(vidPayload), "01JCOLDVID1", "video/mp4", capturedAt, "", nil)
	if err != nil {
		t.Fatalf("WriteStream video: %v", err)
	}
	if _, err := db.InsertAsset(ctx, model.Asset{
		ID: "01JCOLDVID1", Kind: "video", DeviceID: "win-main", SHA256: vRes.SHA256,
		MimeType: "video/mp4", SizeBytes: vRes.SizeBytes, FilePath: vRes.RelPath,
		StorageTier: "hot", CompressionCodec: "none", CapturedAt: capturedAt,
	}); err != nil {
		t.Fatalf("InsertAsset video: %v", err)
	}

	// Run cold archive!
	report, err := mgr.Run(ctx, RunRequest{Tier: "cold", OlderThanDays: 0, Limit: 50, DryRun: false})
	if err != nil {
		t.Fatalf("Archive Run failed: %v", err)
	}
	if report.Archived != 1 || report.CompressedBytes >= report.OriginalBytes {
		t.Fatalf("expected 1 highly compressed asset, got %+v", report)
	}

	// Hot file must be removed and DB must point to archive_uri.
	if store.Exists(wRes.RelPath) {
		t.Fatal("hot copy should be removed after cold archiving")
	}
	archivedAsset, err := db.GetAssetByID(ctx, "01JCOLDTXT1")
	if err != nil || archivedAsset.StorageTier != "cold" || !strings.HasPrefix(archivedAsset.ArchiveURI, "file://") {
		t.Fatalf("unexpected archived asset metadata: %+v err=%v", archivedAsset, err)
	}

	// Transparent on-demand read must decompress & match original bytes 100%.
	readablePath, err := mgr.ResolveReadablePath(ctx, archivedAsset)
	if err != nil {
		t.Fatalf("ResolveReadablePath failed: %v", err)
	}
	restoredBytes, err := os.ReadFile(readablePath)
	if err != nil || !bytes.Equal(restoredBytes, textPayload) {
		t.Fatalf("transparent restore mismatch: err=%v len=%d", err, len(restoredBytes))
	}

	// Explicit restore back to hot storage.
	if err := mgr.RestoreAssetToHot(ctx, archivedAsset); err != nil {
		t.Fatalf("RestoreAssetToHot failed: %v", err)
	}
	if !store.Exists(wRes.RelPath) {
		t.Fatal("hot copy should exist after RestoreAssetToHot")
	}
	reloaded, _ := db.GetAssetByID(ctx, "01JCOLDTXT1")
	if reloaded.StorageTier != "hot" {
		t.Fatalf("expected tier=hot after restore, got %s", reloaded.StorageTier)
	}

	// Test SQLite cold year shard roundtrip.
	fakeShardDB := filepath.Join(dir, "raw_2025.db")
	rawShardData := []byte(strings.Repeat("SQLite format 3 simulated shard payload\n", 400))
	if err := os.WriteFile(fakeShardDB, rawShardData, 0o644); err != nil {
		t.Fatalf("write raw shard: %v", err)
	}
	shard, err := mgr.ArchiveSQLiteShard(ctx, "2025", 1735689600000, 1767225599999, fakeShardDB)
	if err != nil {
		t.Fatalf("ArchiveSQLiteShard: %v", err)
	}
	restoredShardPath, err := mgr.RestoreSQLiteShard(shard)
	if err != nil {
		t.Fatalf("RestoreSQLiteShard: %v", err)
	}
	restoredShardBytes, err := os.ReadFile(restoredShardPath)
	if err != nil || !bytes.Equal(restoredShardBytes, rawShardData) {
		t.Fatalf("shard restore byte mismatch: err=%v", err)
	}
}

func TestTarZstdShardTransparentRestore(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	store, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("new asset store: %v", err)
	}
	coldDir := filepath.Join(dir, "cold")
	mgr, err := NewManager(db, store, coldDir, 30*time.Second)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	payload := []byte("simulated-webp-cold-screenshot-payload-0123456789")
	sum := sha256.Sum256(payload)
	shaHex := hex.EncodeToString(sum[:])
	entryName := shaHex[:2] + "/" + shaHex[2:4] + "/" + shaHex + ".webp"

	shardRel := "shards/2026-06-01.tar.zst"
	shardAbs := filepath.Join(coldDir, filepath.FromSlash(shardRel))
	if err := os.MkdirAll(filepath.Dir(shardAbs), 0o755); err != nil {
		t.Fatalf("mkdir shards: %v", err)
	}
	f, err := os.Create(shardAbs)
	if err != nil {
		t.Fatalf("create shard: %v", err)
	}
	zw, err := zstd.NewWriter(f)
	if err != nil {
		t.Fatalf("zstd writer: %v", err)
	}
	tw := tar.NewWriter(zw)
	if err := tw.WriteHeader(&tar.Header{Name: entryName, Mode: 0o644, Size: int64(len(payload))}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	_ = tw.Close()
	_ = zw.Close()
	_ = f.Close()

	ctx := context.Background()
	asset := &model.Asset{
		ID:               "01JTARZST01",
		Kind:             "screenshot",
		DeviceID:         "cattr-legacy",
		SHA256:           shaHex,
		MimeType:         "image/webp",
		SizeBytes:        int64(len(payload)),
		FilePath:         entryName,
		StorageTier:      "cold",
		CompressionCodec: "tar.zst",
		ArchiveURI:       "file://" + shardRel + "#" + entryName,
		CapturedAt:       1780272000000,
	}

	resolved, err := mgr.ResolveReadablePath(ctx, asset)
	if err != nil {
		t.Fatalf("ResolveReadablePath tar.zst: %v", err)
	}
	got, err := os.ReadFile(resolved)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("restored bytes mismatch: err=%v len=%d", err, len(got))
	}
}
