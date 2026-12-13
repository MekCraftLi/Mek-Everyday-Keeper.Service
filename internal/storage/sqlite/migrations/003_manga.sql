-- 003_manga.sql: Manga library metadata, categories, chapter progress & reading sessions.
-- Schema-only migration (no initial rows inserted).
-- Cover images reuse the existing `assets` table (kind = 'manga_cover') for SHA-256 deduplication.

CREATE TABLE IF NOT EXISTS manga_categories (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    sort_order INTEGER NOT NULL DEFAULT 0,
    flags      INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS manga_items (
    id              TEXT PRIMARY KEY,
    source_key      TEXT NOT NULL DEFAULT 'local',
    source_url      TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL,
    author          TEXT,
    artist          TEXT,
    description     TEXT,
    genres_json     TEXT,
    status          TEXT NOT NULL DEFAULT 'unknown',
    cover_asset_id  TEXT REFERENCES assets(id) ON DELETE SET NULL,
    cover_url       TEXT,
    in_library      INTEGER NOT NULL DEFAULT 0,
    favorited_at    INTEGER,
    reading_mode    TEXT NOT NULL DEFAULT 'default',
    viewer_flags    INTEGER NOT NULL DEFAULT 0,
    last_read_at    INTEGER,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    metadata        TEXT,
    UNIQUE (source_key, source_url)
);
CREATE INDEX IF NOT EXISTS idx_manga_items_library   ON manga_items(in_library, favorited_at DESC);
CREATE INDEX IF NOT EXISTS idx_manga_items_last_read ON manga_items(last_read_at DESC);

CREATE TABLE IF NOT EXISTS manga_item_categories (
    manga_id    TEXT NOT NULL REFERENCES manga_items(id) ON DELETE CASCADE,
    category_id TEXT NOT NULL REFERENCES manga_categories(id) ON DELETE CASCADE,
    added_at    INTEGER NOT NULL,
    PRIMARY KEY (manga_id, category_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS idx_manga_item_cat_category ON manga_item_categories(category_id, added_at DESC);

CREATE TABLE IF NOT EXISTS manga_chapters (
    id             TEXT PRIMARY KEY,
    manga_id       TEXT NOT NULL REFERENCES manga_items(id) ON DELETE CASCADE,
    source_key     TEXT NOT NULL,
    chapter_number REAL NOT NULL DEFAULT -1,
    name           TEXT NOT NULL,
    scanlator      TEXT,
    total_pages    INTEGER NOT NULL DEFAULT 0,
    last_page_read INTEGER NOT NULL DEFAULT 0,
    is_read        INTEGER NOT NULL DEFAULT 0,
    is_bookmarked  INTEGER NOT NULL DEFAULT 0,
    last_read_at   INTEGER,
    date_upload    INTEGER,
    updated_at     INTEGER NOT NULL,
    UNIQUE (manga_id, source_key)
);
CREATE INDEX IF NOT EXISTS idx_manga_chapters_manga ON manga_chapters(manga_id, chapter_number DESC);
CREATE INDEX IF NOT EXISTS idx_manga_chapters_read  ON manga_chapters(last_read_at DESC);

CREATE TABLE IF NOT EXISTS manga_reading_sessions (
    id           TEXT PRIMARY KEY,
    manga_id     TEXT NOT NULL REFERENCES manga_items(id) ON DELETE CASCADE,
    chapter_id   TEXT REFERENCES manga_chapters(id) ON DELETE SET NULL,
    device_id    TEXT NOT NULL,
    started_at   INTEGER NOT NULL,
    ended_at     INTEGER NOT NULL,
    duration_ms  INTEGER NOT NULL,
    start_page   INTEGER NOT NULL DEFAULT 0,
    end_page     INTEGER NOT NULL DEFAULT 0,
    total_pages  INTEGER NOT NULL DEFAULT 0,
    reading_mode TEXT,
    note         TEXT
);
CREATE INDEX IF NOT EXISTS idx_manga_sessions_time  ON manga_reading_sessions(started_at DESC, ended_at DESC);
CREATE INDEX IF NOT EXISTS idx_manga_sessions_manga ON manga_reading_sessions(manga_id, started_at DESC);
