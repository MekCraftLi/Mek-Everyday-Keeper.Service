package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultMangaCategoryUncategorized = "cat_uncategorized"
	DefaultMangaCategoryPureLove      = "cat_pure_love"
	DefaultMangaCategoryStarTalk      = "cat_star_talk"
	DefaultMangaCategoryShenren       = "cat_shenren"
)

type MangaCategoryRecord struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	SortOrder int    `json:"sort_order"`
	ItemCount int    `json:"item_count"`
	IsDefault bool   `json:"is_default"`
}

type MangaFavoriteMetadata struct {
	Pages     int    `json:"pages,omitempty"`
	Episodes  int    `json:"episodes,omitempty"`
	Likes     int    `json:"likes,omitempty"`
	Views     int    `json:"views,omitempty"`
	Category  string `json:"category,omitempty"`
	Finished  bool   `json:"finished,omitempty"`
	IsOneshot bool   `json:"is_oneshot,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type LocalMangaFavorite struct {
	ID            string                `json:"id"`
	SourceID      string                `json:"source_id"`
	ComicID       string                `json:"comic_id"`
	Title         string                `json:"title"`
	Author        string                `json:"author,omitempty"`
	Description   string                `json:"description,omitempty"`
	Tags          []string              `json:"tags,omitempty"`
	CoverURL      string                `json:"cover_url"`
	Status        string                `json:"status"`
	FavoritedAtMs int64                 `json:"favorited_at_ms"`
	CategoryIDs   []string              `json:"category_ids"`
	CategoryNames []string              `json:"category_names"`
	Meta          MangaFavoriteMetadata `json:"meta"`
}

type UpsertMangaFavoriteInput struct {
	SourceID      string
	ComicID       string
	Title         string
	Author        string
	Description   string
	Tags          []string
	CoverURL      string
	Status        string
	FavoritedAtMs int64
	CategoryIDs   []string
	Meta          MangaFavoriteMetadata
	// KeepExistingCategories skips overwriting categories if the item is already favorited locally.
	KeepExistingCategories bool
}

type ListLocalMangaFavoritesFilter struct {
	CategoryID string
	SourceID   string
	Query      string
	Sort       string
	Page       int
	Limit      int
}

type ListLocalMangaFavoritesResult struct {
	Items      []LocalMangaFavorite  `json:"items"`
	Categories []MangaCategoryRecord `json:"categories"`
	Total      int                   `json:"total"`
	TotalAll   int                   `json:"total_all"`
	Page       int                   `json:"page"`
	Pages      int                   `json:"pages"`
	HasMore    bool                  `json:"has_more"`
}

type ReadingProgressChapter struct {
	ChapterID    string `json:"chapter_id"`
	ChapterTitle string `json:"chapter_title"`
	PageIndex    int    `json:"page_index"`
	TotalPages   int    `json:"total_pages"`
	LastReadAtMs int64  `json:"last_read_at_ms"`
	IsRead       bool   `json:"is_read"`
}

type MangaReadingProgress struct {
	SourceID     string                   `json:"source_id"`
	ComicID      string                   `json:"comic_id"`
	MangaID      string                   `json:"manga_id"`
	Title        string                   `json:"title,omitempty"`
	InLibrary    bool                     `json:"in_library"`
	ChapterID    string                   `json:"chapter_id"`
	ChapterTitle string                   `json:"chapter_title"`
	PageIndex    int                      `json:"page_index"`
	TotalPages   int                      `json:"total_pages"`
	LastReadAtMs int64                    `json:"last_read_at_ms"`
	ReadingMode  string                   `json:"reading_mode"`
	Chapters     []ReadingProgressChapter `json:"chapters"`
}

type MangaReadingHistoryItem struct {
	SourceID     string `json:"source_id"`
	ComicID      string `json:"comic_id"`
	MangaID      string `json:"manga_id"`
	Title        string `json:"title"`
	Author       string `json:"author,omitempty"`
	CoverURL     string `json:"cover_url,omitempty"`
	InLibrary    bool   `json:"in_library"`
	ChapterID    string `json:"chapter_id"`
	ChapterTitle string `json:"chapter_title"`
	PageIndex    int    `json:"page_index"`
	TotalPages   int    `json:"total_pages"`
	LastReadAtMs int64  `json:"last_read_at_ms"`
	ReadingMode  string `json:"reading_mode"`
}

type ListMangaReadingHistoryResult struct {
	Items   []MangaReadingHistoryItem `json:"items"`
	Total   int                       `json:"total"`
	Page    int                       `json:"page"`
	Limit   int                       `json:"limit"`
	Pages   int                       `json:"pages"`
	HasMore bool                      `json:"has_more"`
}

type UpsertReadingProgressInput struct {
	SourceID     string
	ComicID      string
	Title        string
	Author       string
	CoverURL     string
	ChapterID    string
	ChapterTitle string
	ChapterIndex int
	PageIndex    int
	TotalPages   int
	ReadingMode  string
	LastReadAtMs int64

	// Optional reading-session payload; a session row is recorded only when one
	// of these fields is supplied.
	SessionID   string
	DeviceID    string
	StartedAtMs int64
	EndedAtMs   int64
	DurationMs  int64
	StartPage   int
	Note        string
}

func isDefaultMangaCategory(id string) bool {
	switch id {
	case DefaultMangaCategoryUncategorized, DefaultMangaCategoryPureLove, DefaultMangaCategoryStarTalk, DefaultMangaCategoryShenren:
		return true
	default:
		return false
	}
}

// EnsureDefaultMangaCategories idempotently creates the 4 built-in categories: 未分类 / 纯爱 / ⭐语 / 神人.
func (d *DB) EnsureDefaultMangaCategories(ctx context.Context) error {
	now := time.Now().UnixMilli()
	defaults := []struct {
		id    string
		name  string
		order int
	}{
		{DefaultMangaCategoryUncategorized, "未分类", 0},
		{DefaultMangaCategoryPureLove, "纯爱", 1},
		{DefaultMangaCategoryStarTalk, "⭐语", 2},
		{DefaultMangaCategoryShenren, "神人", 3},
	}
	for _, c := range defaults {
		if _, err := d.writeDB.ExecContext(ctx, `
			INSERT OR IGNORE INTO manga_categories (id, name, sort_order, flags, created_at, updated_at)
			VALUES (?, ?, ?, 0, ?, ?)`,
			c.id, c.name, c.order, now, now,
		); err != nil {
			return fmt.Errorf("seed manga category %s: %w", c.name, err)
		}
	}
	return nil
}

func (d *DB) ListMangaCategories(ctx context.Context) ([]MangaCategoryRecord, int, error) {
	if err := d.EnsureDefaultMangaCategories(ctx); err != nil {
		return nil, 0, err
	}
	rows, err := d.readDB.QueryContext(ctx, `
		SELECT c.id, c.name, c.sort_order,
		       COUNT(DISTINCT CASE WHEN m.in_library = 1 THEN mc.manga_id END) AS cnt
		FROM manga_categories c
		LEFT JOIN manga_item_categories mc ON mc.category_id = c.id
		LEFT JOIN manga_items m ON m.id = mc.manga_id
		GROUP BY c.id, c.name, c.sort_order
		ORDER BY c.sort_order ASC, c.created_at ASC`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var cats []MangaCategoryRecord
	for rows.Next() {
		var r MangaCategoryRecord
		if err := rows.Scan(&r.ID, &r.Name, &r.SortOrder, &r.ItemCount); err != nil {
			return nil, 0, err
		}
		r.IsDefault = isDefaultMangaCategory(r.ID)
		cats = append(cats, r)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	var totalAll int
	_ = d.readDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM manga_items WHERE in_library = 1`).Scan(&totalAll)
	return cats, totalAll, nil
}

