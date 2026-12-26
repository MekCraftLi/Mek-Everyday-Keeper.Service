package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

type SummaryBucket struct {
	Key        string `json:"key"`
	DurationMs int64  `json:"duration_ms"`
	EventCount int64  `json:"event_count"`
}

type MetricBucket struct {
	BucketTS int64   `json:"bucket_ts"`
	Min      float64 `json:"min"`
	Max      float64 `json:"max"`
	Avg      float64 `json:"avg"`
	Count    int64   `json:"count"`
}

type AssetWithAnnotations struct {
	model.Asset
	Annotations []model.Annotation `json:"annotations,omitempty"`
}

func (db *DB) QueryWindowEventsRange(ctx context.Context, fromMs, toMs int64, deviceID string) ([]model.WindowEvent, error) {
	query := `
		SELECT id, device_id, start_at, end_at, duration_ms, process_name,
		       COALESCE(exe_path, ''), COALESCE(window_title, ''),
		       COALESCE(domain, ''), COALESCE(url, ''), COALESCE(document, ''),
		       is_idle, in_meeting, activity_pct, COALESCE(auto_tags, ''), COALESCE(metadata, '')
		FROM window_events
		WHERE end_at >= ? AND start_at <= ?
	`
	args := []any{fromMs, toMs}
	if deviceID != "" {
		query += ` AND device_id = ?`
		args = append(args, deviceID)
	}
	query += ` ORDER BY start_at ASC, end_at ASC`

	rows, err := db.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.WindowEvent, 0)
	for rows.Next() {
		var ev model.WindowEvent
		var isIdle, inMeeting int
		var autoTagsStr, metaStr string
		if err := rows.Scan(
			&ev.ID, &ev.DeviceID, &ev.StartAt, &ev.EndAt, &ev.DurationMs, &ev.ProcessName,
			&ev.ExePath, &ev.WindowTitle, &ev.Domain, &ev.URL, &ev.Document,
			&isIdle, &inMeeting, &ev.ActivityPct, &autoTagsStr, &metaStr,
		); err != nil {
			return nil, err
		}
		ev.IsIdle = isIdle != 0
		ev.InMeeting = inMeeting != 0
		if autoTagsStr != "" {
			_ = json.Unmarshal([]byte(autoTagsStr), &ev.AutoTags)
		}
		if metaStr != "" {
			ev.Metadata = json.RawMessage(metaStr)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (db *DB) ListDevices(ctx context.Context) ([]model.Device, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT id, name, os, last_seen_at
		FROM devices
		ORDER BY last_seen_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.Device, 0)
	for rows.Next() {
		var d model.Device
		if err := rows.Scan(&d.ID, &d.Name, &d.OS, &d.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type DeviceLiveSignal struct {
	LastEventAt     int64
	LastProcess     string
	LastTitle       string
	LastDocument    string
	LastDomain      string
	LastIsIdle      bool
	LastInMeeting   bool
	LastActivityPct int
	LastMetricAt    int64
	CpuPct          *float64
	MemPct          *float64
	TempC           *float64
	Load1           *float64
	DiskPct         *float64
	BatteryPct      *float64
	BatteryCharging *float64
	BatteryTempC    *float64
}

func (db *DB) QueryDeviceLiveSignals(ctx context.Context, deviceIDs []string) (map[string]DeviceLiveSignal, error) {
	out := make(map[string]DeviceLiveSignal, len(deviceIDs))
	for _, id := range deviceIDs {
		var sig DeviceLiveSignal
		var actPct sql.NullInt64
		err := db.readDB.QueryRowContext(ctx, `
			SELECT process_name, COALESCE(window_title,''), COALESCE(document,''), COALESCE(domain,''),
			       end_at, is_idle, in_meeting, activity_pct
			FROM window_events
			WHERE device_id = ?
			ORDER BY end_at DESC
			LIMIT 1
		`, id).Scan(
			&sig.LastProcess, &sig.LastTitle, &sig.LastDocument, &sig.LastDomain,
			&sig.LastEventAt, &sig.LastIsIdle, &sig.LastInMeeting, &actPct,
		)
		if err == nil && actPct.Valid {
			sig.LastActivityPct = int(actPct.Int64)
		}

		var lastSeen sql.NullInt64
		if err := db.readDB.QueryRowContext(ctx, `SELECT last_seen_at FROM devices WHERE id = ?`, id).Scan(&lastSeen); err == nil && lastSeen.Valid {
			sig.LastMetricAt = lastSeen.Int64
		}

		for _, metricName := range []string{
			"cpu.usage_pct", "mem.usage_pct", "thermal.temp_c", "cpu.load1", "disk.usage_pct",
			"battery.level_pct", "battery.charging", "battery.temp_c",
		} {
			var val float64
			var ts int64
			err := db.readDB.QueryRowContext(ctx, `
				SELECT value, ts FROM metric_samples
				WHERE device_id = ? AND metric = ?
				ORDER BY ts DESC LIMIT 1
			`, id, metricName).Scan(&val, &ts)
			if err == nil {
				if ts > sig.LastMetricAt {
					sig.LastMetricAt = ts
				}
				v := val
				switch metricName {
				case "cpu.usage_pct":
					sig.CpuPct = &v
				case "mem.usage_pct":
					sig.MemPct = &v
				case "thermal.temp_c":
					sig.TempC = &v
				case "cpu.load1":
					sig.Load1 = &v
				case "disk.usage_pct":
					sig.DiskPct = &v
				case "battery.level_pct":
					sig.BatteryPct = &v
				case "battery.charging":
					sig.BatteryCharging = &v
				case "battery.temp_c":
					sig.BatteryTempC = &v
				}
			}
		}
		out[id] = sig
	}
	return out, nil
}

func (db *DB) QuerySummary(ctx context.Context, fromMs, toMs int64, groupBy, deviceID string) ([]SummaryBucket, error) {
	devClause := ""
	devArgs := []any{fromMs, toMs}
	if deviceID != "" {
		devClause = " AND device_id = ?"
		devArgs = append(devArgs, deviceID)
	}
	switch strings.ToLower(groupBy) {
	case "", "process", "app":
		return db.queryWindowSummaryArgs(ctx, `
			SELECT process_name, SUM(duration_ms), COUNT(1)
			FROM window_events
			WHERE end_at >= ? AND start_at <= ? AND is_idle = 0`+devClause+`
			GROUP BY process_name
			ORDER BY SUM(duration_ms) DESC
		`, devArgs...)
	case "domain":
		return db.queryWindowSummaryArgs(ctx, `
			SELECT COALESCE(NULLIF(domain, ''), process_name), SUM(duration_ms), COUNT(1)
			FROM window_events
			WHERE end_at >= ? AND start_at <= ? AND is_idle = 0`+devClause+`
			GROUP BY COALESCE(NULLIF(domain, ''), process_name)
			ORDER BY SUM(duration_ms) DESC
		`, devArgs...)
	case "document":
		return db.queryWindowSummaryArgs(ctx, `
			SELECT COALESCE(NULLIF(document, ''), NULLIF(domain, ''), process_name), SUM(duration_ms), COUNT(1)
			FROM window_events
			WHERE end_at >= ? AND start_at <= ? AND is_idle = 0`+devClause+`
			GROUP BY COALESCE(NULLIF(document, ''), NULLIF(domain, ''), process_name)
			ORDER BY SUM(duration_ms) DESC
		`, devArgs...)
	case "hour":
		return db.queryWindowSummaryArgs(ctx, `
			SELECT strftime('%Y-%m-%dT%H:00Z', start_at / 1000, 'unixepoch') AS hr, SUM(duration_ms), COUNT(1)
			FROM window_events
			WHERE end_at >= ? AND start_at <= ? AND is_idle = 0`+devClause+`
			GROUP BY hr
			ORDER BY hr ASC
		`, devArgs...)
	case "project":
		return db.queryWindowSummaryArgs(ctx, `
			SELECT COALESCE(NULLIF(project, ''), '(unassigned)'),
			       SUM(COALESCE(end_at, CAST(strftime('%s','now') AS INTEGER) * 1000) - start_at),
			       COUNT(1)
			FROM sessions
			WHERE COALESCE(end_at, CAST(strftime('%s','now') AS INTEGER) * 1000) >= ? AND start_at <= ?
			GROUP BY COALESCE(NULLIF(project, ''), '(unassigned)')
			ORDER BY 2 DESC
		`, fromMs, toMs)
	default:
		return nil, fmt.Errorf("unsupported group_by %q (supported: process, domain, document, project, hour)", groupBy)
	}
}

type OverviewStats struct {
	ActiveMs        int64   `json:"active_ms"`
	IdleMs          int64   `json:"idle_ms"`
	MeetingMs       int64   `json:"meeting_ms"`
	AvgActivityPct  float64 `json:"avg_activity_pct"`
	EventCount      int64   `json:"event_count"`
	ScreenshotCount int64   `json:"screenshot_count"`
	SessionCount    int64   `json:"session_count"`
	JournalCount    int64   `json:"journal_count"`
}

func (db *DB) QueryOverview(ctx context.Context, fromMs, toMs int64, deviceID string) (OverviewStats, error) {
	var st OverviewStats
	evQ := `
		SELECT
			COALESCE(SUM(CASE WHEN is_idle = 0 THEN duration_ms ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN is_idle = 1 THEN duration_ms ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN in_meeting = 1 THEN duration_ms ELSE 0 END), 0),
			COALESCE(AVG(CASE WHEN activity_pct IS NOT NULL AND is_idle = 0 THEN activity_pct END), 0),
			COUNT(1)
		FROM window_events
		WHERE end_at >= ? AND start_at <= ?
	`
	evArgs := []any{fromMs, toMs}
	if deviceID != "" {
		evQ += ` AND device_id = ?`
		evArgs = append(evArgs, deviceID)
	}
	err := db.readDB.QueryRowContext(ctx, evQ, evArgs...).Scan(&st.ActiveMs, &st.IdleMs, &st.MeetingMs, &st.AvgActivityPct, &st.EventCount)
	if err != nil {
		return OverviewStats{}, err
	}

	assetQ := `SELECT COUNT(1) FROM assets WHERE kind = 'screenshot' AND captured_at >= ? AND captured_at <= ?`
	assetArgs := []any{fromMs, toMs}
	if deviceID != "" {
		assetQ += ` AND device_id = ?`
		assetArgs = append(assetArgs, deviceID)
	}
	if err := db.readDB.QueryRowContext(ctx, assetQ, assetArgs...).Scan(&st.ScreenshotCount); err != nil {
		return OverviewStats{}, err
	}
	if err := db.readDB.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(1) FROM sessions WHERE end_at IS NULL AND start_at <= ?) +
			(SELECT COUNT(1) FROM sessions WHERE end_at >= ? AND start_at <= ?),
			(SELECT COUNT(1) FROM journal_entries WHERE occurred_at >= ? AND occurred_at <= ?)
	`, toMs, fromMs, toMs, fromMs, toMs).Scan(&st.SessionCount, &st.JournalCount); err != nil {
		return OverviewStats{}, err
	}
	return st, nil
}

func (db *DB) QuerySessionsRange(ctx context.Context, fromMs, toMs int64, limit int) ([]model.Session, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT id, project, title, tags, start_at, end_at, note, source
		FROM (
			SELECT id, COALESCE(project, '') AS project, title, COALESCE(tags, '') AS tags, start_at, end_at, COALESCE(note, '') AS note, source
			FROM sessions
			WHERE end_at IS NULL AND start_at <= ?
			UNION ALL
			SELECT id, COALESCE(project, '') AS project, title, COALESCE(tags, '') AS tags, start_at, end_at, COALESCE(note, '') AS note, source
			FROM sessions INDEXED BY idx_sessions_end_start
			WHERE end_at >= ? AND start_at <= ?
		)
		ORDER BY start_at + 0 ASC
		LIMIT ?
	`, toMs, fromMs, toMs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Session, 0)
	for rows.Next() {
		var s model.Session
		var tagsStr string
		if err := rows.Scan(&s.ID, &s.Project, &s.Title, &tagsStr, &s.StartAt, &s.EndAt, &s.Note, &s.Source); err != nil {
			return nil, err
		}
		if tagsStr != "" {
			_ = json.Unmarshal([]byte(tagsStr), &s.Tags)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (db *DB) queryWindowSummaryArgs(ctx context.Context, q string, args ...any) ([]SummaryBucket, error) {
	rows, err := db.readDB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]SummaryBucket, 0)
	for rows.Next() {
		var b SummaryBucket
		if err := rows.Scan(&b.Key, &b.DurationMs, &b.EventCount); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (db *DB) QueryMetricsBucketed(ctx context.Context, deviceID, metric string, fromMs, toMs, stepMs int64) ([]MetricBucket, error) {
	if stepMs <= 0 {
		stepMs = 60_000
	}
	// Blend raw samples with rollup buckets (prefer raw -> 5m -> 1h when overlapping boundaries occur).
	var rawMinTS sql.NullInt64
	rawBoundQ := `SELECT MIN(ts) FROM metric_samples WHERE metric = ? AND ts >= ? AND ts <= ?`
	rawBoundArgs := []any{metric, fromMs, toMs}
	if deviceID != "" {
		rawBoundQ += ` AND device_id = ?`
		rawBoundArgs = append(rawBoundArgs, deviceID)
	}
	_ = db.readDB.QueryRowContext(ctx, rawBoundQ, rawBoundArgs...).Scan(&rawMinTS)

	type agg struct {
		min, max, sum float64
		cnt           int64
	}
	merged := make(map[int64]*agg)
	mergeBucket := func(ts int64, mn, mx, avg float64, cnt int64) {
		if cnt <= 0 {
			return
		}
		b, ok := merged[ts]
		if !ok {
			merged[ts] = &agg{min: mn, max: mx, sum: avg * float64(cnt), cnt: cnt}
			return
		}
		if mn < b.min {
			b.min = mn
		}
		if mx > b.max {
			b.max = mx
		}
		b.sum += avg * float64(cnt)
		b.cnt += cnt
	}

	// 1) Read historical rollup buckets strictly before rawMinTS (or whole window if no raw rows exist).
	rollupEnd := toMs
	if rawMinTS.Valid {
		rollupEnd = rawMinTS.Int64 - 1
	}
	if rollupEnd >= fromMs {
		for _, bms := range []int64{Bucket1hMs, Bucket5mMs} {
			rq := `
				SELECT (bucket_ts / ?) * ? AS bts, MIN(min_val), MAX(max_val),
				       SUM(avg_val * sample_cnt) / SUM(sample_cnt), SUM(sample_cnt)
				FROM metric_samples_rollup
				WHERE metric = ? AND bucket_ms = ? AND bucket_ts >= ? AND bucket_ts <= ?
			`
			rargs := []any{stepMs, stepMs, metric, bms, fromMs, rollupEnd}
			if deviceID != "" {
				rq += ` AND device_id = ?`
				rargs = append(rargs, deviceID)
			}
			rq += ` GROUP BY bts ORDER BY bts ASC`
			rows, err := db.readDB.QueryContext(ctx, rq, rargs...)
			if err != nil {
				continue
			}
			for rows.Next() {
				var bts, cnt int64
				var mn, mx, avg float64
				if err := rows.Scan(&bts, &mn, &mx, &avg, &cnt); err == nil {
					mergeBucket(bts, mn, mx, avg, cnt)
				}
			}
			_ = rows.Close()
		}
	}

	// 2) Read raw samples from metric_samples.
	query := `
		SELECT (ts / ?) * ? AS bucket_ts, MIN(value), MAX(value), AVG(value), COUNT(1)
		FROM metric_samples
		WHERE metric = ? AND ts >= ? AND ts <= ?
	`
	args := []any{stepMs, stepMs, metric, fromMs, toMs}
	if deviceID != "" {
		query += ` AND device_id = ?`
		args = append(args, deviceID)
	}
	query += ` GROUP BY bucket_ts ORDER BY bucket_ts ASC`

	rows, err := db.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var b MetricBucket
		if err := rows.Scan(&b.BucketTS, &b.Min, &b.Max, &b.Avg, &b.Count); err != nil {
			return nil, err
		}
		mergeBucket(b.BucketTS, b.Min, b.Max, b.Avg, b.Count)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	keys := make([]int64, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	out := make([]MetricBucket, 0, len(keys))
	for _, k := range keys {
		a := merged[k]
		out = append(out, MetricBucket{
			BucketTS: k,
			Min:      a.min,
			Max:      a.max,
			Avg:      a.sum / float64(a.cnt),
			Count:    a.cnt,
		})
	}
	return out, nil
}

func (db *DB) QueryAssets(ctx context.Context, kind, tier, deviceID string, fromMs, toMs int64, limit int, withAnnotations bool) ([]AssetWithAnnotations, error) {
	if limit <= 0 {
		limit = 20
	} else if limit > 5000 {
		limit = 5000
	}
	return db.queryAssetsInternal(ctx, kind, tier, deviceID, fromMs, toMs, limit, false, withAnnotations)
}

// QueryAssetsAllChronological returns all matching assets ordered oldest-first without a row limit.
func (db *DB) QueryAssetsAllChronological(ctx context.Context, kind, tier, deviceID string, fromMs, toMs int64, withAnnotations bool) ([]AssetWithAnnotations, error) {
	return db.queryAssetsInternal(ctx, kind, tier, deviceID, fromMs, toMs, 0, true, withAnnotations)
}

func (db *DB) queryAssetsInternal(ctx context.Context, kind, tier, deviceID string, fromMs, toMs int64, limit int, asc, withAnnotations bool) ([]AssetWithAnnotations, error) {
	query := assetSelectFromSQL + `
		WHERE a.captured_at >= ? AND a.captured_at <= ?
	`
	args := []any{fromMs, toMs}
	if kind != "" {
		query += ` AND a.kind = ?`
		args = append(args, kind)
	}
	if tier != "" {
		query += ` AND a.storage_tier = ?`
		args = append(args, tier)
	}
	if deviceID != "" {
		query += ` AND a.device_id = ?`
		args = append(args, deviceID)
	}
	order := "DESC"
	if asc {
		order = "ASC"
	}
	query += ` ORDER BY a.captured_at ` + order
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}

	rows, err := db.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]AssetWithAnnotations, 0)
	ids := make([]string, 0)
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		if a == nil {
			continue
		}
		out = append(out, AssetWithAnnotations{Asset: *a})
		ids = append(ids, a.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if withAnnotations && len(ids) > 0 {
		annMap, err := db.QueryAnnotationsForTargets(ctx, "asset", ids)
		if err != nil {
			return nil, err
		}
		for i := range out {
			out[i].Annotations = annMap[out[i].ID]
		}
	}
	return out, nil
}

func (db *DB) QueryAnnotationsForTargets(ctx context.Context, targetType string, targetIDs []string) (map[string][]model.Annotation, error) {
	if len(targetIDs) == 0 {
		return map[string][]model.Annotation{}, nil
	}
	placeholders := strings.Repeat("?,", len(targetIDs))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]any, 0, len(targetIDs)+1)
	args = append(args, targetType)
	for _, id := range targetIDs {
		args = append(args, id)
	}

	rows, err := db.readDB.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, target_type, target_id, kind, content, created_by, created_at
		FROM annotations
		WHERE target_type = ? AND target_id IN (%s)
		ORDER BY created_at ASC
	`, placeholders), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string][]model.Annotation)
	for rows.Next() {
		var a model.Annotation
		if err := rows.Scan(&a.ID, &a.TargetType, &a.TargetID, &a.Kind, &a.Content, &a.CreatedBy, &a.CreatedAt); err != nil {
			return nil, err
		}
		res[a.TargetID] = append(res[a.TargetID], a)
	}
	return res, rows.Err()
}

func (db *DB) StartSession(ctx context.Context, s model.Session) (model.Session, error) {
	if s.ID == "" || s.Title == "" {
		return model.Session{}, errors.New("session id and title are required")
	}
	if s.StartAt == 0 {
		s.StartAt = time.Now().UTC().UnixMilli()
	}
	if s.Source == "" {
		s.Source = "manual"
	}

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return model.Session{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	// Close any currently open session before starting a new one.
	if _, err = tx.ExecContext(ctx, `UPDATE sessions SET end_at = ? WHERE end_at IS NULL`, s.StartAt); err != nil {
		return model.Session{}, err
	}

	tags, mErr := marshalStringSlice(s.Tags)
	if mErr != nil {
		err = mErr
		return model.Session{}, err
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO sessions (id, project, title, tags, start_at, end_at, note, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, s.ID, nullableString(s.Project), s.Title, tags, s.StartAt, s.EndAt, nullableString(s.Note), s.Source); err != nil {
		return model.Session{}, err
	}

	if err = tx.Commit(); err != nil {
		return model.Session{}, err
	}
	return s, nil
}

func (db *DB) StopActiveSession(ctx context.Context, endAt int64, note string) (*model.Session, error) {
	if endAt == 0 {
		endAt = time.Now().UTC().UnixMilli()
	}
	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var s model.Session
	var tagsStr string
	err = tx.QueryRowContext(ctx, `
		SELECT id, COALESCE(project, ''), title, COALESCE(tags, ''), start_at, COALESCE(note, ''), source
		FROM sessions
		WHERE end_at IS NULL
		ORDER BY start_at DESC
		LIMIT 1
	`).Scan(&s.ID, &s.Project, &s.Title, &tagsStr, &s.StartAt, &s.Note, &s.Source)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if tagsStr != "" {
		_ = json.Unmarshal([]byte(tagsStr), &s.Tags)
	}
	if note != "" {
		if s.Note != "" {
			s.Note = s.Note + "\n" + note
		} else {
			s.Note = note
		}
	}
	s.EndAt = &endAt

	if _, err = tx.ExecContext(ctx, `UPDATE sessions SET end_at = ?, note = ? WHERE id = ?`, endAt, nullableString(s.Note), s.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (db *DB) BackfillSession(ctx context.Context, s model.Session) (model.Session, error) {
	if s.ID == "" || s.Title == "" || s.StartAt <= 0 || s.EndAt == nil || *s.EndAt <= s.StartAt {
		return model.Session{}, errors.New("backfill requires id, title, start_at, and end_at > start_at")
	}
	if s.Source == "" {
		s.Source = "away_prompt"
	}
	tags, err := marshalStringSlice(s.Tags)
	if err != nil {
		return model.Session{}, err
	}
	_, err = db.writeDB.ExecContext(ctx, `
		INSERT OR REPLACE INTO sessions (id, project, title, tags, start_at, end_at, note, source)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, s.ID, nullableString(s.Project), s.Title, tags, s.StartAt, *s.EndAt, nullableString(s.Note), s.Source)
	if err != nil {
		return model.Session{}, err
	}
	return s, nil
}

func (db *DB) DeleteSession(ctx context.Context, id string) (bool, error) {
	res, err := db.writeDB.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (db *DB) CreateJournalEntry(ctx context.Context, entry model.JournalEntry, links []model.EntityLink) (model.JournalEntry, error) {
	if entry.ID == "" || entry.BodyMD == "" {
		return model.JournalEntry{}, errors.New("journal id and body_md are required")
	}
	now := time.Now().UTC().UnixMilli()
	if entry.CreatedAt == 0 {
		entry.CreatedAt = now
	}
	if entry.UpdatedAt == 0 {
		entry.UpdatedAt = now
	}
	if entry.OccurredAt == 0 {
		entry.OccurredAt = now
	}

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return model.JournalEntry{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	tags, mErr := marshalStringSlice(entry.Tags)
	if mErr != nil {
		err = mErr
		return model.JournalEntry{}, err
	}
	if _, err = tx.ExecContext(ctx, `
		INSERT INTO journal_entries (id, title, body_md, occurred_at, created_at, updated_at, tags)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, entry.ID, nullableString(entry.Title), entry.BodyMD, entry.OccurredAt, entry.CreatedAt, entry.UpdatedAt, tags); err != nil {
		return model.JournalEntry{}, err
	}

	for _, l := range links {
		if _, err = tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entity_links (source_type, source_id, target_type, target_id)
			VALUES (?, ?, ?, ?)
		`, l.SourceType, l.SourceID, l.TargetType, l.TargetID); err != nil {
			return model.JournalEntry{}, err
		}
	}

	if err = tx.Commit(); err != nil {
		return model.JournalEntry{}, err
	}
	return entry, nil
}

func (db *DB) QueryJournalEntries(ctx context.Context, fromMs, toMs int64, limit int) ([]model.JournalEntry, error) {
	return db.QueryJournalEntriesFiltered(ctx, fromMs, toMs, "", limit)
}

func (db *DB) QueryJournalEntriesFiltered(ctx context.Context, fromMs, toMs int64, searchQuery string, limit int) ([]model.JournalEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `
		SELECT id, COALESCE(title, ''), body_md, occurred_at, created_at, updated_at, COALESCE(tags, '')
		FROM journal_entries
		WHERE occurred_at >= ? AND occurred_at <= ?
	`
	args := []any{fromMs, toMs}
	if s := strings.TrimSpace(searchQuery); s != "" {
		like := "%" + s + "%"
		q += ` AND (COALESCE(title, '') LIKE ? OR body_md LIKE ? OR COALESCE(tags, '') LIKE ?)`
		args = append(args, like, like, like)
	}
	q += ` ORDER BY occurred_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := db.readDB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.JournalEntry, 0)
	for rows.Next() {
		var e model.JournalEntry
		var tagsStr string
		if err := rows.Scan(&e.ID, &e.Title, &e.BodyMD, &e.OccurredAt, &e.CreatedAt, &e.UpdatedAt, &tagsStr); err != nil {
			return nil, err
		}
		if tagsStr != "" {
			_ = json.Unmarshal([]byte(tagsStr), &e.Tags)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (db *DB) UpdateJournalEntry(ctx context.Context, entry model.JournalEntry, links []model.EntityLink) (model.JournalEntry, bool, error) {
	if entry.ID == "" || strings.TrimSpace(entry.BodyMD) == "" {
		return model.JournalEntry{}, false, errors.New("journal id and body_md are required")
	}
	now := time.Now().UTC().UnixMilli()

	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return model.JournalEntry{}, false, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var existingCreatedAt, existingOccurredAt int64
	err = tx.QueryRowContext(ctx, `SELECT created_at, occurred_at FROM journal_entries WHERE id = ?`, entry.ID).Scan(&existingCreatedAt, &existingOccurredAt)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return model.JournalEntry{}, false, nil
	}
	if err != nil {
		return model.JournalEntry{}, false, err
	}

	entry.CreatedAt = existingCreatedAt
	if entry.OccurredAt == 0 {
		entry.OccurredAt = existingOccurredAt
	}
	entry.UpdatedAt = now

	tags, mErr := marshalStringSlice(entry.Tags)
	if mErr != nil {
		err = mErr
		return model.JournalEntry{}, false, err
	}

	if _, err = tx.ExecContext(ctx, `
		UPDATE journal_entries
		SET title = ?, body_md = ?, occurred_at = ?, updated_at = ?, tags = ?
		WHERE id = ?
	`, nullableString(entry.Title), entry.BodyMD, entry.OccurredAt, entry.UpdatedAt, tags, entry.ID); err != nil {
		return model.JournalEntry{}, false, err
	}

	if _, err = tx.ExecContext(ctx, `DELETE FROM entity_links WHERE source_type = 'journal' AND source_id = ?`, entry.ID); err != nil {
		return model.JournalEntry{}, false, err
	}
	for _, l := range links {
		if _, err = tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO entity_links (source_type, source_id, target_type, target_id)
			VALUES (?, ?, ?, ?)
		`, l.SourceType, l.SourceID, l.TargetType, l.TargetID); err != nil {
			return model.JournalEntry{}, false, err
		}
	}

	if err = tx.Commit(); err != nil {
		return model.JournalEntry{}, false, err
	}
	return entry, true, nil
}

