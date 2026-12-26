-- 006_schema_optimize.sql:
--   1. Normalize cold sharded assets via shard_id FK to archive_shards (eliminating repeated archive_uri text).
--   2. Add partial indexes for sparse columns (assets.shard_id, assets.window_event_id, window_events.domain).
--   3. Create metric_samples_rollup for tiered retention & downsampling of high-frequency telemetry.

ALTER TABLE assets ADD COLUMN shard_id TEXT REFERENCES archive_shards(shard_id) ON DELETE SET NULL;

CREATE INDEX IF NOT EXISTS idx_assets_shard_id
    ON assets(shard_id)
    WHERE shard_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_assets_window_event
    ON assets(window_event_id)
    WHERE window_event_id IS NOT NULL;

DROP INDEX IF EXISTS idx_window_events_domain;
CREATE INDEX IF NOT EXISTS idx_window_events_domain
    ON window_events(domain, start_at)
    WHERE domain IS NOT NULL AND domain != '';

CREATE TABLE IF NOT EXISTS metric_samples_rollup (
    device_id  TEXT    NOT NULL,
    metric     TEXT    NOT NULL,
    bucket_ts  INTEGER NOT NULL,
    bucket_ms  INTEGER NOT NULL,
    min_val    REAL    NOT NULL,
    max_val    REAL    NOT NULL,
    avg_val    REAL    NOT NULL,
    sample_cnt INTEGER NOT NULL,
    PRIMARY KEY (device_id, metric, bucket_ms, bucket_ts)
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS idx_metric_rollup_metric_ts
    ON metric_samples_rollup(metric, bucket_ms, bucket_ts);
