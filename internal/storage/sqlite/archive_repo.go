package sqlite

import (
	"context"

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
	var query string
	var args []any
	if targetTier == "cold" {
		query = assetSelectFromSQL + `
			WHERE a.storage_tier IN (?, ?) AND a.captured_at <= ?
			  AND a.kind NOT IN ('journal_image', 'manga_cover')
			ORDER BY a.captured_at ASC
			LIMIT ?
		`
		args = []any{"hot", "warm", cutoffMs, limit}
	} else {
		query = assetSelectFromSQL + `
			WHERE a.storage_tier = ? AND a.captured_at <= ?
			  AND a.kind NOT IN ('journal_image', 'manga_cover')
			ORDER BY a.captured_at ASC
			LIMIT ?
		`
		args = []any{"hot", cutoffMs, limit}
	}

	return db.queryAssetList(ctx, query, args...)
}

func (db *DB) queryAssetList(ctx context.Context, query string, args ...any) ([]model.Asset, error) {
	rows, err := db.readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Asset
	for rows.Next() {
		a, err := scanAsset(rows)
		if err != nil {
			return nil, err
		}
		if a != nil {
			out = append(out, *a)
		}
	}
	return out, rows.Err()
}

// UpdateAssetsTierBySHA256 updates all logical assets sharing the same physical CAS sha256
// using a direct archive URI (used by standalone non-shard archives).
func (db *DB) UpdateAssetsTierBySHA256(ctx context.Context, sha256Hex, tier, codec, archiveURI string, compressedSize *int64) (int64, error) {
	res, err := db.writeDB.ExecContext(ctx, `
		UPDATE assets
		SET storage_tier = ?, compression_codec = ?, shard_id = NULL, archive_uri = ?, compressed_size = ?
		WHERE sha256 = ?
	`, tier, codec, nullableString(archiveURI), compressedSize, sha256Hex)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UpdateAssetsShardBySHA256 links all logical assets sharing sha256 to an archive_shards row
// without duplicating archive_uri per asset row.
func (db *DB) UpdateAssetsShardBySHA256(ctx context.Context, sha256Hex, tier, codec, shardID string, compressedSize *int64) (int64, error) {
	res, err := db.writeDB.ExecContext(ctx, `
		UPDATE assets
		SET storage_tier = ?, compression_codec = ?, shard_id = ?, archive_uri = NULL, compressed_size = ?
		WHERE sha256 = ?
	`, tier, codec, nullableString(shardID), compressedSize, sha256Hex)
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
	return db.queryAssetList(ctx, assetSelectFromSQL+`
		WHERE a.storage_tier = 'hot' AND a.captured_at <= ?
		  AND a.kind NOT IN ('journal_image', 'manga_cover')
		ORDER BY a.captured_at ASC
	`, cutoffMs)
}

func (db *DB) ListArchiveShards(ctx context.Context) ([]model.ArchiveShard, error) {
	rows, err := db.readDB.QueryContext(ctx, `
		SELECT shard_id, min_ts, max_ts, compression_codec, archive_uri, sha256
		FROM archive_shards
		ORDER BY min_ts DESC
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

// DeleteAssetByID deletes a logical asset row and reports whether its physical CAS file is now orphaned.
func (db *DB) DeleteAssetByID(ctx context.Context, assetID string) (filePath string, orphan bool, err error) {
	var sha string
	if err = db.readDB.QueryRowContext(ctx, `SELECT file_path, sha256 FROM assets WHERE id = ?`, assetID).Scan(&filePath, &sha); err != nil {
		return "", false, err
	}
	if _, err = db.writeDB.ExecContext(ctx, `DELETE FROM assets WHERE id = ?`, assetID); err != nil {
		return "", false, err
	}
	var refs int64
	if qerr := db.readDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM assets WHERE sha256 = ?`, sha).Scan(&refs); qerr == nil && refs == 0 {
		orphan = true
	}
	return filePath, orphan, nil
}
