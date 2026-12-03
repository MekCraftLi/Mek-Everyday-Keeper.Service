package migrate

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/id"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

type Options struct {
	DumpPath       string
	ScreenshotsDir string
	DeviceID       string
	CoreTZ         string // Cattr settings core.timezone (used by time_intervals)
	AppTZ          string // Cattr Laravel APP_TIMEZONE (used by tracked_applications)
	UserIDFilter   int64  // 0 = migrate all active users' rows
	DryRun         bool
}

type Report struct {
	DryRun               bool  `json:"dry_run"`
	ProjectsLoaded       int   `json:"projects_loaded"`
	TasksLoaded          int   `json:"tasks_loaded"`
	IntervalsActive      int   `json:"intervals_active"`
	IntervalsSoftDeleted int   `json:"intervals_soft_deleted"`
	TotalDurationMs      int64 `json:"total_duration_ms"`
	SessionsImported     int64 `json:"sessions_imported"`
	WindowEventsBuilt    int   `json:"window_events_built"`
	WindowEventsImported int64 `json:"window_events_imported"`
	ScreenshotsFound     int   `json:"screenshots_found"`
	ScreenshotsImported  int   `json:"screenshots_imported"`
	ScreenshotsDeduped   int   `json:"screenshots_deduped"`
	BytesSavedByCAS      int64 `json:"bytes_saved_by_cas"`
}

type cattrProject struct {
	ID      int64
	Name    string
	Deleted bool
}

type cattrTask struct {
	ID        int64
	ProjectID int64
	Name      string
	Deleted   bool
}

type cattrInterval struct {
	ID           int64
	TaskID       int64
	UserID       int64
	StartAtMs    int64
	EndAtMs      int64
	IsManual     bool
	ActivityFill *int
	Deleted      bool
}

type cattrTrackedApp struct {
	ID             int64
	Title          string
	Executable     string
	TimeIntervalID int64
	UserID         int64
	CreatedAtMs    int64
	Deleted        bool
}

