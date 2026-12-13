package local

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func fakeJPEG() []byte {
	buf := make([]byte, 300)
	buf[0], buf[1], buf[2] = 0xFF, 0xD8, 0xFF
	return buf
}

func TestLocalSourceScansFoldersAndCBZ(t *testing.T) {
	dir := t.TempDir()

	// Create folder comic
	folder := filepath.Join(dir, "短篇测试集")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "001.jpg"), fakeJPEG(), 0o644); err != nil {
		t.Fatal(err)
	}

	// Create CBZ comic
	cbzPath := filepath.Join(dir, "归档短篇.cbz")
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("page_01.jpg")
	_, _ = w.Write(fakeJPEG())
	_ = zw.Close()
	if err := os.WriteFile(cbzPath, zb.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	src := New(dir)
	home, err := src.Home(context.Background(), 1)
	if err != nil {
		t.Fatalf("home: %v", err)
	}
	if len(home.Latest) != 2 {
		t.Fatalf("expected 2 local comics, got %d", len(home.Latest))
	}

	// Search
	sr, err := src.Search(context.Background(), "归档", "", 1)
	if err != nil || len(sr.Items) != 1 {
		t.Fatalf("expected 1 search result for 归档, got %v (err=%v)", len(sr.Items), err)
	}

	// Read chapter & page from CBZ
	ch, err := src.Chapter(context.Background(), sr.Items[0].ID)
	if err != nil || len(ch.Images) != 1 {
		t.Fatalf("chapter: %v (err=%v)", ch, err)
	}
	data, ct, err := src.ServePage(context.Background(), ch.ID, ch.Images[0].Name, "")
	if err != nil || ct != "image/jpeg" || len(data) != 300 {
		t.Fatalf("serve page failed: ct=%s len=%d err=%v", ct, len(data), err)
	}
}
