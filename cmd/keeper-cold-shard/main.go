package main

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/klauspost/compress/zstd"
)

type shardItem struct {
	Asset    model.Asset
	FullPath string
	Size     int64
}

func main() {
	var (
		dbPath        = flag.String("db", "./data/keeper.db", "path to SQLite keeper.db")
		assetsDir     = flag.String("assets", "./data/assets", "path to hot CAS assets directory")
		stageDir      = flag.String("stage", "/home/mekli/tmp-cold-shards", "staging directory for tar.zst shards")
		remoteDir     = flag.String("remote-dir", "/MekEverydayKeeper/cold/shards", "BaiduPCS remote directory")
		olderThanDays = flag.Int("older-than-days", 90, "archive hot assets older than N days")
		baidupcsBin   = flag.String("baidupcs", "/home/mekli/.local/bin/BaiduPCS-Go", "path to BaiduPCS-Go binary")
		keepLocal     = flag.Bool("keep-local", false, "keep local hot files after archiving")
		dryRun        = flag.Bool("dry-run", false, "only inspect and print plan")
	)
	flag.Parse()

	ctx := context.Background()
	db, err := sqlite.Open(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer db.Close()

	store, err := assets.NewStore(*assetsDir)
	if err != nil {
		log.Fatalf("open asset store: %v", err)
	}

	cutoffMs := time.Now().Add(-time.Duration(*olderThanDays) * 24 * time.Hour).UnixMilli()
	candidates, err := loadAllHotOlderThan(ctx, db, cutoffMs)
	if err != nil {
		log.Fatalf("query cold candidates: %v", err)
	}

	byDay := make(map[string][]shardItem)
	seenSHA := make(map[string]bool)
	var totalUniqueBytes int64
	for _, a := range candidates {
		if seenSHA[a.SHA256] {
			continue
		}
		fullPath := store.FullPath(a.FilePath)
		info, sErr := os.Stat(fullPath)
		if sErr != nil || info.IsDir() || info.Size() <= 0 {
			continue
		}
		seenSHA[a.SHA256] = true
		day := time.UnixMilli(a.CapturedAt).In(time.Local).Format("2006-01-02")
		byDay[day] = append(byDay[day], shardItem{
			Asset:    a,
			FullPath: fullPath,
			Size:     info.Size(),
		})
		totalUniqueBytes += info.Size()
	}

	days := make([]string, 0, len(byDay))
	for d := range byDay {
		days = append(days, d)
	}
	sort.Strings(days)

	summary := map[string]any{
		"dry_run":            *dryRun,
		"cutoff_ms":          cutoffMs,
		"cutoff_local":       time.UnixMilli(cutoffMs).In(time.Local).Format(time.RFC3339),
		"asset_rows_matched": len(candidates),
		"unique_cas_files":   len(seenSHA),
		"unique_bytes":       totalUniqueBytes,
		"shard_days":         len(days),
	}
	b, _ := json.MarshalIndent(summary, "", "  ")
	fmt.Println(string(b))

	if *dryRun || len(days) == 0 {
		return
	}

	if err := os.MkdirAll(*stageDir, 0o755); err != nil {
		log.Fatalf("mkdir stage: %v", err)
	}

	var uploadedShards int
	var archivedFiles int
	var freedBytes int64

	for i, day := range days {
		items := byDay[day]
		shardName := day + ".tar.zst"
		localShard := filepath.Join(*stageDir, shardName)
		remoteShard := strings.TrimRight(*remoteDir, "/") + "/" + shardName

		minTS, maxTS := items[0].Asset.CapturedAt, items[0].Asset.CapturedAt
		var dayOrigBytes int64
		for _, it := range items {
			if it.Asset.CapturedAt < minTS {
				minTS = it.Asset.CapturedAt
			}
			if it.Asset.CapturedAt > maxTS {
				maxTS = it.Asset.CapturedAt
			}
			dayOrigBytes += it.Size
		}

		shardSHA, shardSize, err := buildTarZstdShard(localShard, items)
		if err != nil {
			log.Fatalf("[%d/%d] build shard %s: %v", i+1, len(days), shardName, err)
		}

		if err := uploadAndVerifyBaiduPCS(ctx, *baidupcsBin, localShard, *remoteDir, shardName); err != nil {
			_ = os.Remove(localShard)
			log.Fatalf("[%d/%d] upload shard %s: %v", i+1, len(days), shardName, err)
		}
		_ = os.Remove(localShard)

		shardMeta := model.ArchiveShard{
			ShardID:          "cold-" + day,
			MinTS:            minTS,
			MaxTS:            maxTS,
			CompressionCodec: "tar.zst",
			ArchiveURI:       "baidupcs://" + remoteShard,
			SHA256:           shardSHA,
		}
		if err := db.UpsertArchiveShard(ctx, shardMeta); err != nil {
			log.Fatalf("[%d/%d] upsert shard %s: %v", i+1, len(days), shardName, err)
		}

		for _, it := range items {
			entry := filepath.ToSlash(it.Asset.FilePath)
			uri := "baidupcs://" + remoteShard + "#" + entry
			sz := it.Size
			if _, err := db.UpdateAssetsTierBySHA256(ctx, it.Asset.SHA256, "cold", "tar.zst", uri, &sz); err != nil {
				log.Fatalf("[%d/%d] update asset %s: %v", i+1, len(days), it.Asset.SHA256, err)
			}
			if !*keepLocal {
				if err := os.Remove(it.FullPath); err == nil {
					freedBytes += it.Size
				}
			}
			archivedFiles++
		}

		uploadedShards++
		log.Printf("[%d/%d] %s: files=%d orig=%.2fMB shard=%.2fMB freed_total=%.2fGB",
			i+1, len(days), shardName, len(items),
			float64(dayOrigBytes)/1024/1024,
			float64(shardSize)/1024/1024,
			float64(freedBytes)/1024/1024/1024,
		)
	}

	fmt.Printf("DONE: shards=%d unique_files=%d freed_bytes=%d (%.2f GB)\n",
		uploadedShards, archivedFiles, freedBytes, float64(freedBytes)/1024/1024/1024)
}

func loadAllHotOlderThan(ctx context.Context, db *sqlite.DB, cutoffMs int64) ([]model.Asset, error) {
	return db.ListAllHotAssetsBefore(ctx, cutoffMs)
}

func buildTarZstdShard(dstPath string, items []shardItem) (string, int64, error) {
	tmp := dstPath + ".tmp"
	_ = os.Remove(tmp)
	f, err := os.Create(tmp)
	if err != nil {
		return "", 0, err
	}
	zw, err := zstd.NewWriter(f, zstd.WithEncoderLevel(zstd.SpeedDefault), zstd.WithEncoderConcurrency(4))
	if err != nil {
		_ = f.Close()
		return "", 0, err
	}
	tw := tar.NewWriter(zw)

	for _, it := range items {
		entry := filepath.ToSlash(it.Asset.FilePath)
		hdr := &tar.Header{
			Name:    entry,
			Mode:    0o644,
			Size:    it.Size,
			ModTime: time.UnixMilli(it.Asset.CapturedAt),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = zw.Close()
			_ = f.Close()
			return "", 0, err
		}
		src, err := os.Open(it.FullPath)
		if err != nil {
			_ = tw.Close()
			_ = zw.Close()
			_ = f.Close()
			return "", 0, err
		}
		_, cErr := io.Copy(tw, src)
		_ = src.Close()
		if cErr != nil {
			_ = tw.Close()
			_ = zw.Close()
			_ = f.Close()
			return "", 0, cErr
		}
	}
	if err := tw.Close(); err != nil {
		_ = zw.Close()
		_ = f.Close()
		return "", 0, err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return "", 0, err
	}
	if err := f.Close(); err != nil {
		return "", 0, err
	}

	if err := os.Rename(tmp, dstPath); err != nil {
		return "", 0, err
	}
	info, err := os.Stat(dstPath)
	if err != nil {
		return "", 0, err
	}
	sumFile, err := os.Open(dstPath)
	if err != nil {
		return "", 0, err
	}
	defer sumFile.Close()
	h := sha256.New()
	if _, err := io.Copy(h, sumFile); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), info.Size(), nil
}

func uploadAndVerifyBaiduPCS(ctx context.Context, bin, localPath, remoteDir, shardName string) error {
	upCmd := exec.CommandContext(ctx, bin, "upload", localPath, remoteDir)
	if out, err := upCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("upload failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	remoteFile := strings.TrimRight(remoteDir, "/") + "/" + shardName
	lsCmd := exec.CommandContext(ctx, bin, "ls", remoteFile)
	out, err := lsCmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), shardName) {
		return fmt.Errorf("remote verify failed for %s: err=%v out=%s", remoteFile, err, strings.TrimSpace(string(out)))
	}
	return nil
}
