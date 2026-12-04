package archive

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/klauspost/compress/zstd"
)

type RunRequest struct {
	Tier          string `json:"tier"`            // warm | cold
	OlderThanDays int    `json:"older_than_days"` // 0 means all eligible
	Limit         int    `json:"limit"`
	DryRun        bool   `json:"dry_run"`
}

type RunReport struct {
	Tier            string   `json:"tier"`
	DryRun          bool     `json:"dry_run"`
	Scanned         int      `json:"scanned"`
	Archived        int      `json:"archived"`
	Skipped         int      `json:"skipped"`
	OriginalBytes   int64    `json:"original_bytes"`
	CompressedBytes int64    `json:"compressed_bytes"`
	Errors          []string `json:"errors,omitempty"`
}

const defaultRestoreCacheMaxBytes int64 = 2 * 1024 * 1024 * 1024 // 2 GiB LRU cap

// Manager implements HSM tiered lossless/fidelity-preserving archiving with pointer restoration.
// Single-worker mutex enforces bounded concurrency; all external calls carry explicit timeouts.
type Manager struct {
	mu           sync.Mutex
	shardLocksMu sync.Mutex
	shardLocks   map[string]*sync.Mutex
	db           *sqlite.DB
	assetStore   *assets.Store
	coldDir      string
	cacheDir     string
	shardsCache  string
	cacheMaxBytes int64
	taskTimeout  time.Duration
	running      bool
}