func (db *DB) DeleteJournalEntry(ctx context.Context, id string) (bool, error) {
	if strings.TrimSpace(id) == "" {
		return false, errors.New("journal id is required")
	}
	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.ExecContext(ctx, `DELETE FROM entity_links WHERE source_type = 'journal' AND source_id = ?`, id); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM journal_entries WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (db *DB) QueryLinksBidirectional(ctx context.Context, nodeType, nodeID string) (incoming []model.EntityLink, outgoing []model.EntityLink, err error) {
	inRows, err := db.readDB.QueryContext(ctx, `
		SELECT source_type, source_id, target_type, target_id
		FROM entity_links
		WHERE target_type = ? AND target_id = ?
	`, nodeType, nodeID)
	if err != nil {
		return nil, nil, err
	}
	defer inRows.Close()
	incoming = make([]model.EntityLink, 0)
	for inRows.Next() {
		var l model.EntityLink
		if err := inRows.Scan(&l.SourceType, &l.SourceID, &l.TargetType, &l.TargetID); err != nil {
			return nil, nil, err
		}
		incoming = append(incoming, l)
	}
	if err := inRows.Err(); err != nil {
		return nil, nil, err
	}

	outRows, err := db.readDB.QueryContext(ctx, `
		SELECT source_type, source_id, target_type, target_id
		FROM entity_links
		WHERE source_type = ? AND source_id = ?
	`, nodeType, nodeID)
	if err != nil {
		return nil, nil, err
	}
	defer outRows.Close()
	outgoing = make([]model.EntityLink, 0)
	for outRows.Next() {
		var l model.EntityLink
		if err := outRows.Scan(&l.SourceType, &l.SourceID, &l.TargetType, &l.TargetID); err != nil {
			return nil, nil, err
		}
		outgoing = append(outgoing, l)
	}
	return incoming, outgoing, outRows.Err()
}

func (db *DB) QueryEntities(ctx context.Context, kind, q string, limit int) ([]model.Entity, error) {
	if limit <= 0 {
		limit = 200
	} else if limit > 2000 {
		limit = 2000
	}
	query := `
		SELECT id, kind, device_id, external_key, data_hash, data_json, updated_at
		FROM entities
		WHERE 1=1
	`
	args := make([]any, 0, 3)
	if kind != "" {
		query += ` AND kind = ?`
		args = append(args, kind)
	}
	if q != "" {
		query += ` AND (external_key LIKE ? OR data_json LIKE ?)`
		pat := "%" + q + "%"
		args = append(args, pat, pat)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := db.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Entity, 0)
	for rows.Next() {
		var e model.Entity
		var raw string
		if err := rows.Scan(&e.ID, &e.Kind, &e.DeviceID, &e.ExternalKey, &e.DataHash, &raw, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.DataJSON = json.RawMessage(raw)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (db *DB) CreateAnnotation(ctx context.Context, a model.Annotation) (model.Annotation, error) {
	if a.ID == "" || a.TargetType == "" || a.TargetID == "" || a.Kind == "" || a.Content == "" {
		return model.Annotation{}, errors.New("annotation missing required fields")
	}
	if a.CreatedBy == "" {
		a.CreatedBy = "agent"
	}
	if a.CreatedAt == 0 {
		a.CreatedAt = time.Now().UTC().UnixMilli()
	}
	_, err := db.writeDB.ExecContext(ctx, `
		INSERT INTO annotations (id, target_type, target_id, kind, content, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, a.ID, a.TargetType, a.TargetID, a.Kind, a.Content, a.CreatedBy, a.CreatedAt)
	if err != nil {
		return model.Annotation{}, err
	}
	return a, nil
}

func (db *DB) UpdateWindowEventAutoTags(ctx context.Context, updates map[string][]string) (int64, error) {
	if len(updates) == 0 {
		return 0, nil
	}
	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	stmt, err := tx.PrepareContext(ctx, `UPDATE window_events SET auto_tags = ? WHERE id = ?`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	var updated int64
	for evID, tags := range updates {
		ns, mErr := marshalStringSlice(tags)
		if mErr != nil {
			err = mErr
			return 0, err
		}
		res, execErr := stmt.ExecContext(ctx, ns, evID)
		if execErr != nil {
			err = execErr
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated += n
		}
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}