// MigrateCattrDump parses a Cattr mysqldump .sql file + screenshots/ directory
// and losslessly migrates active records into the Everyday Keeper SQLite DB and CAS store.
func MigrateCattrDump(ctx context.Context, db *sqlite.DB, assetStore *assets.Store, opts Options) (Report, error) {
	if opts.DeviceID == "" {
		opts.DeviceID = "cattr-legacy"
	}
	coreLoc, err := loadTZ(opts.CoreTZ)
	if err != nil {
		return Report{}, fmt.Errorf("invalid core_tz %q: %w", opts.CoreTZ, err)
	}
	appLoc, err := loadTZ(opts.AppTZ)
	if err != nil {
		return Report{}, fmt.Errorf("invalid app_tz %q: %w", opts.AppTZ, err)
	}

	f, err := os.Open(opts.DumpPath)
	if err != nil {
		return Report{}, fmt.Errorf("open dump: %w", err)
	}
	defer f.Close()

	projects := make(map[int64]cattrProject)
	tasks := make(map[int64]cattrTask)
	var intervals []cattrInterval
	appsByInterval := make(map[int64][]cattrTrackedApp)

	var report Report
	report.DryRun = opts.DryRun

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(strings.ToUpper(line), "INSERT INTO ") {
			continue
		}
		table, cols, tuples, ok := parseInsertStatement(line)
		if !ok {
			continue
		}
		switch table {
		case "projects":
			for _, row := range tuples {
				p := decodeProject(cols, row)
				if !p.Deleted && p.ID > 0 {
					projects[p.ID] = p
				}
			}
		case "tasks":
			for _, row := range tuples {
				t := decodeTask(cols, row)
				if !t.Deleted && t.ID > 0 {
					tasks[t.ID] = t
				}
			}
		case "time_intervals":
			for _, row := range tuples {
				iv := decodeInterval(cols, row, coreLoc)
				if iv.ID == 0 {
					continue
				}
				if iv.Deleted {
					report.IntervalsSoftDeleted++
					continue
				}
				if opts.UserIDFilter > 0 && iv.UserID != opts.UserIDFilter {
					continue
				}
				intervals = append(intervals, iv)
			}
		case "tracked_applications":
			for _, row := range tuples {
				app := decodeTrackedApp(cols, row, appLoc)
				if app.ID == 0 || app.Deleted || app.TimeIntervalID == 0 {
					continue
				}
				if opts.UserIDFilter > 0 && app.UserID != opts.UserIDFilter {
					continue
				}
				appsByInterval[app.TimeIntervalID] = append(appsByInterval[app.TimeIntervalID], app)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return Report{}, fmt.Errorf("scan dump: %w", err)
	}

	report.ProjectsLoaded = len(projects)
	report.TasksLoaded = len(tasks)
	report.IntervalsActive = len(intervals)

	sort.Slice(intervals, func(i, j int) bool {
		return intervals[i].StartAtMs < intervals[j].StartAtMs
	})

	sessions := make([]model.Session, 0, len(intervals))
	windowEvents := make([]model.WindowEvent, 0, len(intervals))

	for _, iv := range intervals {
		if iv.EndAtMs > iv.StartAtMs {
			report.TotalDurationMs += iv.EndAtMs - iv.StartAtMs
		}
		t := tasks[iv.TaskID]
		p := projects[t.ProjectID]
		title := t.Name
		if title == "" {
			title = fmt.Sprintf("Task #%d", iv.TaskID)
		}
		endAt := iv.EndAtMs
		var tags []string
		if iv.IsManual {
			tags = append(tags, "manual")
		}
		sessions = append(sessions, model.Session{
			ID:      id.NewULIDAt(iv.StartAtMs),
			Project: p.Name,
			Title:   title,
			Tags:    tags,
			StartAt: iv.StartAtMs,
			EndAt:   &endAt,
			Note:    fmt.Sprintf("cattr_interval_id=%d", iv.ID),
			Source:  "cattr_import",
		})

		// Reconstruct contiguous window_events from point-in-time tracked_applications.
		apps := appsByInterval[iv.ID]
		sort.Slice(apps, func(i, j int) bool {
			return apps[i].CreatedAtMs < apps[j].CreatedAtMs
		})
		for idx, app := range apps {
			startMs := app.CreatedAtMs
			if startMs < iv.StartAtMs {
				startMs = iv.StartAtMs
			}
			endMs := iv.EndAtMs
			if idx+1 < len(apps) && apps[idx+1].CreatedAtMs < endMs {
				endMs = apps[idx+1].CreatedAtMs
			}
			if endMs <= startMs {
				continue
			}
			windowEvents = append(windowEvents, model.WindowEvent{
				ID:          id.NewULIDAt(startMs),
				DeviceID:    opts.DeviceID,
				StartAt:     startMs,
				EndAt:       endMs,
				DurationMs:  endMs - startMs,
				ProcessName: extractProcessName(app.Executable),
				ExePath:     app.Executable,
				WindowTitle: app.Title,
				ActivityPct: iv.ActivityFill,
				Metadata:    json.RawMessage(fmt.Sprintf(`{"cattr_interval_id":%d,"cattr_app_id":%d}`, iv.ID, app.ID)),
			})
		}
	}

	report.WindowEventsBuilt = len(windowEvents)

	if !opts.DryRun {
		dev := &model.Device{
			ID:         opts.DeviceID,
			Name:       opts.DeviceID,
			OS:         "windows",
			LastSeenAt: time.Now().UTC().UnixMilli(),
		}
		ae, as, err := db.IngestEvents(ctx, dev, windowEvents, sessions)
		if err != nil {
			return report, fmt.Errorf("ingest migrated events/sessions: %w", err)
		}
		report.WindowEventsImported = ae
		report.SessionsImported = as
	}

	// Migrate Cattr screenshots: screenshots/<sha256(interval_id)>.jpg (skipping thumbs/).
	if opts.ScreenshotsDir != "" {
		seenHashes := make(map[string]int64)
		for _, iv := range intervals {
			hashName := sha256String(strconv.FormatInt(iv.ID, 10)) + ".jpg"
			srcPath := filepath.Join(opts.ScreenshotsDir, hashName)
			fi, err := os.Stat(srcPath)
			if err != nil || fi.IsDir() || fi.Size() <= 0 {
				continue
			}
			report.ScreenshotsFound++

			if opts.DryRun {
				contentSHA, err := hashFile(srcPath)
				if err == nil {
					if _, dup := seenHashes[contentSHA]; dup {
						report.ScreenshotsDeduped++
						report.BytesSavedByCAS += fi.Size()
					} else {
						seenHashes[contentSHA] = fi.Size()
					}
				}
				continue
			}

			sf, err := os.Open(srcPath)
			if err != nil {
				continue
			}
			assetID := id.NewULIDAt(iv.EndAtMs)
			var alreadyImported bool
			writeRes, wErr := assetStore.WriteStream(
				sf,
				assetID,
				"image/jpeg",
				iv.EndAtMs,
				"",
				func(shaHex string) (string, error) {
					existing, fErr := db.FindAssetBySHA256(ctx, shaHex)
					if fErr != nil || existing == nil {
						return "", fErr
					}
					if existing.DeviceID == opts.DeviceID && existing.CapturedAt == iv.EndAtMs {
						alreadyImported = true
					}
					return existing.FilePath, nil
				},
			)
			_ = sf.Close()
			if wErr != nil {
				return report, fmt.Errorf("migrate screenshot interval %d: %w", iv.ID, wErr)
			}
			if alreadyImported {
				continue
			}

			if writeRes.Deduplicated {
				report.ScreenshotsDeduped++
				report.BytesSavedByCAS += writeRes.SizeBytes
			}

			meta := json.RawMessage(fmt.Sprintf(`{"cattr_interval_id":%d,"source":"cattr_import"}`, iv.ID))
			if _, err := db.InsertAsset(ctx, model.Asset{
				ID:               assetID,
				Kind:             "screenshot",
				DeviceID:         opts.DeviceID,
				SHA256:           writeRes.SHA256,
				MimeType:         "image/jpeg",
				SizeBytes:        writeRes.SizeBytes,
				FilePath:         writeRes.RelPath,
				StorageTier:      "hot",
				CompressionCodec: "none",
				CapturedAt:       iv.EndAtMs,
				Metadata:         meta,
			}); err != nil {
				return report, fmt.Errorf("insert migrated asset %d: %w", iv.ID, err)
			}
			report.ScreenshotsImported++
		}
	}

	return report, nil
}

func loadTZ(tz string) (*time.Location, error) {
	if strings.TrimSpace(tz) == "" || strings.EqualFold(tz, "UTC") {
		return time.UTC, nil
	}
	return time.LoadLocation(tz)
}

func parseCattrTimestamp(raw string, loc *time.Location) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "NULL") {
		return 0
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return t.UTC().UnixMilli()
		}
	}
	return 0
}