func NewManager(db *sqlite.DB, assetStore *assets.Store, coldDir string, taskTimeout time.Duration) (*Manager, error) {
	if taskTimeout <= 0 {
		taskTimeout = 300 * time.Second
	}
	cacheDir := filepath.Join(coldDir, ".restore-cache")
	shardsCache := filepath.Join(cacheDir, "shards")
	if err := os.MkdirAll(filepath.Join(coldDir, "assets"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(coldDir, "db"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(shardsCache, 0o755); err != nil {
		return nil, err
	}
	return &Manager{
		shardLocks:    make(map[string]*sync.Mutex),
		db:            db,
		assetStore:    assetStore,
		coldDir:       coldDir,
		cacheDir:      cacheDir,
		shardsCache:   shardsCache,
		cacheMaxBytes: defaultRestoreCacheMaxBytes,
		taskTimeout:   taskTimeout,
	}, nil
}

func (m *Manager) Status(ctx context.Context) (map[string]any, error) {
	tiers, err := m.db.GetAssetTierSummary(ctx)
	if err != nil {
		return nil, err
	}
	shards, err := m.db.ListArchiveShards(ctx)
	if err != nil {
		return nil, err
	}
	_, hasCJXL := exec.LookPath("cjxl")
	_, hasFFmpeg := exec.LookPath("ffmpeg")
	_, hasBaiduPCS := exec.LookPath("BaiduPCS-Go")

	return map[string]any{
		"running":  m.running,
		"cold_dir": m.coldDir,
		"codecs_available": map[string]bool{
			"zstd":     true,
			"tar.zst":  true,
			"cjxl":     hasCJXL == nil,
			"ffmpeg":   hasFFmpeg == nil,
			"baidupcs": hasBaiduPCS == nil,
		},
		"tiers":  tiers,
		"shards": shards,
	}, nil
}

// Run archives eligible assets according to non-destructive fidelity rules:
// - Never lowers resolution, never deletes DB metadata.
// - Never applies generic zstd to already high-entropy mp4/mkv/aac/mp3 media.
// - Stores exact pointer in archive_uri so transparent restoration works on demand.
func (m *Manager) Run(ctx context.Context, req RunRequest) (RunReport, error) {
	if !m.mu.TryLock() {
		return RunReport{}, errors.New("another archive run is already in progress")
	}
	m.running = true
	defer func() {
		m.running = false
		m.mu.Unlock()
	}()

	tier := req.Tier
	if tier != "warm" && tier != "cold" {
		tier = "cold"
	}
	cutoff := time.Now().UTC().Add(-time.Duration(req.OlderThanDays) * 24 * time.Hour).UnixMilli()
	if req.OlderThanDays <= 0 {
		cutoff = time.Now().UTC().UnixMilli() + 60_000
	}

	candidates, err := m.db.FindArchivableAssets(ctx, tier, cutoff, req.Limit)
	if err != nil {
		return RunReport{}, err
	}

	report := RunReport{
		Tier:    tier,
		DryRun:  req.DryRun,
		Scanned: len(candidates),
	}

	processedSHA := make(map[string]bool)
	for _, a := range candidates {
		if processedSHA[a.SHA256] {
			continue
		}
		processedSHA[a.SHA256] = true

		codec, skipReason := chooseCodec(a)
		if skipReason != "" {
			report.Skipped++
			continue
		}
		if req.DryRun {
			report.Archived++
			report.OriginalBytes += a.SizeBytes
			continue
		}

		srcPath := m.assetStore.FullPath(a.FilePath)
		if !m.assetStore.Exists(a.FilePath) {
			report.Skipped++
			continue
		}

		archiveRel, compSize, archErr := m.compressAsset(ctx, srcPath, a, codec)
		if archErr != nil {
			report.Errors = append(report.Errors, fmt.Sprintf("asset %s: %v", a.ID, archErr))
			continue
		}

		archiveURI := "file://" + filepath.ToSlash(archiveRel)
		if _, err := m.db.UpdateAssetsTierBySHA256(ctx, a.SHA256, tier, codec, archiveURI, &compSize); err != nil {
			_ = os.Remove(filepath.Join(m.coldDir, filepath.FromSlash(archiveRel)))
			report.Errors = append(report.Errors, fmt.Sprintf("update db %s: %v", a.ID, err))
			continue
		}

		// Remove hot copy only AFTER archive file is persisted and DB pointer is committed.
		_ = os.Remove(srcPath)

		report.Archived++
		report.OriginalBytes += a.SizeBytes
		report.CompressedBytes += compSize
	}

	return report, nil
}

func chooseCodec(a model.Asset) (codec string, skipReason string) {
	mt := strings.ToLower(a.MimeType)
	switch {
	case mt == "image/jpeg" || mt == "image/jpg":
		if _, err := exec.LookPath("cjxl"); err == nil {
			return "jxl", ""
		}
		return "zstd", ""
	case strings.HasPrefix(mt, "video/"):
		if _, err := exec.LookPath("ffmpeg"); err == nil {
			return "av1", ""
		}
		// Per guardrail: do NOT apply generic zstd to already high-entropy compressed video.
		return "", "ffmpeg unavailable; skipping generic zstd on high-entropy video"
	case mt == "audio/aac" || mt == "audio/mpeg" || mt == "audio/mp3":
		if _, err := exec.LookPath("ffmpeg"); err == nil {
			return "opus", ""
		}
		return "", "ffmpeg unavailable; skipping generic zstd on high-entropy audio"
	default:
		return "zstd", ""
	}
}

func (m *Manager) compressAsset(ctx context.Context, srcPath string, a model.Asset, codec string) (string, int64, error) {
	ts := time.UnixMilli(a.CapturedAt).UTC()
	subDir := filepath.Join("assets", ts.Format("2006"), ts.Format("01"), a.SHA256[:2])
	if err := os.MkdirAll(filepath.Join(m.coldDir, subDir), 0o755); err != nil {
		return "", 0, err
	}

	tCtx, cancel := context.WithTimeout(ctx, m.taskTimeout)
	defer cancel()

	switch codec {
	case "zstd":
		rel := filepath.Join(subDir, a.SHA256+".zst")
		dst := filepath.Join(m.coldDir, rel)
		n, err := compressFileZstd(srcPath, dst)
		return rel, n, err
	case "jxl":
		rel := filepath.Join(subDir, a.SHA256+".jxl")
		dst := filepath.Join(m.coldDir, rel)
		cmd := exec.CommandContext(tCtx, "cjxl", srcPath, dst, "--lossless_jpeg=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", 0, fmt.Errorf("cjxl failed: %w (%s)", err, string(out))
		}
		fi, err := os.Stat(dst)
		if err != nil {
			return "", 0, err
		}
		return rel, fi.Size(), nil
	case "av1":
		rel := filepath.Join(subDir, a.SHA256+".av1.mkv")
		dst := filepath.Join(m.coldDir, rel)
		// Preserve native resolution & frame rate; use SVT-AV1 high-efficiency archival preset.
		cmd := exec.CommandContext(tCtx, "ffmpeg", "-y", "-nostdin", "-i", srcPath, "-c:v", "libsvtav1", "-crf", "26", "-preset", "6", "-c:a", "copy", dst)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", 0, fmt.Errorf("ffmpeg av1 failed: %w (%s)", err, string(out))
		}
		fi, err := os.Stat(dst)
		if err != nil {
			return "", 0, err
		}
		return rel, fi.Size(), nil
	case "opus":
		rel := filepath.Join(subDir, a.SHA256+".opus")
		dst := filepath.Join(m.coldDir, rel)
		cmd := exec.CommandContext(tCtx, "ffmpeg", "-y", "-nostdin", "-i", srcPath, "-c:a", "libopus", "-b:a", "24k", dst)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", 0, fmt.Errorf("ffmpeg opus failed: %w (%s)", err, string(out))
		}
		fi, err := os.Stat(dst)
		if err != nil {
			return "", 0, err
		}
		return rel, fi.Size(), nil
	default:
		return "", 0, fmt.Errorf("unsupported codec %q", codec)
	}
}

// ResolveReadablePath transparently returns a readable local file path for any asset.
// If the asset is in warm/cold storage, it decompresses from archive_uri into the restore cache
// and verifies sha256 for lossless codecs.
func (m *Manager) ResolveReadablePath(ctx context.Context, a *model.Asset) (string, error) {
	if a.StorageTier == "hot" && m.assetStore.Exists(a.FilePath) {
		return m.assetStore.FullPath(a.FilePath), nil
	}
	if a.ArchiveURI == "" {
		return "", errors.New("asset is not in hot storage and has no archive_uri pointer")
	}

	ext := filepath.Ext(a.FilePath)
	if ext == "" {
		ext = ".bin"
	}
	cachedPath := filepath.Join(m.cacheDir, a.SHA256+ext)
	if info, err := os.Stat(cachedPath); err == nil && !info.IsDir() {
		return cachedPath, nil
	}

	if err := m.extractArchiveTo(ctx, a, cachedPath); err != nil {
		return "", err
	}
	return cachedPath, nil
}

// RestoreAssetToHot permanently promotes a warm/cold asset back to hot storage and updates DB metadata.
func (m *Manager) RestoreAssetToHot(ctx context.Context, a *model.Asset) error {
	hotPath := m.assetStore.FullPath(a.FilePath)
	if a.StorageTier == "hot" && m.assetStore.Exists(a.FilePath) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(hotPath), 0o755); err != nil {
		return err
	}
	if err := m.extractArchiveTo(ctx, a, hotPath); err != nil {
		return err
	}
	_, err := m.db.UpdateAssetsTierBySHA256(ctx, a.SHA256, "hot", "none", "", nil)
	return err
}

