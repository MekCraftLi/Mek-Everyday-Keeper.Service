package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const (
	mangaSyncModeIncremental = "incremental"
	mangaSyncModeFull        = "full"

	// mangaSyncMaxPagesCap bounds how many remote pages a single request may walk.
	mangaSyncMaxPagesCap = 50
	// PicACG is no longer paced proactively; pages are fetched back-to-back and a 429 gets
	// one short wait + retry. Pages stay modest so a mid-sync backoff fits the 60s write timeout.
	mangaSyncIncrementalPagesPica = 15
	// JM is not rate limited and returns 20 items per page.
	mangaSyncIncrementalPagesOther = 25
	mangaSyncFullPagesPica         = 8
	mangaSyncFullPagesOther        = 25
	// mangaSyncStopAfterKnown is the default watermark size for incremental syncs.
	mangaSyncStopAfterKnown = 10

	mangaBatchMaxItems = 1000

	mangaSyncStoppedWatermark  = "watermark_reached"
	mangaSyncStoppedEndOfList  = "end_of_remote"
	mangaSyncStoppedMaxPages   = "max_pages_reached"
	mangaSyncStoppedFetchError = "fetch_error"
)

func (s *Server) registerMangaLibraryRoutes() {
	s.mux.HandleFunc("GET /api/v1/manga/library/categories", s.handleMangaLibListCategories)
	s.mux.HandleFunc("POST /api/v1/manga/library/categories", s.handleMangaLibCreateCategory)
	s.mux.HandleFunc("DELETE /api/v1/manga/library/categories/{id}", s.handleMangaLibDeleteCategory)

	s.mux.HandleFunc("GET /api/v1/manga/library/favorites", s.handleMangaLibListFavorites)
	s.mux.HandleFunc("POST /api/v1/manga/library/favorites", s.handleMangaLibSaveFavorite)
	s.mux.HandleFunc("POST /api/v1/manga/library/favorites/batch", s.handleMangaLibSaveFavoritesBatch)
	s.mux.HandleFunc("GET /api/v1/manga/library/favorites/{src}/{id}", s.handleMangaLibGetFavorite)
	s.mux.HandleFunc("PUT /api/v1/manga/library/favorites/{src}/{id}/categories", s.handleMangaLibUpdateCategories)
	s.mux.HandleFunc("DELETE /api/v1/manga/library/favorites/{src}/{id}", s.handleMangaLibRemoveFavorite)

	s.mux.HandleFunc("POST /api/v1/manga/library/sync/{src}", s.handleMangaLibSyncRemote)

	s.mux.HandleFunc("PUT /api/v1/manga/library/progress/{src}/{id}", s.handleMangaLibPutProgress)
	s.mux.HandleFunc("GET /api/v1/manga/library/progress/{src}/{id}", s.handleMangaLibGetProgress)
	s.mux.HandleFunc("GET /api/v1/manga/library/history", s.handleMangaLibReadingHistory)
}

func (s *Server) handleMangaLibListCategories(w http.ResponseWriter, r *http.Request) {
	cats, totalAll, err := s.db.ListMangaCategories(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"categories": cats,
		"total_all":  totalAll,
	})
}

