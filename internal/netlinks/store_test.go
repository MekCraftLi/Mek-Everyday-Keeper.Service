package netlinks

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func createTestMetricsDB(t *testing.T, dir string, linkID string, ts int64) string {
	t.Helper()
	dbPath := filepath.Join(dir, "metrics.db")
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	_, err = db.Exec(`
		CREATE TABLE probe_samples (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL,
			link_id TEXT NOT NULL,
			up INTEGER NOT NULL,
			icmp_rtt_ms REAL, tcp_rtt_ms REAL, icmp_p95_ms REAL, icmp_jitter_ms REAL,
			loss_pct REAL, rx_bps REAL, tx_bps REAL
		);
		CREATE TABLE bench_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL, link_id TEXT NOT NULL, duration_sec INTEGER NOT NULL,
			tx_mbps REAL, rx_mbps REAL, retransmits INTEGER, jitter_ms REAL, rtt_ms REAL,
			ok INTEGER NOT NULL, error TEXT DEFAULT ''
		);
		CREATE TABLE events (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			ts INTEGER NOT NULL, level TEXT NOT NULL, link_id TEXT NOT NULL,
			category TEXT NOT NULL, message TEXT NOT NULL, detail_json TEXT DEFAULT '{}'
		);
		INSERT INTO probe_samples(ts, link_id, up, icmp_rtt_ms, loss_pct, rx_bps, tx_bps)
		VALUES (?, ?, 1, 12.5, 0.0, 1000000, 2000000);
	`, ts, linkID)
	if err != nil {
		t.Fatalf("init db: %v", err)
	}
	return dbPath
}

func TestStoreReusesPoolAndReopensOnPathChange(t *testing.T) {
	st := NewStore()
	defer st.Close()

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	now := time.Now().Unix()
	createTestMetricsDB(t, dir1, "fastp2p", now-10)
	createTestMetricsDB(t, dir2, "relay", now-10)

	db1, err := st.OpenReadOnly(dir1)
	if err != nil {
		t.Fatalf("OpenReadOnly dir1: %v", err)
	}
	db1Again, err := st.OpenReadOnly(dir1)
	if err != nil || db1Again != db1 {
		t.Fatalf("expected pooled handle reuse, got %p vs %p err=%v", db1, db1Again, err)
	}

	// Switching dir must reopen cleanly against new DB.
	series := st.GetSeries(context.Background(), dir2, "1h", time.Unix(now, 0))
	if !series.Available || len(series.Links) != 1 || series.Links[0].LinkID != "relay" {
		t.Fatalf("unexpected series from dir2: %+v", series)
	}

	// Replacing file via rename (new inode) must also reopen cleanly.
	dir3 := t.TempDir()
	createTestMetricsDB(t, dir3, "tailscale", now-5)
	_ = os.Rename(filepath.Join(dir3, "metrics.db"), filepath.Join(dir2, "metrics.db"))
	series2 := st.GetSeries(context.Background(), dir2, "1h", time.Unix(now, 0))
	if !series2.Available || len(series2.Links) != 1 || series2.Links[0].LinkID != "tailscale" {
		t.Fatalf("expected reopen on inode change, got %+v", series2)
	}
}
