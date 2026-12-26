package assets

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	ErrHashMismatch = errors.New("uploaded payload sha256 does not match expected header")
	ErrEmptyPayload = errors.New("uploaded payload is empty")
)

// Store implements content-addressable sharded local asset storage.
// Layout: <root>/YYYY/MM/<sha256[0:2]>/<id>.<ext>
type Store struct {
	rootDir string
}

type WriteResult struct {
	RelPath      string
	SHA256       string
	SizeBytes    int64
	Deduplicated bool
}

func NewStore(rootDir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(rootDir, ".tmp"), 0o755); err != nil {
		return nil, fmt.Errorf("create assets root dir: %w", err)
	}
	return &Store{rootDir: rootDir}, nil
}

func (s *Store) RootDir() string {
	return s.rootDir
}

func (s *Store) FullPath(relPath string) string {
	return filepath.Join(s.rootDir, filepath.FromSlash(relPath))
}

func (s *Store) Exists(relPath string) bool {
	if relPath == "" {
		return false
	}
	info, err := os.Stat(s.FullPath(relPath))
	return err == nil && !info.IsDir()
}

// WriteStream streams r into a temp file, hashes sha256 on the fly, verifies expectedSHA256 (if set),
// checks existingRelPathFn for CAS deduplication, and atomically moves into the sharded target path.
func (s *Store) WriteStream(
	r io.Reader,
	assetID string,
	mimeType string,
	capturedAtMs int64,
	expectedSHA256 string,
	existingRelPathFn func(sha256Hex string) (string, error),
) (WriteResult, error) {
	tmpFile, err := os.CreateTemp(filepath.Join(s.rootDir, ".tmp"), "upload-*.tmp")
	if err != nil {
		return WriteResult{}, fmt.Errorf("create temp upload file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmpFile, hasher), r)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return WriteResult{}, fmt.Errorf("stream asset payload: %w", copyErr)
	}
	if closeErr != nil {
		return WriteResult{}, fmt.Errorf("close temp asset file: %w", closeErr)
	}
	if n == 0 {
		return WriteResult{}, ErrEmptyPayload
	}

	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if expectedSHA256 != "" && !strings.EqualFold(expectedSHA256, actualSHA) {
		return WriteResult{}, fmt.Errorf("%w: expected=%s actual=%s", ErrHashMismatch, expectedSHA256, actualSHA)
	}

	// CAS deduplication: if an identical file is already stored on disk, discard temp file and reuse its path.
	if existingRelPathFn != nil {
		existingPath, err := existingRelPathFn(actualSHA)
		if err != nil {
			return WriteResult{}, err
		}
		if existingPath != "" && s.Exists(existingPath) {
			return WriteResult{
				RelPath:      existingPath,
				SHA256:       actualSHA,
				SizeBytes:    n,
				Deduplicated: true,
			}, nil
		}
	}

	ts := time.UnixMilli(capturedAtMs).UTC()
	if capturedAtMs <= 0 {
		ts = time.Now().UTC()
	}
	ext := extensionForMime(mimeType)
	relPath := filepath.ToSlash(filepath.Join(
		ts.Format("2006"),
		ts.Format("01"),
		actualSHA[:2],
		assetID+ext,
	))

	dstPath := s.FullPath(relPath)
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return WriteResult{}, fmt.Errorf("create sharded asset dir: %w", err)
	}

	if err := os.Rename(tmpPath, dstPath); err != nil {
		return WriteResult{}, fmt.Errorf("atomic move asset file: %w", err)
	}
	cleanupTmp = false

	return WriteResult{
		RelPath:      relPath,
		SHA256:       actualSHA,
		SizeBytes:    n,
		Deduplicated: false,
	}, nil
}

func extensionForMime(mimeType string) string {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch mt {
	case "image/webp":
		return ".webp"
	case "image/jpeg", "image/jpg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/jxl":
		return ".jxl"
	case "image/avif":
		return ".avif"
	case "video/mp4":
		return ".mp4"
	case "video/x-matroska", "video/mkv":
		return ".mkv"
	case "audio/ogg", "audio/opus":
		return ".opus"
	case "audio/mpeg":
		return ".mp3"
	case "application/pdf":
		return ".pdf"
	}
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return exts[0]
	}
	return ".bin"
}
