-- 001_init.sql: Core 10-table schema for Mek-Everyday-Keeper Service
-- All timestamps are UTC Unix milliseconds (INTEGER); primary keys use ULID / UUIDv7.

CREATE TABLE IF NOT EXISTS devices (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    os           TEXT NOT NULL,
    last_seen_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS window_events (
    id           TEXT PRIMARY KEY,
    device_id    TEXT NOT NULL,
    start_at     INTEGER NOT NULL,
    end_at       INTEGER NOT NULL,
    duration_ms  INTEGER NOT NULL,
    process_name TEXT NOT NULL,
    exe_path     TEXT,
    window_title TEXT,
    domain       TEXT,
    url          TEXT,
    document     TEXT,
    is_idle      INTEGER NOT NULL DEFAULT 0,
    in_meeting   INTEGER NOT NULL DEFAULT 0,
    activity_pct INTEGER,
    auto_tags    TEXT,
    metadata     TEXT
);
CREATE INDEX IF NOT EXISTS idx_window_events_time   ON window_events(start_at, end_at);
CREATE INDEX IF NOT EXISTS idx_window_events_proc   ON window_events(process_name, start_at);
CREATE INDEX IF NOT EXISTS idx_window_events_domain ON window_events(domain, start_at);

CREATE TABLE IF NOT EXISTS assets (
    id                TEXT PRIMARY KEY,
    kind              TEXT NOT NULL,
    device_id         TEXT NOT NULL,
    sha256            TEXT NOT NULL,
    mime_type         TEXT NOT NULL,
    size_bytes        INTEGER NOT NULL,
    compressed_size   INTEGER,
    width             INTEGER,
    height            INTEGER,
    duration_ms       INTEGER,
    file_path         TEXT NOT NULL,
    phash             TEXT,
    window_event_id   TEXT,
    storage_tier      TEXT NOT NULL DEFAULT 'hot',
    compression_codec TEXT NOT NULL DEFAULT 'none',
    archive_uri       TEXT,
    captured_at       INTEGER NOT NULL,
    metadata          TEXT
);
CREATE INDEX IF NOT EXISTS idx_assets_time   ON assets(kind, captured_at);
CREATE INDEX IF NOT EXISTS idx_assets_sha256 ON assets(sha256);
CREATE INDEX IF NOT EXISTS idx_assets_tier   ON assets(storage_tier, captured_at);

CREATE TABLE IF NOT EXISTS metric_samples (
    device_id TEXT    NOT NULL,
    metric    TEXT    NOT NULL,
    ts        INTEGER NOT NULL,
    value     REAL    NOT NULL,
    labels    TEXT,
    PRIMARY KEY (device_id, metric, ts)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS sessions (
    id       TEXT PRIMARY KEY,
    project  TEXT,
    title    TEXT NOT NULL,
    tags     TEXT,
    start_at INTEGER NOT NULL,
    end_at   INTEGER,
    note     TEXT,
    source   TEXT NOT NULL DEFAULT 'manual'
);
CREATE INDEX IF NOT EXISTS idx_sessions_time ON sessions(start_at, end_at);

CREATE TABLE IF NOT EXISTS journal_entries (
    id          TEXT PRIMARY KEY,
    title       TEXT,
    body_md     TEXT NOT NULL,
    occurred_at INTEGER NOT NULL,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    tags        TEXT
);
CREATE INDEX IF NOT EXISTS idx_journal_time ON journal_entries(occurred_at);

CREATE TABLE IF NOT EXISTS entity_links (
    source_type TEXT NOT NULL,
    source_id   TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id   TEXT NOT NULL,
    PRIMARY KEY (source_type, source_id, target_type, target_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_entity_links_target ON entity_links(target_type, target_id);

CREATE TABLE IF NOT EXISTS entities (
    id           TEXT PRIMARY KEY,
    kind         TEXT NOT NULL,
    device_id    TEXT NOT NULL,
    external_key TEXT NOT NULL,
    data_hash    TEXT NOT NULL,
    data_json    TEXT NOT NULL,
    updated_at   INTEGER NOT NULL,
    UNIQUE (kind, device_id, external_key)
);

CREATE TABLE IF NOT EXISTS annotations (
    id          TEXT PRIMARY KEY,
    target_type TEXT NOT NULL,
    target_id   TEXT NOT NULL,
    kind        TEXT NOT NULL,
    content     TEXT NOT NULL,
    created_by  TEXT NOT NULL,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_annotations_target ON annotations(target_type, target_id, kind);

CREATE TABLE IF NOT EXISTS archive_shards (
    shard_id          TEXT PRIMARY KEY,
    min_ts            INTEGER NOT NULL,
    max_ts            INTEGER NOT NULL,
    compression_codec TEXT NOT NULL,
    archive_uri       TEXT NOT NULL,
    sha256            TEXT NOT NULL
);
