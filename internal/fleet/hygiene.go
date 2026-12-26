package fleet

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func dirSizeBytes(ctx context.Context, runner CmdRunner, path string) int64 {
	if _, err := os.Stat(path); err != nil {
		return 0
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	out, _, err := runner.Run(cctx, "du", nil, "-sb", path)
	cancel()
	if err == nil {
		fields := strings.Fields(strings.TrimSpace(out))
		if len(fields) > 0 {
			if n, perr := strconv.ParseInt(fields[0], 10, 64); perr == nil {
				return n
			}
		}
	}
	var total int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, werr error) error {
		if werr != nil {
			return nil
		}
		if info != nil && !info.IsDir() && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func formatMiB(bytes int64) string {
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1024*1024))
}

// RunHygiene performs host-native hub health inspection (cache, logs, SQLite WAL/freelist)
// and, when dryRun is false, triggers safe DB maintenance (rollup, raw_json trim, incremental vacuum).
func (s *Service) RunHygiene(ctx context.Context, actor string, dryRun bool) (HygieneResult, error) {
	if strings.TrimSpace(actor) == "" {
		actor = "keeper"
	}
	started := time.Now().UTC()
	res := HygieneResult{
		DryRun:    dryRun,
		StartedAt: started.UnixMilli(),
		Actions:   make([]HygieneAction, 0, 4),
	}
	allOK := true

	// 1) Report /srv/mek/cache and ~/.cache/go-build sizes.
	home, herr := os.UserHomeDir()
	if herr != nil || home == "" {
		home = "/home/mekli"
	}
	mekCache := "/srv/mek/cache"
	goBuildCache := filepath.Join(home, ".cache", "go-build")
	mekCacheSize := dirSizeBytes(ctx, s.store.Runner(), mekCache)
	userGoBuildSize := dirSizeBytes(ctx, s.store.Runner(), goBuildCache)
	res.Actions = append(res.Actions, HygieneAction{
		ID:     "cache-size",
		DryRun: dryRun,
		OK:     true,
		Output: fmt.Sprintf("%s=%s (%d B), %s=%s (%d B)",
			mekCache, formatMiB(mekCacheSize), mekCacheSize,
			goBuildCache, formatMiB(userGoBuildSize), userGoBuildSize),
	})

	// 2) Report /srv/mek/logs volume.
	logsDir := "/srv/mek/logs"
	logsSize := dirSizeBytes(ctx, s.store.Runner(), logsDir)
	res.Actions = append(res.Actions, HygieneAction{
		ID:     "logs-size",
		DryRun: dryRun,
		OK:     true,
		Output: fmt.Sprintf("%s=%s (%d B)", logsDir, formatMiB(logsSize), logsSize),
	})

	// 3) Inspect keeper.db file/WAL/freelist status.
	dbAction := HygieneAction{
		ID:     "sqlite-status",
		DryRun: dryRun,
		OK:     true,
	}
	if s.db != nil {
		dbPath := s.db.Path()
		var dbSize, walSize int64
		if fi, err := os.Stat(dbPath); err == nil {
			dbSize = fi.Size()
		}
		if fi, err := os.Stat(dbPath + "-wal"); err == nil {
			walSize = fi.Size()
		}
		var pageSize, pageCount, freelist, autoVac int64
		_ = s.db.Read().QueryRowContext(ctx, `PRAGMA page_size`).Scan(&pageSize)
		_ = s.db.Read().QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pageCount)
		_ = s.db.Read().QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&freelist)
		_ = s.db.Read().QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&autoVac)
		dbAction.Output = fmt.Sprintf("db=%s (%s), wal=%s, auto_vacuum=%d, freelist_pages=%d (%s)",
			dbPath, formatMiB(dbSize), formatMiB(walSize), autoVac, freelist, formatMiB(freelist*pageSize))
	} else {
		dbAction.Output = "sqlite handle not attached"
	}
	res.Actions = append(res.Actions, dbAction)

	// 4) Run safe SQLite maintenance (rollup + raw_json trim + incremental_vacuum + optimize).
	maintAction := HygieneAction{
		ID:      "sqlite-maintenance",
		Command: "RunMaintenance(default policy)",
		DryRun:  dryRun,
		OK:      true,
	}
	if dryRun {
		maintAction.Output = "dry-run: would run metric rollup, energy raw_json trim (>7d), PRAGMA incremental_vacuum, and PRAGMA optimize"
	} else if s.db == nil {
		maintAction.Output = "skipped: sqlite handle not attached"
	} else {
		rep, err := s.db.RunMaintenance(ctx, sqlite.DefaultMaintenancePolicy())
		if err != nil {
			maintAction.OK = false
			maintAction.Error = err.Error()
			allOK = false
		} else {
			maintAction.Output = fmt.Sprintf("rollup_5m=%d pruned_raw=%d rollup_1h=%d pruned_5m=%d trimmed_raw_json=(ac:%d meter:%d weather:%d)",
				rep.Rollup5mInserted, rep.RawMetricsPruned, rep.Rollup1hInserted, rep.Rollup5mPruned,
				rep.AcRawTrimmed, rep.MeterRawTrimmed, rep.WeatherRawTrim)
		}
	}
	res.Actions = append(res.Actions, maintAction)

	res.OK = allOK
	var outParts []string
	for _, a := range res.Actions {
		if strings.TrimSpace(a.Output) != "" {
			outParts = append(outParts, a.ID+": "+strings.TrimSpace(a.Output))
		}
		if a.Error != "" {
			outParts = append(outParts, a.ID+" error: "+a.Error)
		}
	}
	res.Output = strings.Join(outParts, "\n")
	res.FinishedAt = time.Now().UTC().UnixMilli()
	s.store.RecordAudit(actor, "storage.hygiene", "hub-native-hygiene", res.OK, res.Output)
	return res, nil
}
