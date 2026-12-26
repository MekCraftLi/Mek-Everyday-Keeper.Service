package netlinks

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	_ "modernc.org/sqlite"
)

const (
	DefaultDataDir = "/opt/mek-net/data"
	daySeconds     = int64(86400)
)

func roundTo(v float64, digits int) float64 {
	return conv.RoundTo(v, digits)
}

// DataDir resolves the active mek-net data directory (env override supported).
func DataDir() string {
	if v := strings.TrimSpace(os.Getenv("KEEPER_MEKNET_DATA_DIR")); v != "" {
		return v
	}
	return DefaultDataDir
}

// ReadSnapshot loads snapshot.json from dir.
func ReadSnapshot(dir string) (*Snapshot, error) {
	b, err := os.ReadFile(filepath.Join(dir, "snapshot.json"))
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		return nil, err
	}
	if snap.Meta == nil {
		snap.Meta = map[string]any{}
	}
	if snap.IPv6Route == nil {
		snap.IPv6Route = map[string]any{}
	}
	if snap.Links == nil {
		snap.Links = []Link{}
	}
	if snap.Audit == nil {
		snap.Audit = []AuditCheck{}
	}
	return &snap, nil
}

// Store maintains a reusable read-only SQLite pool keyed by (path, dev, ino) so
// path changes (e.g. tests) or inode replacements (e.g. VACUUM) reopen cleanly.
type Store struct {
	mu   sync.Mutex
	path string
	dev  uint64
	ino  uint64
	db   *sql.DB
}

var defaultStore = &Store{}

// DefaultStore returns the process-wide reusable mek-net metrics.db reader.
func DefaultStore() *Store {
	return defaultStore
}

// NewStore creates an isolated reusable reader (useful in unit tests).
func NewStore() *Store {
	return &Store{}
}

// Close releases the currently cached database handle, if any.
func (st *Store) Close() error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.db == nil {
		return nil
	}
	err := st.db.Close()
	st.db = nil
	st.path = ""
	st.dev = 0
	st.ino = 0
	return err
}

// OpenReadOnly returns a shared read-only *sql.DB handle for dir/metrics.db.
// Callers must NOT close the returned handle; Store manages its lifecycle.
func (st *Store) OpenReadOnly(dir string) (*sql.DB, error) {
	path := filepath.Join(dir, "metrics.db")
	info, err := os.Stat(path)
	if err != nil {
		_ = st.Close()
		return nil, err
	}
	if info.IsDir() {
		return nil, fmt.Errorf("metrics.db is a directory")
	}

	var dev, ino uint64
	if sys, ok := info.Sys().(*syscall.Stat_t); ok && sys != nil {
		dev = uint64(sys.Dev)
		ino = uint64(sys.Ino)
	}

	st.mu.Lock()
	defer st.mu.Unlock()

	if st.db != nil && st.path == path && st.dev == dev && st.ino == ino {
		return st.db, nil
	}
	if st.db != nil {
		_ = st.db.Close()
		st.db = nil
		st.path = ""
		st.dev = 0
		st.ino = 0
	}

	dsn := fmt.Sprintf("file:%s?mode=ro&_busy_timeout=5000", filepath.ToSlash(path))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(0)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	st.db = db
	st.path = path
	st.dev = dev
	st.ino = ino
	return db, nil
}