func (s *Server) handleMangaLibCreateCategory(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	cat, err := s.db.CreateMangaCategory(r.Context(), body.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, "category_create_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, cat)
}

func (s *Server) handleMangaLibDeleteCategory(w http.ResponseWriter, r *http.Request) {
	if err := s.db.DeleteMangaCategory(r.Context(), r.PathValue("id")); err != nil {
		writeError(w, http.StatusBadRequest, "category_delete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleMangaLibListFavorites(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	res, err := s.db.ListLocalMangaFavorites(r.Context(), sqlite.ListLocalMangaFavoritesFilter{
		CategoryID: q.Get("category"),
		SourceID:   q.Get("source"),
		Query:      q.Get("q"),
		Sort:       q.Get("sort"),
		Page:       queryInt(r, "page", 1),
		Limit:      queryInt(r, "limit", 40),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaLibGetFavorite(w http.ResponseWriter, r *http.Request) {
	fav, err := s.db.GetLocalMangaFavorite(r.Context(), r.PathValue("src"), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if fav == nil {
		writeJSON(w, http.StatusOK, map[string]any{"favorited": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorited": true, "item": fav})
}

func (s *Server) handleMangaLibSaveFavorite(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SourceID               string                       `json:"source_id"`
		ComicID                string                       `json:"comic_id"`
		Title                  string                       `json:"title"`
		Author                 string                       `json:"author"`
		Description            string                       `json:"description"`
		Tags                   []string                     `json:"tags"`
		CoverURL               string                       `json:"cover_url"`
		Status                 string                       `json:"status"`
		CategoryIDs            []string                     `json:"category_ids"`
		Meta                   sqlite.MangaFavoriteMetadata `json:"meta"`
		SyncRemote             bool                         `json:"sync_remote"`
		KeepExistingCategories bool                         `json:"keep_existing_categories"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	fav, err := s.db.UpsertLocalMangaFavorite(r.Context(), sqlite.UpsertMangaFavoriteInput{
		SourceID:               body.SourceID,
		ComicID:                body.ComicID,
		Title:                  body.Title,
		Author:                 body.Author,
		Description:            body.Description,
		Tags:                   body.Tags,
		CoverURL:               body.CoverURL,
		Status:                 body.Status,
		CategoryIDs:            body.CategoryIDs,
		Meta:                   body.Meta,
		KeepExistingCategories: body.KeepExistingCategories,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "save_favorite_failed", err.Error())
		return
	}

	remoteNote := ""
	remoteSynced := false
	remoteErr := ""
	if body.SyncRemote && s.mangaSvc != nil {
		if src, ok := s.mangaSvc.Registry.Get(body.SourceID); ok {
			if soc, ok := src.(manga.SocialSource); ok {
				alreadyFavorite := false
				if det, derr := src.Detail(r.Context(), body.ComicID); derr == nil && det != nil {
					alreadyFavorite = det.IsFavorite
				}
				if alreadyFavorite {
					remoteSynced = true
					remoteNote = "已在远端收藏"
				} else if res, err := soc.ToggleFavorite(r.Context(), body.ComicID); err != nil {
					remoteErr = err.Error()
				} else {
					remoteSynced = true
					if res != nil {
						remoteNote = res.Message
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"favorited":     true,
		"item":          fav,
		"remote_note":   remoteNote,
		"remote_synced": remoteSynced,
		"remote_error":  remoteErr,
	})
}

// batchFavoriteItem is one entry of a batch import. It embeds manga.ComicSummary so the
// canonical `"id"` payload keeps working, and adds `"comic_id"` plus `"description"` /
// `"status"` because companion clients post those field names.
type batchFavoriteItem struct {
	manga.ComicSummary
	ComicID     string `json:"comic_id"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// remoteID prefers `"id"` and falls back to `"comic_id"`, so either spelling imports.
func (b batchFavoriteItem) remoteID() string {
	if id := strings.TrimSpace(b.ID); id != "" {
		return id
	}
	return strings.TrimSpace(b.ComicID)
}

// handleMangaLibSaveFavoritesBatch imports a batch of remote comic summaries in one call.
// It is the bulk counterpart of handleMangaLibSaveFavorite and its upsert path is shared
// through saveRemoteFavorite, so folder sync, incremental sync and batch imports cannot drift.
func (s *Server) handleMangaLibSaveFavoritesBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SourceID               string              `json:"source_id"`
		CategoryIDs            []string            `json:"category_ids"`
		SkipExisting           bool                `json:"skip_existing"`
		KeepExistingCategories *bool               `json:"keep_existing_categories"`
		Items                  []batchFavoriteItem `json:"items"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	srcID := strings.TrimSpace(body.SourceID)
	if srcID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "source_id is required")
		return
	}
	if len(body.Items) == 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "items is required")
		return
	}
	if len(body.Items) > mangaBatchMaxItems {
		writeError(w, http.StatusBadRequest, "bad_request", "too many items in one batch")
		return
	}
	// Batch imports are explicit user intent: default to preserving curated categories.
	keepExisting := true
	if body.KeepExistingCategories != nil {
		keepExisting = *body.KeepExistingCategories
	}
	ctx := r.Context()

	activeIDs := map[string]bool{}
	if body.SkipExisting {
		var err error
		// Only active items count as existing; a locally removed comic may be re-imported.
		activeIDs, err = s.db.ListMangaKnownRemoteIDs(ctx, srcID, false)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "db_error", err.Error())
			return
		}
	}

	imported, skipped, failed := 0, 0, 0
	for _, raw := range body.Items {
		comicID := raw.remoteID()
		if itemSrc := strings.TrimSpace(raw.SourceID); itemSrc != "" && itemSrc != srcID {
			failed++
			continue
		}
		if comicID == "" {
			failed++
			continue
		}
		if body.SkipExisting && activeIDs[comicID] {
			skipped++
			continue
		}
		it := raw.ComicSummary
		it.ID = comicID
		it.SourceID = srcID
		if err := s.saveRemoteFavorite(ctx, srcID, it, raw.Description, raw.Status, body.CategoryIDs, keepExisting, 0); err != nil {
			failed++
			continue
		}
		imported++
	}

	_, totalAll, _ := s.db.ListMangaCategories(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"source_id":   srcID,
		"imported":    imported,
		"skipped":     skipped,
		"failed":      failed,
		"total_local": totalAll,
	})
}

func (s *Server) handleMangaLibUpdateCategories(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CategoryIDs []string `json:"category_ids"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	fav, err := s.db.SetLocalMangaCategories(r.Context(), r.PathValue("src"), r.PathValue("id"), body.CategoryIDs)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "not_found", "favorite not found in local library")
			return
		}
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": fav})
}

func (s *Server) handleMangaLibRemoveFavorite(w http.ResponseWriter, r *http.Request) {
	srcID := r.PathValue("src")
	comicID := r.PathValue("id")
	if err := s.db.RemoveLocalMangaFavorite(r.Context(), srcID, comicID); err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	remoteSynced := false
	remoteErr := ""
	if r.URL.Query().Get("sync_remote") == "1" && s.mangaSvc != nil {
		if src, ok := s.mangaSvc.Registry.Get(srcID); ok {
			if soc, ok := src.(manga.SocialSource); ok {
				det, derr := src.Detail(r.Context(), comicID)
				switch {
				case derr != nil:
					remoteErr = derr.Error()
				case det == nil || !det.IsFavorite:
					// Idempotent remove: already not favorited remotely, so don't toggle it back on.
					remoteSynced = true
				default:
					if _, err := soc.ToggleFavorite(r.Context(), comicID); err != nil {
						remoteErr = err.Error()
					} else {
						remoteSynced = true
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"favorited":     false,
		"remote_synced": remoteSynced,
		"remote_error":  remoteErr,
	})
}

// mapRemoteFolderToLocalCategory maps JM folder names (纯爱 / 性欲 / 神人) onto the 4 local categories.
func mapRemoteFolderToLocalCategory(folderName string) string {
	n := strings.TrimSpace(folderName)
	switch {
	case strings.Contains(n, "纯爱") || strings.Contains(n, "純愛"):
		return sqlite.DefaultMangaCategoryPureLove
	case strings.Contains(n, "性欲") || strings.Contains(n, "⭐") || strings.Contains(n, "星语"):
		return sqlite.DefaultMangaCategoryStarTalk
	case strings.Contains(n, "神人"):
		return sqlite.DefaultMangaCategoryShenren
	default:
		return sqlite.DefaultMangaCategoryUncategorized
	}
}

// isDefaultJMFolder reports whether a JM favorite folder is the built-in default folder,
// which the unfiltered favorites pass already covers.
func isDefaultJMFolder(folder manga.FavoriteFolder) bool {
	id := strings.TrimSpace(folder.ID)
	if id == "" || id == "0" {
		return true
	}
	name := strings.TrimSpace(folder.Name)
	if name == "" {
		return false
	}
	lower := strings.ToLower(name)
	if lower == "default" || lower == "default favorites" {
		return true
	}
	return strings.Contains(name, "默认收藏") || strings.Contains(name, "默認收藏") || name == "默认" || name == "默認"
}

/* ---------- Shared favorite upsert ---------- */

// saveRemoteFavorite persists one remote comic summary into the local library. Every import
// path (folder pass, incremental/full sync, batch handler) funnels through here so metadata
// mapping and the 未分类 fallback stay in exactly one place.
func (s *Server) saveRemoteFavorite(ctx context.Context, sourceID string, it manga.ComicSummary, description, status string, categoryIDs []string, keepExistingCategories bool, favoritedAtMs int64) error {
	if len(categoryIDs) == 0 {
		categoryIDs = []string{sqlite.DefaultMangaCategoryUncategorized}
	}
	_, err := s.db.UpsertLocalMangaFavorite(ctx, sqlite.UpsertMangaFavoriteInput{
		SourceID:               sourceID,
		ComicID:                it.ID,
		Title:                  it.Title,
		Author:                 it.Author,
		Description:            description,
		Tags:                   it.Tags,
		CoverURL:               it.CoverURL,
		Status:                 status,
		FavoritedAtMs:          favoritedAtMs,
		CategoryIDs:            categoryIDs,
		Meta:                   mangaFavoriteMetadata(it),
		KeepExistingCategories: keepExistingCategories,
	})
	return err
}

func mangaFavoriteMetadata(it manga.ComicSummary) sqlite.MangaFavoriteMetadata {
	return sqlite.MangaFavoriteMetadata{
		Pages:     it.Pages,
		Episodes:  it.Episodes,
		Likes:     it.Likes,
		Views:     it.Views,
		Category:  it.Category,
		Finished:  it.Finished,
		UpdatedAt: it.UpdatedAt,
	}
}

/* ---------- Remote favorites sync ---------- */

type mangaSyncRequest struct {
	Mode           string `json:"mode"`
	StartPage      int    `json:"start_page"`
	MaxPages       int    `json:"max_pages"`
	StopAfterKnown *int   `json:"stop_after_known"`
	IncludeRemoved *bool  `json:"include_removed"`
}

type mangaSyncOptions struct {
	Mode           string
	StartPage      int
	MaxPages       int
	StopAfterKnown int
	IncludeRemoved bool
}

func (o mangaSyncOptions) incremental() bool { return o.Mode == mangaSyncModeIncremental }

// normalizeMangaSyncOptions applies defaults while keeping `{"max_pages": 0}` (and an absent
// body) working exactly as before: an omitted mode now means incremental.
func normalizeMangaSyncOptions(sourceID string, req mangaSyncRequest) (mangaSyncOptions, error) {
	opts := mangaSyncOptions{Mode: strings.ToLower(strings.TrimSpace(req.Mode))}
	switch opts.Mode {
	case "":
		opts.Mode = mangaSyncModeIncremental
	case mangaSyncModeIncremental, mangaSyncModeFull:
	default:
		return mangaSyncOptions{}, errors.New(`mode must be "incremental" or "full"`)
	}
	incremental := opts.incremental()

	opts.StartPage = req.StartPage
	if opts.StartPage <= 0 {
		opts.StartPage = 1
	}

	opts.MaxPages = req.MaxPages
	if opts.MaxPages <= 0 || opts.MaxPages > mangaSyncMaxPagesCap {
		switch {
		case incremental && sourceID == "pica":
			opts.MaxPages = mangaSyncIncrementalPagesPica
		case incremental:
			opts.MaxPages = mangaSyncIncrementalPagesOther
		case sourceID == "pica":
			opts.MaxPages = mangaSyncFullPagesPica
		default:
			opts.MaxPages = mangaSyncFullPagesOther
		}
	}

	opts.StopAfterKnown = 0
	if incremental {
		opts.StopAfterKnown = mangaSyncStopAfterKnown
	}
	if req.StopAfterKnown != nil {
		opts.StopAfterKnown = *req.StopAfterKnown
		if opts.StopAfterKnown < 0 {
			opts.StopAfterKnown = 0
		}
	}

	// Keeping removed items in the known set is the safe default: an incremental sync must
	// never resurrect a comic the user deleted locally.
	opts.IncludeRemoved = true
	if req.IncludeRemoved != nil {
		opts.IncludeRemoved = *req.IncludeRemoved
	}
	return opts, nil
}

// newestFirstFavorites is implemented by sources whose Favorites() pages are already ordered
// newest-favorited-first. Sources that list oldest-first can opt out and the sync will walk
// pages from the tail instead.
type newestFirstFavorites interface {
	FavoritesNewestFirst() bool
}

func favoritesAreNewestFirst(src manga.Source) bool {
	if v, ok := src.(newestFirstFavorites); ok {
		return v.FavoritesNewestFirst()
	}
	return true
}

type mangaSyncStats struct {
	imported        int
	newImported     int
	skippedExisting int
	failed          int
}

// favoriteScanner walks favorites pages for one folder, always yielding items in
// newest-favorited-first order. When the remote lists oldest-first the scanner addresses
// pages from the tail (Pages, Pages-1, ...) and reverses each page's items.
type favoriteScanner struct {
	fetch       func(page int) (*manga.FavoritesPage, error)
	newestFirst bool
	totalPages  int
	maxPages    int

	consumed  int   // pages walked, used to compute the next start_page cursor
	lastCount int   // items returned by the last fetched page
	lastErr   error // first fetch error, if any
	lastPage  *manga.FavoritesPage
}

// scan walks up to maxPages pages starting at cursor (1-based, counted from the head when
// newestFirst and from the tail otherwise) and calls visit for each item. visit returns false
// to stop the walk early (e.g. a watermark was reached).
func (fs *favoriteScanner) scan(cursor int, visit func(manga.ComicSummary) bool) {
	if cursor <= 0 {
		cursor = 1
	}
	if !fs.newestFirst && fs.totalPages <= 0 {
		// Tail addressing needs the page count up front; learn it from the first page.
		if fp, err := fs.fetch(1); err != nil || fp == nil {
			fs.lastErr = err
			return
		} else if fp.Pages > 0 {
			fs.totalPages = fp.Pages
		}
	}

	for i := 0; i < fs.maxPages; i++ {
		page := cursor
		if fs.newestFirst {
			if fs.totalPages > 0 && page > fs.totalPages {
				break
			}
		} else {
			page = fs.totalPages - cursor + 1
			if page < 1 {
				break
			}
		}
		fp, err := fs.fetch(page)
		if err != nil || fp == nil {
			fs.lastErr = err
			return
		}
		fs.consumed++
		fs.lastCount = len(fp.Items)
		fs.lastPage = fp
		if fs.totalPages <= 0 && fp.Pages > 0 {
			fs.totalPages = fp.Pages
		}
		if len(fp.Items) == 0 {
			return
		}
		stop := false
		if fs.newestFirst {
			for _, it := range fp.Items {
				if !visit(it) {
					stop = true
					break
				}
			}
		} else {
			for j := len(fp.Items) - 1; j >= 0; j-- {
				if !visit(fp.Items[j]) {
					stop = true
					break
				}
			}
		}
		cursor++
		if stop {
			return
		}
	}
}

// nextStartPage is the start_page a follow-up call should use to continue this walk.
func (fs *favoriteScanner) nextStartPage(start int) int {
	if start <= 0 {
		start = 1
	}
	return start + fs.consumed
}

// hasMorePages reports whether pages remain after the walk.
func (fs *favoriteScanner) hasMorePages(start int) bool {
	next := fs.nextStartPage(start)
	if fs.totalPages > 0 {
		return next <= fs.totalPages
	}
	// Unknown page count: assume more pages while the last page came back non-empty.
	return fs.lastCount > 0
}

func (s *Server) handleMangaLibSyncRemote(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}

	var req mangaSyncRequest
	// The body is optional: `{}`, `{"max_pages": 0}` and an empty body must all keep working.
	_ = json.NewDecoder(r.Body).Decode(&req)
	opts, err := normalizeMangaSyncOptions(src.ID(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	incremental := opts.incremental()
	ctx := r.Context()

	known, err := s.db.ListMangaKnownRemoteIDs(ctx, src.ID(), opts.IncludeRemoved)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}

	pagesFetched := 0
	fetchPage := func(folder string) func(page int) (*manga.FavoritesPage, error) {
		return func(page int) (*manga.FavoritesPage, error) {
			fp, err := ac.Favorites(ctx, page, folder)
			if err == nil && fp != nil {
				pagesFetched++
			}
			return fp, err
		}
	}

	// The unfiltered first page yields the JM folder list and the remote page count, which a
	// tail-first walk needs before it can address pages.
	probe, err := ac.Favorites(ctx, 1, "")
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	pagesFetched++

	newestFirst := favoritesAreNewestFirst(src)
	totalPages := probe.Pages
	if totalPages <= 0 && probe.Page > 0 {
		totalPages = probe.Page
	}

	stats := &mangaSyncStats{}
	comicCategory := make(map[string][]string, len(probe.Items))
	folderItems := make(map[string]manga.ComicSummary)
	var folderItemOrder []string

	// Pass 1 (JM only): map folder membership onto the local 4 categories and retain
	// non-default folder summaries. The main pass performs the regular upserts; any
	// comic that only appears in a non-default folder is rescued by Pass 3 below.
	if len(probe.Folders) > 0 {
		for _, folder := range probe.Folders {
			localCat := mapRemoteFolderToLocalCategory(folder.Name)
			retainForFolderOnly := !isDefaultJMFolder(folder)
			scanner := &favoriteScanner{
				fetch:       fetchPage(folder.ID),
				newestFirst: newestFirst,
				maxPages:    opts.MaxPages,
			}
			consecutiveKnown := 0
			hitWatermark := false
			scanner.scan(opts.StartPage, func(it manga.ComicSummary) bool {
				if it.ID == "" {
					return true
				}
				comicCategory[it.ID] = append(comicCategory[it.ID], localCat)
				if retainForFolderOnly {
					if _, seen := folderItems[it.ID]; !seen {
						folderItems[it.ID] = it
						folderItemOrder = append(folderItemOrder, it.ID)
					}
				}
				if !incremental || !known[it.ID] {
					consecutiveKnown = 0
					return true
				}
				consecutiveKnown++
				if opts.StopAfterKnown > 0 && consecutiveKnown >= opts.StopAfterKnown {
					hitWatermark = true
					return false
				}
				return true
			})
			if hitWatermark {
				// Every folder keeps its own newest-first head, so later folders still get
				// scanned for fresh items.
				continue
			}
		}
	}

	// Pass 2: the only writer. Walks newest-favorited-first and stops as soon as it has seen
	// StopAfterKnown consecutive comics that already exist locally.
	pageOneServed := false
	scanner := &favoriteScanner{
		fetch: func(page int) (*manga.FavoritesPage, error) {
			if page == 1 && !pageOneServed {
				pageOneServed = true
				return probe, nil
			}
			return fetchPage("")(page)
		},
		newestFirst: newestFirst,
		totalPages:  totalPages,
		maxPages:    opts.MaxPages,
	}
	consecutiveKnown := 0
	stoppedReason := ""
	baseMs := time.Now().UnixMilli()
	syncIndex := 0
	pass2Seen := make(map[string]bool)
	scanner.scan(opts.StartPage, func(it manga.ComicSummary) bool {
		if it.ID == "" {
			stats.failed++
			return true
		}
		pass2Seen[it.ID] = true
		favAtMs := baseMs - int64(syncIndex)
		syncIndex++
		knownBefore := known[it.ID]
		if incremental && knownBefore {
			consecutiveKnown++
			stats.skippedExisting++
			if opts.StopAfterKnown > 0 && consecutiveKnown >= opts.StopAfterKnown {
				stoppedReason = mangaSyncStoppedWatermark
				return false
			}
			return true
		}
		// A genuinely unseen comic resets the watermark so re-favorites interleaved with new
		// ones cannot stop the walk early.
		consecutiveKnown = 0
		if err := s.saveRemoteFavorite(ctx, src.ID(), it, "", "", comicCategory[it.ID], true, favAtMs); err != nil {
			stats.failed++
			return true
		}
		stats.imported++
		if !knownBefore {
			stats.newImported++
			known[it.ID] = true
		}
		return true
	})

	// Pass 3 (JM folder-only correction): comics that appear only in non-default folders
	// and were absent from the unfiltered pass are persisted here, deduped by comic ID.
	for _, id := range folderItemOrder {
		if pass2Seen[id] {
			continue
		}
		it := folderItems[id]
		if it.ID == "" {
			continue
		}
		favAtMs := baseMs - int64(syncIndex)
		syncIndex++
		knownBefore := known[it.ID]
		if incremental && knownBefore {
			stats.skippedExisting++
			continue
		}
		if err := s.saveRemoteFavorite(ctx, src.ID(), it, "", "", comicCategory[it.ID], true, favAtMs); err != nil {
			stats.failed++
			continue
		}
		stats.imported++
		if !knownBefore {
			stats.newImported++
			known[it.ID] = true
		}
	}

	nextPage := scanner.nextStartPage(opts.StartPage)
	hasMore := scanner.hasMorePages(opts.StartPage)
	switch {
	case stoppedReason != "":
	case scanner.lastErr != nil:
		stoppedReason = mangaSyncStoppedFetchError
	case !hasMore:
		stoppedReason = mangaSyncStoppedEndOfList
	default:
		stoppedReason = mangaSyncStoppedMaxPages
	}

	cats, totalAll, _ := s.db.ListMangaCategories(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"source_id":        src.ID(),
		"mode":             opts.Mode,
		"imported":         stats.imported,
		"new_imported":     stats.newImported,
		"skipped_existing": stats.skippedExisting,
		"failed":           stats.failed,
		"pages_fetched":    pagesFetched,
		"total_remote":     probe.Total,
		"total_local":      totalAll,
		"next_page":        nextPage,
		"has_more":         hasMore,
		"stopped_reason":   stoppedReason,
		"categories":       cats,
	})
}

/* ---------- Local reading progress & history ---------- */

type mangaLibProgressResponse struct {
	OK    bool `json:"ok"`
	Found bool `json:"found"`
	*sqlite.MangaReadingProgress
}

type mangaLibHistoryResponse struct {
	OK bool `json:"ok"`
	*sqlite.ListMangaReadingHistoryResult
}

func (s *Server) handleMangaLibPutProgress(w http.ResponseWriter, r *http.Request) {
	srcID := strings.TrimSpace(r.PathValue("src"))
	comicID := strings.TrimSpace(r.PathValue("id"))
	if srcID == "" || comicID == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "source and comic id are required")
		return
	}
	var body struct {
		Title        string `json:"title"`
		ComicTitle   string `json:"comic_title"`
		Author       string `json:"author"`
		CoverURL     string `json:"cover_url"`
		ChapterID    string `json:"chapter_id"`
		ChapterTitle string `json:"chapter_title"`
		ChapterName  string `json:"chapter_name"`
		ChapterIndex int    `json:"chapter_index"`
		PageIndex    *int   `json:"page_index"`
		LastPage     *int   `json:"last_page"`
		Page         *int   `json:"page"`
		TotalPages   int    `json:"total_pages"`
		ReadingMode  string `json:"reading_mode"`
		LastReadAtMs int64  `json:"last_read_at_ms"`
		DeviceID     string `json:"device_id"`
		SessionID    string `json:"session_id"`
		StartedAtMs  int64  `json:"started_at_ms"`
		EndedAtMs    int64  `json:"ended_at_ms"`
		DurationMs   int64  `json:"duration_ms"`
		StartPage    int    `json:"start_page"`
		Note         string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		title = strings.TrimSpace(body.ComicTitle)
	}
	chapterTitle := strings.TrimSpace(body.ChapterTitle)
	if chapterTitle == "" {
		chapterTitle = strings.TrimSpace(body.ChapterName)
	}
	pageIndex := 0
	switch {
	case body.PageIndex != nil:
		pageIndex = *body.PageIndex
	case body.LastPage != nil:
		pageIndex = *body.LastPage
	case body.Page != nil:
		pageIndex = *body.Page
	}

	progress, err := s.db.UpsertMangaReadingProgress(r.Context(), sqlite.UpsertReadingProgressInput{
		SourceID:     srcID,
		ComicID:      comicID,
		Title:        title,
		Author:       body.Author,
		CoverURL:     body.CoverURL,
		ChapterID:    body.ChapterID,
		ChapterTitle: chapterTitle,
		ChapterIndex: body.ChapterIndex,
		PageIndex:    pageIndex,
		TotalPages:   body.TotalPages,
		ReadingMode:  body.ReadingMode,
		LastReadAtMs: body.LastReadAtMs,
		SessionID:    body.SessionID,
		DeviceID:     body.DeviceID,
		StartedAtMs:  body.StartedAtMs,
		EndedAtMs:    body.EndedAtMs,
		DurationMs:   body.DurationMs,
		StartPage:    body.StartPage,
		Note:         body.Note,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "progress_save_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mangaLibProgressResponse{
		OK:                   true,
		Found:                true,
		MangaReadingProgress: progress,
	})
}

func (s *Server) handleMangaLibGetProgress(w http.ResponseWriter, r *http.Request) {
	srcID := strings.TrimSpace(r.PathValue("src"))
	comicID := strings.TrimSpace(r.PathValue("id"))
	progress, err := s.db.GetMangaReadingProgress(r.Context(), srcID, comicID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	if progress == nil {
		writeJSON(w, http.StatusOK, mangaLibProgressResponse{OK: true, Found: false})
		return
	}
	writeJSON(w, http.StatusOK, mangaLibProgressResponse{
		OK:                   true,
		Found:                true,
		MangaReadingProgress: progress,
	})
}

func (s *Server) handleMangaLibReadingHistory(w http.ResponseWriter, r *http.Request) {
	res, err := s.db.ListMangaReadingHistory(r.Context(), queryInt(r, "page", 1), queryInt(r, "limit", 30))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, mangaLibHistoryResponse{
		OK:                            true,
		ListMangaReadingHistoryResult: res,
	})
}
