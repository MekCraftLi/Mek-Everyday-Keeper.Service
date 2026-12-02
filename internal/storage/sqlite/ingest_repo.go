package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullableString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func nullableJSON(raw json.RawMessage) sql.NullString {
	if len(raw) == 0 || string(raw) == "null" {
		return sql.NullString{}
	}
	return sql.NullString{String: string(raw), Valid: true}
}

func marshalStringSlice(items []string) (sql.NullString, error) {
	if len(items) == 0 {
		return sql.NullString{}, nil
	}
	b, err := json.Marshal(items)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(b), Valid: true}, nil
}

func (db *DB) UpsertDevice(ctx context.Context, d model.Device) error {
	if d.ID == "" {
		return errors.New("device id is required")
	}
	if d.LastSeenAt == 0 {
		d.LastSeenAt = time.Now().UTC().UnixMilli()
	}
	if d.Name == "" {
		d.Name = d.ID
	}
	if d.OS == "" {
		d.OS = "unknown"
	}

	_, err := db.writeDB.ExecContext(ctx, `
		INSERT INTO devices (id, name, os, last_seen_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			name = excluded.name,
			os = excluded.os,
			last_seen_at = MAX(devices.last_seen_at, excluded.last_seen_at)
	`, d.ID, d.Name, d.OS, d.LastSeenAt)
	return err
}

