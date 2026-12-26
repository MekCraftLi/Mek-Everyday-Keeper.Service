package sqlite

import (
	"encoding/json"
	"errors"
	"database/sql"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
)

// assetSelectColumns resolves ArchiveURI transparently from archive_shards when shard_id is set.
const assetSelectColumns = `
	a.id, a.kind, a.device_id, a.sha256, a.mime_type, a.size_bytes, a.compressed_size,
	a.width, a.height, a.duration_ms, a.file_path, COALESCE(a.phash, ''),
	COALESCE(a.window_event_id, ''), a.storage_tier, a.compression_codec,
	COALESCE(a.shard_id, ''),
	COALESCE(NULLIF(a.archive_uri, ''), CASE WHEN s.archive_uri IS NOT NULL THEN s.archive_uri || '#' || a.file_path ELSE '' END),
	a.captured_at, COALESCE(a.metadata, '')
`

const assetSelectFromSQL = `
	SELECT ` + assetSelectColumns + `
	FROM assets a
	LEFT JOIN archive_shards s ON a.shard_id = s.shard_id
`

func scanAsset(row rowScanner) (*model.Asset, error) {
	var a model.Asset
	var metaStr string
	err := row.Scan(
		&a.ID, &a.Kind, &a.DeviceID, &a.SHA256, &a.MimeType, &a.SizeBytes, &a.CompressedSize,
		&a.Width, &a.Height, &a.DurationMs, &a.FilePath, &a.Phash,
		&a.WindowEventID, &a.StorageTier, &a.CompressionCodec,
		&a.ShardID, &a.ArchiveURI, &a.CapturedAt, &metaStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if metaStr != "" {
		a.Metadata = json.RawMessage(metaStr)
	}
	return &a, nil
}