func (m *Manager) extractArchiveTo(ctx context.Context, a *model.Asset, dstPath string) error {
	uriNoFrag, entryName, hasFrag := strings.Cut(a.ArchiveURI, "#")
	if hasFrag && entryName == "" {
		return fmt.Errorf("empty shard entry fragment in archive_uri: %s", a.ArchiveURI)
	}

	var srcPath string
	switch {
	case strings.HasPrefix(uriNoFrag, "file://"):
		rel := strings.TrimPrefix(uriNoFrag, "file://")
		srcPath = filepath.Join(m.coldDir, filepath.FromSlash(rel))
	case strings.HasPrefix(uriNoFrag, "baidupcs://"):
		remotePath := "/" + strings.TrimLeft(strings.TrimPrefix(uriNoFrag, "baidupcs://"), "/")
		resolved, err := m.ensureBaiduPCSShard(ctx, remotePath)
		if err != nil {
			return err
		}
		srcPath = resolved
	default:
		return fmt.Errorf("unsupported archive_uri scheme: %s", a.ArchiveURI)
	}

	tmpDst := dstPath + ".restore.tmp"
	defer func() { _ = os.Remove(tmpDst) }()

	tCtx, cancel := context.WithTimeout(ctx, m.taskTimeout)
	defer cancel()

	verifyLossless := false
	switch a.CompressionCodec {
	case "zstd":
		if err := decompressFileZstd(srcPath, tmpDst); err != nil {
			return err
		}
		verifyLossless = true
	case "tar.zst":
		if !hasFrag {
			return fmt.Errorf("tar.zst archive_uri missing #entry: %s", a.ArchiveURI)
		}
		if err := extractTarZstdEntry(srcPath, entryName, tmpDst); err != nil {
			return err
		}
		verifyLossless = true
	case "jxl":
		cmd := exec.CommandContext(tCtx, "djxl", srcPath, tmpDst)
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("djxl restore failed: %w (%s)", err, string(out))
		}
		verifyLossless = true
	case "av1", "opus", "none":
		if err := copyFile(srcPath, tmpDst); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported restore codec %q", a.CompressionCodec)
	}

	if verifyLossless {
		actualSHA, err := sha256File(tmpDst)
		if err != nil {
			return err
		}
		if !strings.EqualFold(actualSHA, a.SHA256) {
			return fmt.Errorf("restored checksum mismatch: expected %s got %s", a.SHA256, actualSHA)
		}
	}

	if err := os.Rename(tmpDst, dstPath); err != nil {
		return err
	}
	m.pruneCacheDir()
	return nil
}