func (d *DB) CreateMangaCategory(ctx context.Context, name string) (*MangaCategoryRecord, error) {
	if err := d.EnsureDefaultMangaCategories(ctx); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("category name is required")
	}
	var maxOrder int
	_ = d.readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM manga_categories`).Scan(&maxOrder)
	now := time.Now().UnixMilli()
	id := fmt.Sprintf("cat_%d", now)
	if _, err := d.writeDB.ExecContext(ctx, `
		INSERT INTO manga_categories (id, name, sort_order, flags, created_at, updated_at)
		VALUES (?, ?, ?, 0, ?, ?)`,
		id, name, maxOrder+1, now, now,
	); err != nil {
		return nil, err
	}
	return &MangaCategoryRecord{
		ID:        id,
		Name:      name,
		SortOrder: maxOrder + 1,
		ItemCount: 0,
		IsDefault: false,
	}, nil
}

func (d *DB) DeleteMangaCategory(ctx context.Context, categoryID string) error {
	if isDefaultMangaCategory(categoryID) {
		return errors.New("default category cannot be deleted")
	}
	tx, err := d.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM manga_categories WHERE id = ?`, categoryID); err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	// Ensure any favorited item left without a category falls back to 未分类.
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO manga_item_categories (manga_id, category_id, added_at)
		SELECT m.id, ?, ?
		FROM manga_items m
		WHERE m.in_library = 1
		  AND NOT EXISTS (SELECT 1 FROM manga_item_categories mc WHERE mc.manga_id = m.id)`,
		DefaultMangaCategoryUncategorized, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func LocalMangaID(sourceID, comicID string) string {
	return strings.TrimSpace(sourceID) + ":" + strings.TrimSpace(comicID)
}

func (d *DB) UpsertLocalMangaFavorite(ctx context.Context, in UpsertMangaFavoriteInput) (*LocalMangaFavorite, error) {
	if err := d.EnsureDefaultMangaCategories(ctx); err != nil {
		return nil, err
	}
	sourceID := strings.TrimSpace(in.SourceID)
	comicID := strings.TrimSpace(in.ComicID)
	if sourceID == "" || comicID == "" {
		return nil, errors.New("source_id and comic_id are required")
	}
	itemID := LocalMangaID(sourceID, comicID)
	now := time.Now().UnixMilli()
	favAt := in.FavoritedAtMs
	if favAt <= 0 {
		favAt = now
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		if in.Meta.Finished {
			status = "completed"
		} else {
			status = "unknown"
		}
	}
	tagsJSON := "[]"
	if len(in.Tags) > 0 {
		if raw, err := json.Marshal(in.Tags); err == nil {
			tagsJSON = string(raw)
		}
	}
	metaJSON := "{}"
	if raw, err := json.Marshal(in.Meta); err == nil {
		metaJSON = string(raw)
	}

	tx, err := d.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var alreadyInLib int
	var existingCatCount int
	_ = tx.QueryRowContext(ctx, `SELECT in_library FROM manga_items WHERE id = ?`, itemID).Scan(&alreadyInLib)
	_ = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM manga_item_categories WHERE manga_id = ?`, itemID).Scan(&existingCatCount)

	_, err = tx.ExecContext(ctx, `
		INSERT INTO manga_items (
			id, source_key, source_url, title, author, description, genres_json,
			status, cover_url, in_library, favorited_at, created_at, updated_at, metadata
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title       = CASE WHEN excluded.title != '' THEN excluded.title ELSE manga_items.title END,
			author      = CASE WHEN excluded.author != '' THEN excluded.author ELSE manga_items.author END,
			description = CASE WHEN excluded.description != '' THEN excluded.description ELSE manga_items.description END,
			genres_json = CASE WHEN excluded.genres_json != '[]' THEN excluded.genres_json ELSE manga_items.genres_json END,
			status      = CASE WHEN excluded.status != 'unknown' THEN excluded.status ELSE manga_items.status END,
			cover_url   = CASE WHEN excluded.cover_url != '' THEN excluded.cover_url ELSE manga_items.cover_url END,
			in_library  = 1,
			favorited_at = CASE
				WHEN manga_items.in_library = 0 THEN excluded.favorited_at
				WHEN ? = 1 AND excluded.favorited_at > COALESCE(manga_items.favorited_at, 0) THEN excluded.favorited_at
				ELSE COALESCE(manga_items.favorited_at, excluded.favorited_at)
			END,
			updated_at  = excluded.updated_at,
			metadata    = excluded.metadata`,
		itemID, sourceID, comicID, strings.TrimSpace(in.Title), strings.TrimSpace(in.Author),
		strings.TrimSpace(in.Description), tagsJSON, status, strings.TrimSpace(in.CoverURL),
		favAt, now, now, metaJSON, in.FavoritedAtMs > 0,
	)
	if err != nil {
		return nil, fmt.Errorf("upsert manga_item: %w", err)
	}

	shouldWriteCats := !in.KeepExistingCategories || alreadyInLib == 0 || existingCatCount == 0
	if shouldWriteCats {
		catIDs := normalizeCategoryIDs(in.CategoryIDs)
		if _, err := tx.ExecContext(ctx, `DELETE FROM manga_item_categories WHERE manga_id = ?`, itemID); err != nil {
			return nil, err
		}
		for _, cid := range catIDs {
			if _, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO manga_item_categories (manga_id, category_id, added_at)
				VALUES (?, ?, ?)`,
				itemID, cid, now,
			); err != nil {
				return nil, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetLocalMangaFavorite(ctx, sourceID, comicID)
}

func normalizeCategoryIDs(in []string) []string {
	seen := make(map[string]bool, len(in))
	var out []string
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return []string{DefaultMangaCategoryUncategorized}
	}
	// If user selected concrete categories alongside 未分类, drop 未分类 automatically.
	if len(out) > 1 && seen[DefaultMangaCategoryUncategorized] {
		filtered := make([]string, 0, len(out)-1)
		for _, id := range out {
			if id != DefaultMangaCategoryUncategorized {
				filtered = append(filtered, id)
			}
		}
		return filtered
	}
	return out
}

func (d *DB) SetLocalMangaCategories(ctx context.Context, sourceID, comicID string, categoryIDs []string) (*LocalMangaFavorite, error) {
	if err := d.EnsureDefaultMangaCategories(ctx); err != nil {
		return nil, err
	}
	itemID := LocalMangaID(sourceID, comicID)
	var exists int
	if err := d.readDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM manga_items WHERE id = ? AND in_library = 1`, itemID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, sql.ErrNoRows
	}
	catIDs := normalizeCategoryIDs(categoryIDs)
	now := time.Now().UnixMilli()

	tx, err := d.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DELETE FROM manga_item_categories WHERE manga_id = ?`, itemID); err != nil {
		return nil, err
	}
	for _, cid := range catIDs {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO manga_item_categories (manga_id, category_id, added_at)
			VALUES (?, ?, ?)`,
			itemID, cid, now,
		); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE manga_items SET updated_at = ? WHERE id = ?`, now, itemID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetLocalMangaFavorite(ctx, sourceID, comicID)
}

func (d *DB) RemoveLocalMangaFavorite(ctx context.Context, sourceID, comicID string) error {
	itemID := LocalMangaID(sourceID, comicID)
	tx, err := d.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM manga_item_categories WHERE manga_id = ?`, itemID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE manga_items SET in_library = 0, updated_at = ? WHERE id = ?`, time.Now().UnixMilli(), itemID); err != nil {
		return err
	}
	return tx.Commit()
}

// ListMangaKnownRemoteIDs returns the set of remote comic IDs already recorded for a source.
// includeRemoved keeps items the user deliberately removed (in_library = 0) in the set so an
// incremental sync does not silently resurrect them.
func (d *DB) ListMangaKnownRemoteIDs(ctx context.Context, sourceID string, includeRemoved bool) (map[string]bool, error) {
	known := map[string]bool{}
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" {
		return known, nil
	}
	query := `SELECT source_url FROM manga_items WHERE source_key = ?`
	if !includeRemoved {
		query += ` AND in_library = 1`
	}
	rows, err := d.readDB.QueryContext(ctx, query, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var remoteID string
		if err := rows.Scan(&remoteID); err != nil {
			return nil, err
		}
		if remoteID = strings.TrimSpace(remoteID); remoteID != "" {
			known[remoteID] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return known, nil
}

func (d *DB) GetLocalMangaFavorite(ctx context.Context, sourceID, comicID string) (*LocalMangaFavorite, error) {
	itemID := LocalMangaID(sourceID, comicID)
	row := d.readDB.QueryRowContext(ctx, `
		SELECT id, source_key, source_url, title, COALESCE(author, ''), COALESCE(description, ''),
		       COALESCE(genres_json, '[]'), status, COALESCE(cover_url, ''),
		       COALESCE(favorited_at, created_at), COALESCE(metadata, '{}')
		FROM manga_items
		WHERE id = ? AND in_library = 1`, itemID)

	fav, err := scanLocalMangaRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if err := d.attachCategories(ctx, []*LocalMangaFavorite{fav}); err != nil {
		return nil, err
	}
	return fav, nil
}

func (d *DB) ListLocalMangaFavorites(ctx context.Context, f ListLocalMangaFavoritesFilter) (*ListLocalMangaFavoritesResult, error) {
	cats, totalAll, err := d.ListMangaCategories(ctx)
	if err != nil {
		return nil, err
	}
	if f.Page <= 0 {
		f.Page = 1
	}
	if f.Limit <= 0 || f.Limit > 100 {
		f.Limit = 30
	}

	where := []string{"m.in_library = 1"}
	args := make([]any, 0, 8)
	if cid := strings.TrimSpace(f.CategoryID); cid != "" {
		where = append(where, "EXISTS (SELECT 1 FROM manga_item_categories mc WHERE mc.manga_id = m.id AND mc.category_id = ?)")
		args = append(args, cid)
	}
	if sid := strings.TrimSpace(f.SourceID); sid != "" {
		where = append(where, "m.source_key = ?")
		args = append(args, sid)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		where = append(where, "(m.title LIKE ? OR COALESCE(m.author, '') LIKE ? OR COALESCE(m.genres_json, '') LIKE ? OR m.source_url LIKE ?)")
		args = append(args, like, like, like, like)
	}
	whereSQL := strings.Join(where, " AND ")

	var total int
	if err := d.readDB.QueryRowContext(ctx, "SELECT COUNT(1) FROM manga_items m WHERE "+whereSQL, args...).Scan(&total); err != nil {
		return nil, err
	}

	orderBy := "COALESCE(m.favorited_at, m.created_at) DESC, m.updated_at DESC"
	switch strings.ToLower(strings.TrimSpace(f.Sort)) {
	case "favorited_asc":
		orderBy = "COALESCE(m.favorited_at, m.created_at) ASC, m.updated_at ASC"
	case "updated_desc":
		orderBy = "COALESCE(m.updated_at, m.created_at) DESC, COALESCE(m.favorited_at, m.created_at) DESC"
	case "title":
		orderBy = "m.title COLLATE NOCASE ASC, COALESCE(m.favorited_at, m.created_at) DESC"
	}

	offset := (f.Page - 1) * f.Limit
	queryArgs := append(append([]any(nil), args...), f.Limit, offset)
	rows, err := d.readDB.QueryContext(ctx, `
		SELECT m.id, m.source_key, m.source_url, m.title, COALESCE(m.author, ''), COALESCE(m.description, ''),
		       COALESCE(m.genres_json, '[]'), m.status, COALESCE(m.cover_url, ''),
		       COALESCE(m.favorited_at, m.created_at), COALESCE(m.metadata, '{}')
		FROM manga_items m
		WHERE `+whereSQL+`
		ORDER BY `+orderBy+`
		LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	ptrs := make([]*LocalMangaFavorite, 0, f.Limit)
	for rows.Next() {
		fav, err := scanLocalMangaRow(rows)
		if err != nil {
			return nil, err
		}
		ptrs = append(ptrs, fav)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if err := d.attachCategories(ctx, ptrs); err != nil {
		return nil, err
	}
	items := make([]LocalMangaFavorite, len(ptrs))
	for i, p := range ptrs {
		items[i] = *p
	}

	pages := 1
	if total > 0 {
		pages = (total + f.Limit - 1) / f.Limit
	}
	return &ListLocalMangaFavoritesResult{
		Items:      items,
		Categories: cats,
		Total:      total,
		TotalAll:   totalAll,
		Page:       f.Page,
		Pages:      pages,
		HasMore:    f.Page < pages,
	}, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanLocalMangaRow(s rowScanner) (*LocalMangaFavorite, error) {
	var (
		fav      LocalMangaFavorite
		tagsJSON string
		metaJSON string
	)
	if err := s.Scan(
		&fav.ID, &fav.SourceID, &fav.ComicID, &fav.Title, &fav.Author, &fav.Description,
		&tagsJSON, &fav.Status, &fav.CoverURL, &fav.FavoritedAtMs, &metaJSON,
	); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(tagsJSON), &fav.Tags)
	_ = json.Unmarshal([]byte(metaJSON), &fav.Meta)
	fav.CategoryIDs = []string{}
	fav.CategoryNames = []string{}
	return &fav, nil
}

