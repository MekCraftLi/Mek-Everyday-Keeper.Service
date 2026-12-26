package fileutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAtomicAndExists(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "sub", "data.txt")
	if Exists(dst) || Exists("") || Exists(dir) {
		t.Fatalf("Exists returned unexpected true")
	}
	if err := WriteAtomic(dst, []byte("hello"), 0o600); err != nil {
		t.Fatalf("WriteAtomic: %v", err)
	}
	if !Exists(dst) {
		t.Fatalf("expected file to exist")
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("perm=%o, want 0600", info.Mode().Perm())
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "hello" {
		t.Fatalf("content=%q err=%v", got, err)
	}
}

func TestWriteJSONAtomicAndCopyFileAtomic(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "cfg.json")
	type sample struct {
		Name string `json:"name"`
		N    int    `json:"n"`
	}
	if err := WriteJSONAtomic(jsonPath, sample{Name: "mek", N: 7}, 0o644); err != nil {
		t.Fatalf("WriteJSONAtomic: %v", err)
	}
	copyPath := filepath.Join(dir, "nested", "cfg.copy.json")
	if err := CopyFileAtomic(jsonPath, copyPath, 0o600); err != nil {
		t.Fatalf("CopyFileAtomic: %v", err)
	}
	srcData, _ := os.ReadFile(jsonPath)
	dstData, _ := os.ReadFile(copyPath)
	if string(srcData) != string(dstData) {
		t.Fatalf("copy mismatch: %q != %q", srcData, dstData)
	}
	info, _ := os.Stat(copyPath)
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("copy perm=%o, want 0600", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("expected no leftover tmp files, got %d entries", len(entries))
	}
}