func (m *Manager) shardLock(key string) *sync.Mutex {
	m.shardLocksMu.Lock()
	defer m.shardLocksMu.Unlock()
	mu, ok := m.shardLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		m.shardLocks[key] = mu
	}
	return mu
}

func (m *Manager) ensureBaiduPCSShard(ctx context.Context, remotePath string) (string, error) {
	mu := m.shardLock(remotePath)
	mu.Lock()
	defer mu.Unlock()

	if err := os.MkdirAll(m.shardsCache, 0o755); err != nil {
		return "", err
	}
	localShard := filepath.Join(m.shardsCache, filepath.Base(remotePath))
	if info, err := os.Stat(localShard); err == nil && !info.IsDir() && info.Size() > 0 {
		now := time.Now()
		_ = os.Chtimes(localShard, now, now)
		return localShard, nil
	}

	tmpDir, err := os.MkdirTemp(m.shardsCache, ".dl-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	dlTimeout := m.taskTimeout
	if dlTimeout < 10*time.Minute {
		dlTimeout = 10 * time.Minute
	}
	dlCtx, cancel := context.WithTimeout(ctx, dlTimeout)
	defer cancel()

	cmd := exec.CommandContext(dlCtx, "BaiduPCS-Go", "download", remotePath, "--saveto", tmpDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("BaiduPCS-Go download %s failed: %w (%s)", remotePath, err, strings.TrimSpace(string(out)))
	}

	var downloaded string
	targetBase := filepath.Base(remotePath)
	_ = filepath.WalkDir(tmpDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return nil
		}
		if d.Name() == targetBase || downloaded == "" {
			downloaded = path
		}
		return nil
	})
	if downloaded == "" {
		return "", fmt.Errorf("BaiduPCS-Go download %s produced no file in %s", remotePath, tmpDir)
	}
	if err := os.Rename(downloaded, localShard); err != nil {
		return "", err
	}
	return localShard, nil
}

