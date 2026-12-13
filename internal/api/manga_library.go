package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func (s *Server) registerMangaLibraryRoutes() {
	s.mux.HandleFunc("GET /api/v1/manga/library/categories", s.handleMangaLibListCategories)
	s.mux.HandleFunc("POST /api/v1/manga/library/categories", s.handleMangaLibCreateCategory)
	s.mux.HandleFunc("DELETE /api/v1/manga/library/categories/{id}", s.handleMangaLibDeleteCategory)

	s.mux.HandleFunc("GET /api/v1/manga/library/favorites", s.handleMangaLibListFavorites)
	s.mux.HandleFunc("POST /api/v1/manga/library/favorites", s.handleMangaLibSaveFavorite)
	s.mux.HandleFunc("GET /api/v1/manga/library/favorites/{src}/{id}", s.handleMangaLibGetFavorite)
	s.mux.HandleFunc("PUT /api/v1/manga/library/favorites/{src}/{id}/categories", s.handleMangaLibUpdateCategories)
	s.mux.HandleFunc("DELETE /api/v1/manga/library/favorites/{src}/{id}", s.handleMangaLibRemoveFavorite)

	s.mux.HandleFunc("POST /api/v1/manga/library/sync/{src}", s.handleMangaLibSyncRemote)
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
		SourceID    string                       `json:"source_id"`
		ComicID     string                       `json:"comic_id"`
		Title       string                       `json:"title"`
		Author      string                       `json:"author"`
		Description string                       `json:"description"`
		Tags        []string                     `json:"tags"`
		CoverURL    string                       `json:"cover_url"`
		Status      string                       `json:"status"`
		CategoryIDs []string                     `json:"category_ids"`
		Meta        sqlite.MangaFavoriteMetadata `json:"meta"`
		SyncRemote  bool                         `json:"sync_remote"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	fav, err := s.db.UpsertLocalMangaFavorite(r.Context(), sqlite.UpsertMangaFavoriteInput{
		SourceID:    body.SourceID,
		ComicID:     body.ComicID,
		Title:       body.Title,
		Author:      body.Author,
		Description: body.Description,
		Tags:        body.Tags,
		CoverURL:    body.CoverURL,
		Status:      body.Status,
		CategoryIDs: body.CategoryIDs,
		Meta:        body.Meta,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "save_favorite_failed", err.Error())
		return
	}

	remoteNote := ""
	if body.SyncRemote && s.mangaSvc != nil {
		if src, ok := s.mangaSvc.Registry.Get(body.SourceID); ok {
			if soc, ok := src.(manga.SocialSource); ok {
				if res, err := soc.ToggleFavorite(r.Context(), body.ComicID); err == nil && res != nil {
					remoteNote = res.Message
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"favorited":   true,
		"item":        fav,
		"remote_note": remoteNote,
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
	if r.URL.Query().Get("sync_remote") == "1" && s.mangaSvc != nil {
		if src, ok := s.mangaSvc.Registry.Get(srcID); ok {
			if soc, ok := src.(manga.SocialSource); ok {
				_, _ = soc.ToggleFavorite(r.Context(), comicID)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"favorited": false})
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
	var body struct {
		MaxPages int `json:"max_pages"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	maxPages := body.MaxPages
	if maxPages <= 0 || maxPages > 50 {
		if src.ID() == "pica" {
			maxPages = 8 // PicACG is 1.1s rate-limited per page; sync 8 pages (~160 items) per tap cleanly
		} else {
			maxPages = 25
		}
	}

	imported := 0
	pagesFetched := 0
	var folders []manga.FavoriteFolder

	// First pass: fetch foldered favorites for JM so folder mapping is preserved.
	firstPage, err := ac.Favorites(r.Context(), 1, "")
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	folders = firstPage.Folders

	// Map each comic's folder -> local category for sources with folders (JM).
	comicCategory := map[string][]string{}
	if len(folders) > 0 {
		for _, fl := range folders {
			localCat := mapRemoteFolderToLocalCategory(fl.Name)
			for p := 1; p <= maxPages; p++ {
				fp, err := ac.Favorites(r.Context(), p, fl.ID)
				if err != nil || len(fp.Items) == 0 {
					break
				}
				pagesFetched++
				for _, it := range fp.Items {
					comicCategory[it.ID] = append(comicCategory[it.ID], localCat)
					_, _ = s.db.UpsertLocalMangaFavorite(r.Context(), sqlite.UpsertMangaFavoriteInput{
						SourceID: src.ID(),
						ComicID:  it.ID,
						Title:    it.Title,
						Author:   it.Author,
						Tags:     it.Tags,
						CoverURL: it.CoverURL,
						CategoryIDs: comicCategory[it.ID],
						Meta: sqlite.MangaFavoriteMetadata{
							Pages:     it.Pages,
							Episodes:  it.Episodes,
							Likes:     it.Likes,
							Views:     it.Views,
							Category:  it.Category,
							Finished:  it.Finished,
							UpdatedAt: it.UpdatedAt,
						},
						KeepExistingCategories: true,
					})
					imported++
				}
				if !fp.HasMore || p >= fp.Pages {
					break
				}
			}
		}
	}

	// Main pass: fetch all favorites (catches unfoldered JM items & PicACG favorites -> 未分类).
	upsertPage := func(fp *manga.FavoritesPage) {
		for _, it := range fp.Items {
			cats := comicCategory[it.ID]
			if len(cats) == 0 {
				cats = []string{sqlite.DefaultMangaCategoryUncategorized}
			}
			_, _ = s.db.UpsertLocalMangaFavorite(r.Context(), sqlite.UpsertMangaFavoriteInput{
				SourceID:    src.ID(),
				ComicID:     it.ID,
				Title:       it.Title,
				Author:      it.Author,
				Tags:        it.Tags,
				CoverURL:    it.CoverURL,
				CategoryIDs: cats,
				Meta: sqlite.MangaFavoriteMetadata{
					Pages:     it.Pages,
					Episodes:  it.Episodes,
					Likes:     it.Likes,
					Views:     it.Views,
					Category:  it.Category,
					Finished:  it.Finished,
					UpdatedAt: it.UpdatedAt,
				},
				KeepExistingCategories: true,
			})
			imported++
		}
	}

	pagesFetched++
	upsertPage(firstPage)
	for p := 2; p <= maxPages; p++ {
		if !firstPage.HasMore || p > firstPage.Pages {
			break
		}
		fp, err := ac.Favorites(r.Context(), p, "")
		if err != nil || len(fp.Items) == 0 {
			break
		}
		pagesFetched++
		upsertPage(fp)
		if !fp.HasMore || p >= fp.Pages {
			break
		}
	}

	cats, totalAll, _ := s.db.ListMangaCategories(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"source_id":     src.ID(),
		"imported":      imported,
		"pages_fetched": pagesFetched,
		"total_remote":  firstPage.Total,
		"total_local":   totalAll,
		"categories":    cats,
	})
}