func (d *DB) attachCategories(ctx context.Context, items []*LocalMangaFavorite) error {
	if len(items) == 0 {
		return nil
	}
	byID := make(map[string]*LocalMangaFavorite, len(items))
	placeholders := make([]string, 0, len(items))
	args := make([]any, 0, len(items))
	for _, it := range items {
		byID[it.ID] = it
		placeholders = append(placeholders, "?")
		args = append(args, it.ID)
	}
	rows, err := d.readDB.QueryContext(ctx, `
		SELECT mc.manga_id, c.id, c.name
		FROM manga_item_categories mc
		JOIN manga_categories c ON c.id = mc.category_id
		WHERE mc.manga_id IN (`+strings.Join(placeholders, ",")+`)
		ORDER BY c.sort_order ASC, c.created_at ASC`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var mangaID, catID, catName string
		if err := rows.Scan(&mangaID, &catID, &catName); err != nil {
			return err
		}
		if it, ok := byID[mangaID]; ok {
			it.CategoryIDs = append(it.CategoryIDs, catID)
			it.CategoryNames = append(it.CategoryNames, catName)
		}
	}
	return rows.Err()
}

/* ---------- Reading progress & history ---------- */

// UpsertMangaReadingProgress records the last-read position for a comic chapter in the
// local reading library. Reading a comic that is not favorited creates an in_library=0
// item, while an existing favorite keeps its in_library flag and metadata.
func (d *DB) UpsertMangaReadingProgress(ctx context.Context, in UpsertReadingProgressInput) (*MangaReadingProgress, error) {
	sourceID := strings.TrimSpace(in.SourceID)
	comicID := strings.TrimSpace(in.ComicID)
	if sourceID == "" || comicID == "" {
		return nil, errors.New("source_id and comic_id are required")
	}
	itemID := LocalMangaID(sourceID, comicID)
	now := time.Now().UnixMilli()
	readAt := in.LastReadAtMs
	if readAt <= 0 {
		readAt = now
	}
	mode := strings.TrimSpace(in.ReadingMode)
	title := strings.TrimSpace(in.Title)
	insertTitle := title
	if insertTitle == "" {
		insertTitle = comicID
	}
	author := strings.TrimSpace(in.Author)
	coverURL := strings.TrimSpace(in.CoverURL)
	chapterID := strings.TrimSpace(in.ChapterID)
	chapterTitle := strings.TrimSpace(in.ChapterTitle)
	pageIndex := in.PageIndex
	if pageIndex < 0 {
		pageIndex = 0
	}
	totalPages := in.TotalPages
	if totalPages < 0 {
		totalPages = 0
	}

	tx, err := d.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO manga_items (
			id, source_key, source_url, title, author, cover_url, in_library,
			reading_mode, last_read_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, COALESCE(?, 0), COALESCE(NULLIF(?, ''), 'default'), ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			title = CASE
				WHEN manga_items.title IS NOT NULL AND manga_items.title != '' AND manga_items.title != manga_items.source_url
					THEN manga_items.title
				WHEN excluded.title != excluded.source_url
					THEN excluded.title
				ELSE manga_items.title
			END,
			author = CASE WHEN COALESCE(manga_items.author, '') != '' THEN manga_items.author ELSE excluded.author END,
			cover_url = CASE WHEN COALESCE(manga_items.cover_url, '') != '' THEN manga_items.cover_url ELSE excluded.cover_url END,
			in_library = manga_items.in_library,
			last_read_at = excluded.last_read_at,
			reading_mode = CASE WHEN ? != '' THEN ? ELSE manga_items.reading_mode END,
			updated_at = excluded.updated_at`,
		itemID, sourceID, comicID, insertTitle, author, coverURL, nil,
		mode, readAt, now, now, mode, mode,
	); err != nil {
		return nil, fmt.Errorf("upsert manga reading item: %w", err)
	}

	chapterRowID := ""
	if chapterID != "" {
		chapterRowID = itemID + ":chapter:" + chapterID
		insertName := chapterTitle
		if insertName == "" {
			insertName = chapterID
		}
		chapterNumber := float64(in.ChapterIndex)
		if in.ChapterIndex == 0 {
			chapterNumber = -1
		}
		isRead := 0
		if totalPages > 0 && pageIndex+1 >= totalPages {
			isRead = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO manga_chapters (
				id, manga_id, source_key, chapter_number, name, total_pages,
				last_page_read, is_read, last_read_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(manga_id, source_key) DO UPDATE SET
				chapter_number = CASE WHEN excluded.chapter_number >= 0 THEN excluded.chapter_number ELSE manga_chapters.chapter_number END,
				name = CASE WHEN excluded.name != manga_chapters.source_key THEN excluded.name ELSE manga_chapters.name END,
				total_pages = CASE WHEN excluded.total_pages > 0 THEN excluded.total_pages ELSE manga_chapters.total_pages END,
				last_page_read = excluded.last_page_read,
				is_read = excluded.is_read,
				last_read_at = excluded.last_read_at,
				updated_at = excluded.updated_at`,
			chapterRowID, itemID, chapterID, chapterNumber, insertName, totalPages,
			pageIndex, isRead, readAt, now,
		); err != nil {
			return nil, fmt.Errorf("upsert manga chapter progress: %w", err)
		}
		// Resolve the canonical row id in case the unique (manga_id, source_key)
		// conflict updated a pre-existing row with a different primary key.
		if err := tx.QueryRowContext(ctx, `
			SELECT id FROM manga_chapters WHERE manga_id = ? AND source_key = ?`,
			itemID, chapterID,
		).Scan(&chapterRowID); err != nil {
			return nil, fmt.Errorf("resolve manga chapter id: %w", err)
		}
	}

	if in.SessionID != "" || in.DeviceID != "" || in.StartedAtMs > 0 || in.EndedAtMs > 0 || in.DurationMs > 0 {
		endedAt := in.EndedAtMs
		if endedAt <= 0 {
			endedAt = now
		}
		startedAt := in.StartedAtMs
		if startedAt <= 0 {
			startedAt = endedAt - in.DurationMs
			if startedAt < 0 {
				startedAt = endedAt
			}
		}
		duration := in.DurationMs
		if duration <= 0 && endedAt >= startedAt {
			duration = endedAt - startedAt
		}
		sessionID := strings.TrimSpace(in.SessionID)
		if sessionID == "" {
			sessionID = fmt.Sprintf("sess_%d", time.Now().UnixNano())
		}
		deviceID := strings.TrimSpace(in.DeviceID)
		if deviceID == "" {
			deviceID = "default"
		}
		sessionMode := mode
		if sessionMode == "" {
			sessionMode = "default"
		}
		var chapterRef any
		if chapterRowID != "" {
			chapterRef = chapterRowID
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO manga_reading_sessions (
				id, manga_id, chapter_id, device_id, started_at, ended_at, duration_ms,
				start_page, end_page, total_pages, reading_mode, note
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				chapter_id = excluded.chapter_id,
				device_id = excluded.device_id,
				started_at = excluded.started_at,
				ended_at = excluded.ended_at,
				duration_ms = excluded.duration_ms,
				start_page = excluded.start_page,
				end_page = excluded.end_page,
				total_pages = excluded.total_pages,
				reading_mode = excluded.reading_mode,
				note = excluded.note`,
			sessionID, itemID, chapterRef, deviceID, startedAt, endedAt, duration,
			in.StartPage, pageIndex, totalPages, sessionMode, strings.TrimSpace(in.Note),
		); err != nil {
			return nil, fmt.Errorf("upsert manga reading session: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetMangaReadingProgress(ctx, sourceID, comicID)
}

// GetMangaReadingProgress returns the latest read chapter plus per-chapter progress for a
// comic, or nil when the comic has never been read.
func (d *DB) GetMangaReadingProgress(ctx context.Context, sourceID, comicID string) (*MangaReadingProgress, error) {
	sourceID = strings.TrimSpace(sourceID)
	comicID = strings.TrimSpace(comicID)
	if sourceID == "" || comicID == "" {
		return nil, errors.New("source_id and comic_id are required")
	}
	itemID := LocalMangaID(sourceID, comicID)

	var (
		progress MangaReadingProgress
		inLib    int
		lastRead sql.NullInt64
	)
	err := d.readDB.QueryRowContext(ctx, `
		SELECT id, source_key, source_url, title, in_library,
		       COALESCE(reading_mode, 'default'), last_read_at
		FROM manga_items
		WHERE id = ?`, itemID,
	).Scan(&progress.MangaID, &progress.SourceID, &progress.ComicID, &progress.Title,
		&inLib, &progress.ReadingMode, &lastRead)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if !lastRead.Valid {
		return nil, nil
	}
	progress.InLibrary = inLib == 1
	progress.LastReadAtMs = lastRead.Int64
	if strings.TrimSpace(progress.ReadingMode) == "" {
		progress.ReadingMode = "default"
	}

	rows, err := d.readDB.QueryContext(ctx, `
		SELECT source_key, name, last_page_read, total_pages, is_read, COALESCE(last_read_at, 0)
		FROM manga_chapters
		WHERE manga_id = ?
		ORDER BY COALESCE(last_read_at, 0) DESC, updated_at DESC, chapter_number DESC`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	progress.Chapters = []ReadingProgressChapter{}
	for rows.Next() {
		var (
			ch       ReadingProgressChapter
			isRead   int
			lastRead int64
		)
		if err := rows.Scan(&ch.ChapterID, &ch.ChapterTitle, &ch.PageIndex, &ch.TotalPages, &isRead, &lastRead); err != nil {
			return nil, err
		}
		ch.IsRead = isRead == 1
		ch.LastReadAtMs = lastRead
		if len(progress.Chapters) == 0 {
			progress.ChapterID = ch.ChapterID
			progress.ChapterTitle = ch.ChapterTitle
			progress.PageIndex = ch.PageIndex
			progress.TotalPages = ch.TotalPages
		}
		progress.Chapters = append(progress.Chapters, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return &progress, nil
}

// ListMangaReadingHistory returns comics with recorded reading progress, newest-read first.
func (d *DB) ListMangaReadingHistory(ctx context.Context, page, limit int) (*ListMangaReadingHistoryResult, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var total int
	if err := d.readDB.QueryRowContext(ctx, `SELECT COUNT(1) FROM manga_items WHERE last_read_at IS NOT NULL`).Scan(&total); err != nil {
		return nil, err
	}
	offset := (page - 1) * limit
	rows, err := d.readDB.QueryContext(ctx, `
		SELECT m.id, m.source_key, m.source_url, m.title, COALESCE(m.author, ''),
		       COALESCE(m.cover_url, ''), m.in_library, COALESCE(m.reading_mode, 'default'),
		       COALESCE(m.last_read_at, 0),
		       COALESCE(c.source_key, ''), COALESCE(c.name, ''),
		       COALESCE(c.last_page_read, 0), COALESCE(c.total_pages, 0)
		FROM manga_items m
		LEFT JOIN manga_chapters c ON c.id = (
			SELECT c2.id FROM manga_chapters c2
			WHERE c2.manga_id = m.id
			ORDER BY COALESCE(c2.last_read_at, 0) DESC, c2.updated_at DESC
			LIMIT 1
		)
		WHERE m.last_read_at IS NOT NULL
		ORDER BY m.last_read_at DESC, m.updated_at DESC
		LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []MangaReadingHistoryItem{}
	for rows.Next() {
		var (
			it    MangaReadingHistoryItem
			inLib int
		)
		if err := rows.Scan(
			&it.MangaID, &it.SourceID, &it.ComicID, &it.Title, &it.Author,
			&it.CoverURL, &inLib, &it.ReadingMode, &it.LastReadAtMs,
			&it.ChapterID, &it.ChapterTitle, &it.PageIndex, &it.TotalPages,
		); err != nil {
			return nil, err
		}
		it.InLibrary = inLib == 1
		if strings.TrimSpace(it.ReadingMode) == "" {
			it.ReadingMode = "default"
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	pages := 1
	if total > 0 {
		pages = (total + limit - 1) / limit
	}
	return &ListMangaReadingHistoryResult{
		Items:   items,
		Total:   total,
		Page:    page,
		Limit:   limit,
		Pages:   pages,
		HasMore: page < pages,
	}, nil
}