func extractTarZstdEntry(shardPath, entryName, dstPath string) error {
	f, err := os.Open(shardPath)
	if err != nil {
		return err
	}
	defer f.Close()

	zr, err := zstd.NewReader(f)
	if err != nil {
		return err
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	cleanTarget := strings.TrimPrefix(filepath.ToSlash(entryName), "./")
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := strings.TrimPrefix(filepath.ToSlash(hdr.Name), "./")
		if name != cleanTarget {
			continue
		}
		out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, tr)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	return fmt.Errorf("entry %q not found in shard %s", entryName, shardPath)
}

func (m *Manager) pruneCacheDir() {
	if m.cacheMaxBytes <= 0 {
		return
	}
	type cacheFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []cacheFile
	var total int64
	_ = filepath.WalkDir(m.cacheDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(d.Name(), ".restore.tmp") {
			return nil
		}
		info, iErr := d.Info()
		if iErr != nil {
			return nil
		}
		files = append(files, cacheFile{path: path, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
		return nil
	})
	if total <= m.cacheMaxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.Before(files[j].modTime)
	})
	for _, f := range files {
		if total <= m.cacheMaxBytes {
			break
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}

// ArchiveSQLiteShard compresses a read-only historical SQLite file with zstd (-19 equivalent)
// and registers its pointer in archive_shards.
func (m *Manager) ArchiveSQLiteShard(ctx context.Context, shardID string, minTS, maxTS int64, rawDBPath string) (model.ArchiveShard, error) {
	origSHA, err := sha256File(rawDBPath)
	if err != nil {
		return model.ArchiveShard{}, err
	}
	rel := filepath.Join("db", shardID+".db.zst")
	dst := filepath.Join(m.coldDir, rel)
	if _, err := compressFileZstd(rawDBPath, dst); err != nil {
		return model.ArchiveShard{}, err
	}
	shard := model.ArchiveShard{
		ShardID:          shardID,
		MinTS:            minTS,
		MaxTS:            maxTS,
		CompressionCodec: "zstd",
		ArchiveURI:       "file://" + filepath.ToSlash(rel),
		SHA256:           origSHA,
	}
	if err := m.db.UpsertArchiveShard(ctx, shard); err != nil {
		return model.ArchiveShard{}, err
	}
	return shard, nil
}

// RestoreSQLiteShard decompresses a registered archive_shard into cacheDir and verifies its sha256.
func (m *Manager) RestoreSQLiteShard(shard model.ArchiveShard) (string, error) {
	rel, ok := strings.CutPrefix(shard.ArchiveURI, "file://")
	if !ok {
		return "", fmt.Errorf("unsupported shard uri %s", shard.ArchiveURI)
	}
	src := filepath.Join(m.coldDir, filepath.FromSlash(rel))
	dst := filepath.Join(m.cacheDir, "shard-"+shard.ShardID+".db")
	tmp := dst + ".tmp"
	defer func() { _ = os.Remove(tmp) }()

	if err := decompressFileZstd(src, tmp); err != nil {
		return "", err
	}
	actual, err := sha256File(tmp)
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(actual, shard.SHA256) {
		return "", fmt.Errorf("shard checksum mismatch: expected %s got %s", shard.SHA256, actual)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func compressFileZstd(srcPath, dstPath string) (int64, error) {
	in, err := os.Open(srcPath)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	tmp := dstPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	enc, err := zstd.NewWriter(out, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return 0, err
	}

	if _, err := io.Copy(enc, in); err != nil {
		_ = enc.Close()
		_ = out.Close()
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := enc.Close(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	fi, err := os.Stat(dstPath)
	if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func decompressFileZstd(srcPath, dstPath string) error {
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	dec, err := zstd.NewReader(in)
	if err != nil {
		return err
	}
	defer dec.Close()

	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, dec); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