// IngestEvents inserts window_events and sessions idempotently (INSERT OR IGNORE by ULID).
func (db *DB) IngestEvents(ctx context.Context, device *model.Device, events []model.WindowEvent, sessions []model.Session) (acceptedEvents int64, acceptedSessions int64, err error) {
	tx, err := db.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if device != nil && device.ID != "" {
		lastSeen := device.LastSeenAt
		if lastSeen == 0 {
			lastSeen = time.Now().UTC().UnixMilli()
		}
		name := device.Name
		if name == "" {
			name = device.ID
		}
		osName := device.OS
		if osName == "" {
			osName = "unknown"
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO devices (id, name, os, last_seen_at)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				name = excluded.name,
				os = excluded.os,
				last_seen_at = MAX(devices.last_seen_at, excluded.last_seen_at)
		`, device.ID, name, osName, lastSeen); err != nil {
			return 0, 0, err
		}
	}

	if len(events) > 0 {
		stmt, prepErr := tx.PrepareContext(ctx, `
			INSERT OR IGNORE INTO window_events (
				id, device_id, start_at, end_at, duration_ms, process_name,
				exe_path, window_title, domain, url, document,
				is_idle, in_meeting, activity_pct, auto_tags, metadata
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			err = prepErr
			return 0, 0, err
		}
		defer stmt.Close()

		for _, ev := range events {
			if ev.ID == "" || ev.DeviceID == "" || ev.ProcessName == "" {
				err = fmt.Errorf("window_event missing required fields (id, device_id, process_name)")
				return 0, 0, err
			}
			dur := ev.DurationMs
			if dur == 0 && ev.EndAt >= ev.StartAt {
				dur = ev.EndAt - ev.StartAt
			}
			autoTags, mErr := marshalStringSlice(ev.AutoTags)
			if mErr != nil {
				err = mErr
				return 0, 0, err
			}
			res, execErr := stmt.ExecContext(ctx,
				ev.ID, ev.DeviceID, ev.StartAt, ev.EndAt, dur, ev.ProcessName,
				nullableString(ev.ExePath), nullableString(ev.WindowTitle),
				nullableString(ev.Domain), nullableString(ev.URL), nullableString(ev.Document),
				boolToInt(ev.IsIdle), boolToInt(ev.InMeeting),
				ev.ActivityPct, autoTags, nullableJSON(ev.Metadata),
			)
			if execErr != nil {
				err = execErr
				return 0, 0, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				acceptedEvents += n
			}
		}
	}

	if len(sessions) > 0 {
		stmt, prepErr := tx.PrepareContext(ctx, `
			INSERT OR IGNORE INTO sessions (
				id, project, title, tags, start_at, end_at, note, source
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`)
		if prepErr != nil {
			err = prepErr
			return 0, 0, err
		}
		defer stmt.Close()

		for _, s := range sessions {
			if s.ID == "" || s.Title == "" {
				err = fmt.Errorf("session missing required fields (id, title)")
				return 0, 0, err
			}
			source := s.Source
			if source == "" {
				source = "manual"
			}
			tags, mErr := marshalStringSlice(s.Tags)
			if mErr != nil {
				err = mErr
				return 0, 0, err
			}
			res, execErr := stmt.ExecContext(ctx,
				s.ID, nullableString(s.Project), s.Title, tags,
				s.StartAt, s.EndAt, nullableString(s.Note), source,
			)
			if execErr != nil {
				err = execErr
				return 0, 0, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				acceptedSessions += n
			}
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, 0, err
	}
	return acceptedEvents, acceptedSessions, nil
}

// IngestMetrics inserts high-frequency metric samples idempotently by (device_id, metric, ts).
func (db *DB) IngestMetrics(ctx context.Context, samples []model.MetricSample) (accepted int64, err error) {
	if len(samples) == 0 {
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

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO metric_samples (device_id, metric, ts, value, labels)
		VALUES (?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	for _, s := range samples {
		if s.DeviceID == "" || s.Metric == "" || s.TS == 0 {
			err = fmt.Errorf("metric sample missing required fields (device_id, metric, ts)")
			return 0, err
		}
		res, execErr := stmt.ExecContext(ctx, s.DeviceID, s.Metric, s.TS, s.Value, nullableJSON(s.Labels))
		if execErr != nil {
			err = execErr
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			accepted += n
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return accepted, nil
}

// FindAssetPathBySHA256 returns the existing file_path and storage_tier if any asset shares this sha256.
func (db *DB) FindAssetBySHA256(ctx context.Context, sha256Hex string) (*model.Asset, error) {
	row := db.readDB.QueryRowContext(ctx, `
		SELECT id, kind, device_id, sha256, mime_type, size_bytes, compressed_size,
		       width, height, duration_ms, file_path, COALESCE(phash, ''),
		       COALESCE(window_event_id, ''), storage_tier, compression_codec,
		       COALESCE(archive_uri, ''), captured_at, COALESCE(metadata, '')
		FROM assets
		WHERE sha256 = ?
		ORDER BY captured_at ASC
		LIMIT 1
	`, sha256Hex)

	return scanAsset(row)
}

func (db *DB) GetAssetByID(ctx context.Context, id string) (*model.Asset, error) {
	row := db.readDB.QueryRowContext(ctx, `
		SELECT id, kind, device_id, sha256, mime_type, size_bytes, compressed_size,
		       width, height, duration_ms, file_path, COALESCE(phash, ''),
		       COALESCE(window_event_id, ''), storage_tier, compression_codec,
		       COALESCE(archive_uri, ''), captured_at, COALESCE(metadata, '')
		FROM assets
		WHERE id = ?
	`, id)

	return scanAsset(row)
}

func scanAsset(row *sql.Row) (*model.Asset, error) {
	var a model.Asset
	var metadata string
	err := row.Scan(
		&a.ID, &a.Kind, &a.DeviceID, &a.SHA256, &a.MimeType, &a.SizeBytes, &a.CompressedSize,
		&a.Width, &a.Height, &a.DurationMs, &a.FilePath, &a.Phash,
		&a.WindowEventID, &a.StorageTier, &a.CompressionCodec,
		&a.ArchiveURI, &a.CapturedAt, &metadata,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if metadata != "" {
		a.Metadata = json.RawMessage(metadata)
	}
	return &a, nil
}

// InsertAsset inserts an asset row idempotently by ULID. Returns true if newly inserted.
func (db *DB) InsertAsset(ctx context.Context, a model.Asset) (bool, error) {
	if a.ID == "" || a.Kind == "" || a.DeviceID == "" || a.SHA256 == "" || a.FilePath == "" {
		return false, errors.New("asset missing required fields")
	}
	tier := a.StorageTier
	if tier == "" {
		tier = "hot"
	}
	codec := a.CompressionCodec
	if codec == "" {
		codec = "none"
	}

	res, err := db.writeDB.ExecContext(ctx, `
		INSERT OR IGNORE INTO assets (
			id, kind, device_id, sha256, mime_type, size_bytes, compressed_size,
			width, height, duration_ms, file_path, phash, window_event_id,
			storage_tier, compression_codec, archive_uri, captured_at, metadata
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		a.ID, a.Kind, a.DeviceID, a.SHA256, a.MimeType, a.SizeBytes, a.CompressedSize,
		a.Width, a.Height, a.DurationMs, a.FilePath, nullableString(a.Phash), nullableString(a.WindowEventID),
		tier, codec, nullableString(a.ArchiveURI), a.CapturedAt, nullableJSON(a.Metadata),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// IngestEntities incrementally upserts slow-changing entity snapshots (contacts, bookmarks, etc.).
func (db *DB) IngestEntities(ctx context.Context, entities []model.Entity) (upserted int64, err error) {
	if len(entities) == 0 {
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

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO entities (id, kind, device_id, external_key, data_hash, data_json, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(kind, device_id, external_key) DO UPDATE SET
			data_hash = excluded.data_hash,
			data_json = excluded.data_json,
			updated_at = excluded.updated_at
		WHERE entities.data_hash != excluded.data_hash
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	for _, e := range entities {
		if e.ID == "" || e.Kind == "" || e.DeviceID == "" || e.ExternalKey == "" || e.DataHash == "" {
			err = fmt.Errorf("entity missing required fields")
			return 0, err
		}
		dataJSON := string(e.DataJSON)
		if dataJSON == "" {
			dataJSON = "{}"
		}
		updatedAt := e.UpdatedAt
		if updatedAt == 0 {
			updatedAt = time.Now().UTC().UnixMilli()
		}
		res, execErr := stmt.ExecContext(ctx, e.ID, e.Kind, e.DeviceID, e.ExternalKey, e.DataHash, dataJSON, updatedAt)
		if execErr != nil {
			err = execErr
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			upserted += n
		}
	}

	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return upserted, nil
}

func (db *DB) GetStatusCounts(ctx context.Context) (model.StatusCounts, error) {
	var c model.StatusCounts
	err := db.readDB.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(1) FROM devices),
			(SELECT COUNT(1) FROM window_events),
			(SELECT COUNT(1) FROM assets),
			(SELECT COUNT(1) FROM metric_samples),
			(SELECT COUNT(1) FROM sessions),
			(SELECT COUNT(1) FROM journal_entries),
			(SELECT COUNT(1) FROM entities),
			(SELECT COUNT(1) FROM annotations),
			(SELECT COUNT(1) FROM archive_shards)
	`).Scan(
		&c.Devices, &c.WindowEvents, &c.Assets, &c.MetricSamples,
		&c.Sessions, &c.JournalEntries, &c.Entities, &c.Annotations, &c.ArchiveShards,
	)
	return c, err
}

// QueryMetricSamplesRange fetches samples in [fromTS, toTS] using the clustered WITHOUT ROWID index.
func (db *DB) QueryMetricSamplesRange(ctx context.Context, deviceID, metric string, fromTS, toTS int64) ([]model.MetricSample, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT device_id, metric, ts, value, COALESCE(labels, '')
		FROM metric_samples
		WHERE device_id = ? AND metric = ? AND ts >= ? AND ts <= ?
		ORDER BY ts ASC
	`, deviceID, metric, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.MetricSample
	for rows.Next() {
		var s model.MetricSample
		var labels string
		if err := rows.Scan(&s.DeviceID, &s.Metric, &s.TS, &s.Value, &labels); err != nil {
			return nil, err
		}
		if labels != "" {
			s.Labels = json.RawMessage(labels)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