func extractProcessName(exe string) string {
	exe = strings.TrimSpace(exe)
	if exe == "" {
		return "unknown"
	}
	exe = strings.ReplaceAll(exe, `\`, "/")
	base := filepath.Base(exe)
	if base == "" || base == "." {
		return exe
	}
	return base
}

func sha256String(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func hashFile(path string) (string, error) {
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

// parseInsertStatement parses `INSERT INTO `table` (`c1`,`c2`) VALUES (...),(...);` lines.
func parseInsertStatement(line string) (table string, cols []string, tuples [][]string, ok bool) {
	upper := strings.ToUpper(line)
	valIdx := strings.Index(upper, " VALUES ")
	if valIdx < 0 {
		return "", nil, nil, false
	}
	header := strings.TrimSpace(line[len("INSERT INTO "):valIdx])
	valuesPart := strings.TrimRight(strings.TrimSpace(line[valIdx+len(" VALUES "):]), ";")

	if lp := strings.Index(header, "("); lp > 0 {
		table = strings.Trim(strings.TrimSpace(header[:lp]), "`\"")
		rp := strings.LastIndex(header, ")")
		if rp > lp {
			for _, c := range strings.Split(header[lp+1:rp], ",") {
				cols = append(cols, strings.Trim(strings.TrimSpace(c), "`\""))
			}
		}
	} else {
		table = strings.Trim(header, "`\"")
	}

	tuples = parseValueTuples(valuesPart)
	return table, cols, tuples, table != "" && len(tuples) > 0
}

