package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/migrate"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func main() {
	dumpPath := flag.String("dump", "", "path to Cattr mysqldump .sql file")
	screenshotsDir := flag.String("screenshots", "", "path to Cattr storage/app/screenshots directory")
	dbPath := flag.String("db", "./data/keeper.db", "target Everyday Keeper SQLite DB path")
	assetsDir := flag.String("assets", "./data/assets", "target Everyday Keeper CAS assets directory")
	deviceID := flag.String("device", "cattr-legacy", "device_id for migrated records")
	coreTZ := flag.String("core-tz", "UTC", "Cattr settings core.timezone (for time_intervals)")
	appTZ := flag.String("app-tz", "UTC", "Cattr Laravel APP_TIMEZONE (for tracked_applications)")
	userID := flag.Int64("user-id", 0, "optional Cattr user_id filter (0 = all)")
	dryRun := flag.Bool("dry-run", false, "validate and compute reconciliation stats without writing")
	flag.Parse()

	if *dumpPath == "" {
		fmt.Fprintln(os.Stderr, "error: --dump path is required")
		os.Exit(1)
	}

	var db *sqlite.DB
	var store *assets.Store
	var err error
	if !*dryRun {
		db, err = sqlite.Open(*dbPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open db: %v\n", err)
			os.Exit(1)
		}
		defer db.Close()

		store, err = assets.NewStore(*assetsDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open asset store: %v\n", err)
			os.Exit(1)
		}
	}

	report, err := migrate.MigrateCattrDump(context.Background(), db, store, migrate.Options{
		DumpPath:       *dumpPath,
		ScreenshotsDir: *screenshotsDir,
		DeviceID:       *deviceID,
		CoreTZ:         *coreTZ,
		AppTZ:          *appTZ,
		UserIDFilter:   *userID,
		DryRun:         *dryRun,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "migration failed: %v\n", err)
		os.Exit(1)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(report)
}
