package assets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWriteStreamShardingAndCASDedup(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "assets"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}

	payload := []byte("fake-webp-screenshot-content-for-testing")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])
	capturedAt := time.Date(2026, 12, 3, 1, 0, 0, 0, time.UTC).UnixMilli()

	// 1. Wrong expected hash must fail and clean up temp files.
	_, err = store.WriteStream(bytes.NewReader(payload), "01JBAD", "image/webp", capturedAt, "0000deadbeef", nil)
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("expected ErrHashMismatch, got %v", err)
	}

	// 2. Normal write creates YYYY/MM/<sha[:2]>/<id>.webp.
	res1, err := store.WriteStream(bytes.NewReader(payload), "01JASSET001", "image/webp", capturedAt, hexSum, nil)
	if err != nil {
		t.Fatalf("first WriteStream failed: %v", err)
	}
	if res1.Deduplicated {
		t.Fatal("first write should not be marked deduplicated")
	}
	expectedPrefix := "2026/12/" + hexSum[:2] + "/01JASSET001.webp"
	if res1.RelPath != expectedPrefix {
		t.Fatalf("expected relPath %q, got %q", expectedPrefix, res1.RelPath)
	}
	if !store.Exists(res1.RelPath) {
		t.Fatalf("stored file missing on disk: %s", res1.RelPath)
	}

	// 3. Second write with identical content deduplicates to first file path.
	res2, err := store.WriteStream(
		bytes.NewReader(payload),
		"01JASSET002",
		"image/webp",
		capturedAt+60000,
		hexSum,
		func(s string) (string, error) {
			if s == hexSum {
				return res1.RelPath, nil
			}
			return "", nil
		},
	)
	if err != nil {
		t.Fatalf("second WriteStream failed: %v", err)
	}
	if !res2.Deduplicated || res2.RelPath != res1.RelPath {
		t.Fatalf("expected CAS deduplication to %q, got %+v", res1.RelPath, res2)
	}

	// Ensure no leftover temp files remain.
	entries, err := os.ReadDir(filepath.Join(store.RootDir(), ".tmp"))
	if err != nil {
		t.Fatalf("read .tmp dir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "upload-") {
			t.Fatalf("leaked temp file found: %s", e.Name())
		}
	}
}
