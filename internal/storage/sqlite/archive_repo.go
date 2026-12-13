package sqlite

import (
	"context"
	"encoding/json"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

type TierSummary struct {
	Tier            string `json:"tier"`
	Count           int64  `json:"count"`
	OriginalBytes   int64  `json:"original_bytes"`
	CompressedBytes int64  `json:"compressed_bytes"`
}

func (db *DB) FindArchivableAssets(ctx context.Context, targetTier string, cutoffMs int64, limit int) ([]model.Asset, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	sourceTiers := []string{"hot"}
	if targetTier == "cold" {
		sourceTiers = []string{"hot", "warm"}
	}

	var query string
	var args []any
	if len(sourceTiers) == 1 {
		query = `
			SELECT id, kind, device_id, sha256, mime_type, size_bytes, compressed_size,
			       width, height, duration_ms, file_path, COALESCE(phash, ''),
			       COALESCE(window_event_id, ''), storage_tier, compression_codec,
			       COALESCE(archive_uri, ''), captured_at, COALESCE(metadata, '')
			FROM assets
			WHERE storage_tier = ? AND captured_at <= ?
			  AND kind NOT IN ('journal_image', 'manga_cover')
			ORDER BY captured_at ASC
			LIMIT ?
		`
		args = []any{sourceTiers[0], cutoffMs, limit}
	} else {
		query = `
			SELECT id, kind, device_id, sha256, mime_type, size_bytes, compressed_size,
			       width, height, duration_ms, file_path, COALESCE(phash, ''),
			       COALESCE(window_event_id, ''), storage_tier, compression_codec,
			       COALESCE(archive_uri, ''), captured_at, COALESCE(metadata, '')
			FROM assets
			WHERE storage_tier IN (?, ?) AND captured_at <= ?
			  AND kind NOT IN ('journal_image', 'manga_cover')
			ORDER BY captured_at ASC
			LIMIT ?
		`
		args = []any{sourceTiers[0], sourceTiers[1], cutoffMs, limit}
	}

	rows, err := db.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Asset
	for rows.Next() {
		var a model.Asset
		var metaStr string
		if err := rows.Scan(
			&a.ID, &a.Kind, &a.DeviceID, &a.SHA256, &a.MimeType, &a.SizeBytes, &a.CompressedSize,
			&a.Width, &a.Height, &a.DurationMs, &a.FilePath, &a.Phash,
			&a.WindowEventID, &a.StorageTier, &a.CompressionCodec,
			&a.ArchiveURI, &a.CapturedAt, &metaStr,
		); err != nil {
			return nil, err
		}
		if metaStr != "" {
			a.Metadata = json.RawMessage(metaStr)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// UpdateAssetsTierBySHA256 updates all logical assets sharing the same physical CAS sha256.
func (db *DB) UpdateAssetsTierBySHA256(ctx context.Context, sha256Hex, tier, codec, archiveURI string, compressedSize *int64) (int64, error) {
	res, err := db.writeDB.ExecContext(ctx, `
		UPDATE assets
		SET storage_tier = ?, compression_codec = ?, archive_uri = ?, compressed_size = ?
		WHERE sha256 = ?
	`, tier, codec, nullableString(archiveURI), compressedSize, sha256Hex)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (db *DB) GetAssetTierSummary(ctx context.Context) ([]TierSummary, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT storage_tier,
		       COUNT(1),
		       COALESCE(SUM(size_bytes), 0),
		       COALESCE(SUM(COALESCE(compressed_size, size_bytes)), 0)
		FROM assets
		GROUP BY storage_tier
		ORDER BY storage_tier ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TierSummary, 0)
	for rows.Next() {
		var ts TierSummary
		if err := rows.Scan(&ts.Tier, &ts.Count, &ts.OriginalBytes, &ts.CompressedBytes); err != nil {
			return nil, err
		}
		out = append(out, ts)
	}
	return out, rows.Err()
}

func (db *DB) UpsertArchiveShard(ctx context.Context, shard model.ArchiveShard) error {
	_, err := db.writeDB.ExecContext(ctx, `
		INSERT INTO archive_shards (shard_id, min_ts, max_ts, compression_codec, archive_uri, sha256)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(shard_id) DO UPDATE SET
			min_ts = excluded.min_ts,
			max_ts = excluded.max_ts,
			compression_codec = excluded.compression_codec,
			archive_uri = excluded.archive_uri,
			sha256 = excluded.sha256
	`, shard.ShardID, shard.MinTS, shard.MaxTS, shard.CompressionCodec, shard.ArchiveURI, shard.SHA256)
	return err
}

func (db *DB) ListAllHotAssetsBefore(ctx context.Context, cutoffMs int64) ([]model.Asset, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT id, kind, device_id, sha256, mime_type, size_bytes, compressed_size,
		       width, height, duration_ms, file_path, COALESCE(phash, ''),
		       COALESCE(window_event_id, ''), storage_tier, compression_codec,
		       COALESCE(archive_uri, ''), captured_at, COALESCE(metadata, '')
		FROM assets
		WHERE storage_tier = 'hot' AND captured_at <= ?
		  AND kind NOT IN ('journal_image', 'manga_cover')
		ORDER BY captured_at ASC
	`, cutoffMs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Asset
	for rows.Next() {
		var a model.Asset
		var metaStr string
		if err := rows.Scan(
			&a.ID, &a.Kind, &a.DeviceID, &a.SHA256, &a.MimeType, &a.SizeBytes, &a.CompressedSize,
			&a.Width, &a.Height, &a.DurationMs, &a.FilePath, &a.Phash,
			&a.WindowEventID, &a.StorageTier, &a.CompressionCodec,
			&a.ArchiveURI, &a.CapturedAt, &metaStr,
		); err != nil {
			return nil, err
		}
		if metaStr != "" {
			a.Metadata = json.RawMessage(metaStr)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (db *DB) ListArchiveShards(ctx context.Context) ([]model.ArchiveShard, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT shard_id, min_ts, max_ts, compression_codec, archive_uri, sha256
		FROM archive_shards
		ORDER BY min_ts ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.ArchiveShard, 0)
	for rows.Next() {
		var s model.ArchiveShard
		if err := rows.Scan(&s.ShardID, &s.MinTS, &s.MaxTS, &s.CompressionCodec, &s.ArchiveURI, &s.SHA256); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