func parseValueTuples(s string) [][]string {
	var tuples [][]string
	var cur []string
	var buf strings.Builder
	inTuple := false
	inQuote := false
	escaped := false

	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inQuote {
			if escaped {
				buf.WriteByte(ch)
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '\'' {
				if i+1 < len(s) && s[i+1] == '\'' {
					buf.WriteByte('\'')
					i++
					continue
				}
				inQuote = false
				continue
			}
			buf.WriteByte(ch)
			continue
		}

		switch ch {
		case '\'':
			inQuote = true
		case '(':
			if !inTuple {
				inTuple = true
				cur = nil
				buf.Reset()
			}
		case ',':
			if inTuple {
				cur = append(cur, strings.TrimSpace(buf.String()))
				buf.Reset()
			}
		case ')':
			if inTuple {
				cur = append(cur, strings.TrimSpace(buf.String()))
				tuples = append(tuples, cur)
				inTuple = false
				buf.Reset()
			}
		default:
			if inTuple {
				buf.WriteByte(ch)
			}
		}
	}
	return tuples
}

func colIndex(cols []string, name string, fallback int) int {
	for i, c := range cols {
		if strings.EqualFold(c, name) {
			return i
		}
	}
	return fallback
}

func fieldAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	if strings.EqualFold(row[idx], "NULL") {
		return ""
	}
	return row[idx]
}

func decodeProject(cols, row []string) cattrProject {
	idVal, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "id", 0)), 10, 64)
	return cattrProject{
		ID:      idVal,
		Name:    fieldAt(row, colIndex(cols, "name", 1)),
		Deleted: fieldAt(row, colIndex(cols, "deleted_at", -1)) != "",
	}
}

func decodeTask(cols, row []string) cattrTask {
	idVal, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "id", 0)), 10, 64)
	pid, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "project_id", 1)), 10, 64)
	return cattrTask{
		ID:        idVal,
		ProjectID: pid,
		Name:      fieldAt(row, colIndex(cols, "task_name", 2)),
		Deleted:   fieldAt(row, colIndex(cols, "deleted_at", -1)) != "",
	}
}

func decodeInterval(cols, row []string, loc *time.Location) cattrInterval {
	idVal, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "id", 0)), 10, 64)
	taskID, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "task_id", 1)), 10, 64)
	userID, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "user_id", 2)), 10, 64)
	startMs := parseCattrTimestamp(fieldAt(row, colIndex(cols, "start_at", 3)), loc)
	endMs := parseCattrTimestamp(fieldAt(row, colIndex(cols, "end_at", 4)), loc)
	isManual := fieldAt(row, colIndex(cols, "is_manual", -1)) == "1"
	var actPtr *int
	if actRaw := fieldAt(row, colIndex(cols, "activity_fill", -1)); actRaw != "" {
		if n, err := strconv.Atoi(actRaw); err == nil {
			actPtr = &n
		}
	}
	return cattrInterval{
		ID:           idVal,
		TaskID:       taskID,
		UserID:       userID,
		StartAtMs:    startMs,
		EndAtMs:      endMs,
		IsManual:     isManual,
		ActivityFill: actPtr,
		Deleted:      fieldAt(row, colIndex(cols, "deleted_at", -1)) != "",
	}
}

func decodeTrackedApp(cols, row []string, loc *time.Location) cattrTrackedApp {
	idVal, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "id", 0)), 10, 64)
	tiID, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "time_interval_id", 3)), 10, 64)
	userID, _ := strconv.ParseInt(fieldAt(row, colIndex(cols, "user_id", 4)), 10, 64)
	return cattrTrackedApp{
		ID:             idVal,
		Title:          fieldAt(row, colIndex(cols, "title", 1)),
		Executable:     fieldAt(row, colIndex(cols, "executable", 2)),
		TimeIntervalID: tiID,
		UserID:         userID,
		CreatedAtMs:    parseCattrTimestamp(fieldAt(row, colIndex(cols, "created_at", 5)), loc),
		Deleted:        fieldAt(row, colIndex(cols, "deleted_at", -1)) != "",
	}
}
