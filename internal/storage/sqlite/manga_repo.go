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
			favorited_at = COALESCE(manga_items.favorited_at, excluded.favorited_at),
			updated_at  = excluded.updated_at,
			metadata    = excluded.metadata`,
		itemID, sourceID, comicID, strings.TrimSpace(in.Title), strings.TrimSpace(in.Author),
		strings.TrimSpace(in.Description), tagsJSON, status, strings.TrimSpace(in.CoverURL),
		favAt, now, now, metaJSON,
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

	offset := (f.Page - 1) * f.Limit
	queryArgs := append(append([]any(nil), args...), f.Limit, offset)
	rows, err := d.readDB.QueryContext(ctx, `
		SELECT m.id, m.source_key, m.source_url, m.title, COALESCE(m.author, ''), COALESCE(m.description, ''),
		       COALESCE(m.genres_json, '[]'), m.status, COALESCE(m.cover_url, ''),
		       COALESCE(m.favorited_at, m.created_at), COALESCE(m.metadata, '{}')
		FROM manga_items m
		WHERE `+whereSQL+`
		ORDER BY COALESCE(m.favorited_at, m.created_at) DESC, m.updated_at DESC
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
