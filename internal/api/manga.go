package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func (s *Server) SetMangaService(svc *manga.Service) {
	s.mangaSvc = svc
}

func (s *Server) registerMangaRoutes() {
	s.mux.HandleFunc("GET /api/v1/manga/schema", s.handleMangaSchema)
	s.mux.HandleFunc("GET /api/v1/manga/sources", s.handleMangaSources)
	s.mux.HandleFunc("POST /api/v1/manga/translate", s.handleMangaTranslate)
	s.mux.HandleFunc("GET /api/v1/manga/proxy/status", s.handleMangaProxyStatus)
	s.mux.HandleFunc("POST /api/v1/manga/proxy/probe", s.handleMangaProxyProbe)
	s.mux.HandleFunc("POST /api/v1/manga/proxy/select", s.handleMangaProxySelect)

	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/home", s.handleMangaHome)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/categories", s.handleMangaCategories)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/keywords", s.handleMangaKeywords)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/leaderboard", s.handleMangaLeaderboard)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/random", s.handleMangaRandom)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/filter", s.handleMangaFilter)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/search", s.handleMangaSearch)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/comics/{id}", s.handleMangaDetail)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/chapters/{cid}", s.handleMangaChapter)

	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/comics/{id}/comments", s.handleMangaComments)
	s.mux.HandleFunc("POST /api/v1/manga/sources/{src}/comics/{id}/comments", s.handleMangaPostComment)
	s.mux.HandleFunc("POST /api/v1/manga/sources/{src}/comics/{id}/favorite", s.handleMangaFavorite)
	s.mux.HandleFunc("POST /api/v1/manga/sources/{src}/comics/{id}/like", s.handleMangaLike)

	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/account", s.handleMangaAccount)
	s.mux.HandleFunc("POST /api/v1/manga/sources/{src}/login", s.handleMangaLogin)
	s.mux.HandleFunc("POST /api/v1/manga/sources/{src}/logout", s.handleMangaLogout)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/favorites", s.handleMangaFavorites)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/history", s.handleMangaHistory)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/notifications", s.handleMangaNotifications)

	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/lines", s.handleMangaLines)
	s.mux.HandleFunc("POST /api/v1/manga/sources/{src}/lines", s.handleMangaSetLine)

	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/media/cover/{id}", s.handleMangaMediaCover)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/media/page/{cid}/{name}", s.handleMangaMediaPage)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/media/proxy", s.handleMangaMediaProxy)
	s.mux.HandleFunc("GET /api/v1/manga/sources/{src}/media/avatar/{name}", s.handleMangaMediaAvatar)

	s.mux.HandleFunc("GET /api/v1/manga/downloads", s.handleMangaListDownloads)
	s.mux.HandleFunc("POST /api/v1/manga/downloads/{src}/{cid}", s.handleMangaStartDownload)
	s.mux.HandleFunc("GET /api/v1/manga/download-jobs/{jobId}", s.handleMangaDownloadJob)
	s.mux.HandleFunc("GET /api/v1/manga/downloads/{key}/chapter", s.handleMangaDownloadChapter)
	s.mux.HandleFunc("GET /api/v1/manga/downloads/{key}/files/{name}", s.handleMangaDownloadFile)
	s.mux.HandleFunc("DELETE /api/v1/manga/downloads/{key}", s.handleMangaDeleteDownload)

	s.registerMangaLibraryRoutes()
}

func (s *Server) requireMangaSource(w http.ResponseWriter, r *http.Request) (manga.Source, bool) {
	if s.mangaSvc == nil || s.mangaSvc.Registry == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "manga service is not enabled")
		return nil, false
	}
	srcID := strings.TrimSpace(r.PathValue("src"))
	src, ok := s.mangaSvc.Registry.Get(srcID)
	if !ok {
		writeError(w, http.StatusNotFound, "source_not_found", "unknown manga source: "+srcID)
		return nil, false
	}
	return src, true
}

func writeMangaErr(w http.ResponseWriter, err error) {
	var authErr *manga.ErrAuthRequired
	if errors.As(err, &authErr) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]any{
				"code":    "source_auth_required",
				"source":  authErr.Source,
				"message": authErr.Error(),
			},
		})
		return
	}
	if errors.Is(err, manga.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	if errors.Is(err, manga.ErrUnsupported) {
		writeError(w, http.StatusNotImplemented, "unsupported", err.Error())
		return
	}
	writeError(w, http.StatusBadGateway, "upstream_error", err.Error())
}

func queryInt(r *http.Request, key string, fallback int) int {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}

// mangaEndpointDoc is one machine-readable endpoint description for the schema endpoint.
// Params are query parameters; Body lists JSON body fields. Keeping both compact means an
// Agent can discover the whole manga API from a single GET.
type mangaEndpointDoc struct {
	Name   string   `json:"name"`
	Method string   `json:"method"`
	Path   string   `json:"path"`
	Params []string `json:"params,omitempty"`
	Body   []string `json:"body,omitempty"`
	Note   string   `json:"note,omitempty"`
}

// mangaEndpointDocs is a static, deliberately compact map of the key manga endpoints.
func mangaEndpointDocs() []mangaEndpointDoc {
	return []mangaEndpointDoc{
		{Name: "sources", Method: http.MethodGet, Path: "/api/v1/manga/sources",
			Note: "Live source list (id, name, capabilities)"},
		{Name: "categories", Method: http.MethodGet, Path: "/api/v1/manga/library/categories",
			Note: "Local library categories with item counts"},
		{Name: "keywords", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/keywords",
			Note: "Search suggestion keywords for a source"},
		{Name: "leaderboard", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/leaderboard",
			Params: []string{"tt"}, Note: "tt is H24|D7|D30"},
		{Name: "random", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/random"},
		{Name: "filter", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/filter",
			Params: []string{"c", "t", "a", "o", "page"}, Note: "c=category, t=tag, a=author, o=order"},
		{Name: "search", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/search",
			Params: []string{"q", "o", "page"}, Note: "q is required"},
		{Name: "detail", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/comics/{id}",
			Note: "Comic detail with chapters and download flags"},
		{Name: "favorites", Method: http.MethodGet, Path: "/api/v1/manga/sources/{src}/favorites",
			Params: []string{"page", "folder"}, Note: "Remote (source account) favorites"},
		{Name: "library_favorites", Method: http.MethodGet, Path: "/api/v1/manga/library/favorites",
			Params: []string{"category", "source", "q", "page", "limit"}},
		{Name: "library_favorites_batch", Method: http.MethodPost, Path: "/api/v1/manga/library/favorites/batch",
			Body: []string{"source_id", "category_ids", "items", "skip_existing", "keep_existing_categories"}},
		{Name: "library_sync", Method: http.MethodPost, Path: "/api/v1/manga/library/sync/{src}",
			Body: []string{"mode", "start_page", "max_pages", "stop_after_known", "include_removed"},
			Note: "mode is incremental|full; incremental stops after N known items"},
		{Name: "downloads", Method: http.MethodGet, Path: "/api/v1/manga/downloads",
			Note: "Offline library items plus active jobs"},
		{Name: "download_start", Method: http.MethodPost, Path: "/api/v1/manga/downloads/{src}/{cid}",
			Body: []string{"comic_id", "comic_title", "chapter_name", "chapter_index", "cover_url"},
			Note: "cid is the chapter id; comic_id is required in the body"},
		{Name: "download_job", Method: http.MethodGet, Path: "/api/v1/manga/download-jobs/{jobId}"},
		{Name: "translate", Method: http.MethodPost, Path: "/api/v1/manga/translate",
			Body: []string{"title"}, Note: "Stateless ACG title translation to zh; nothing is cached"},
	}
}

// handleMangaSchema returns a machine-readable description of the manga API: live sources,
// live local categories and a compact endpoint list. Agents can bootstrap from this single call.
func (s *Server) handleMangaSchema(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sources := []manga.SourceInfo{}
	if s.mangaSvc != nil && s.mangaSvc.Registry != nil {
		sources = s.mangaSvc.Registry.List(ctx)
	}
	categories := []sqlite.MangaCategoryRecord{}
	totalAll := 0
	if s.db != nil {
		cats, total, err := s.db.ListMangaCategories(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "db_error", err.Error())
			return
		}
		if cats != nil {
			categories = cats
		}
		totalAll = total
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service":     "manga",
		"sources":     sources,
		"categories":  categories,
		"total_local": totalAll,
		"endpoints":   mangaEndpointDocs(),
	})
}

func (s *Server) handleMangaSources(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "manga service is not enabled")
		return
	}
	resp := map[string]any{
		"sources":   s.mangaSvc.Registry.List(r.Context()),
		"record_db": s.mangaSvc.RecordDB,
	}
	if s.mangaSvc.Proxy != nil {
		resp["proxy"] = s.mangaSvc.Proxy.Status()
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleMangaTranslate translates one ACG manga title to Chinese on demand.
// It is stateless: one short-lived python process per request, no cache, no DB writes.
func (s *Server) handleMangaTranslate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_argument", "invalid json body")
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "invalid_argument", "title is required")
		return
	}
	if utf8.RuneCountInString(title) > 500 {
		writeError(w, http.StatusBadRequest, "invalid_argument", "title is too long (max 500 characters)")
		return
	}
	if s.mangaSvc == nil || s.mangaSvc.Translator == nil || !s.mangaSvc.Translator.Enabled() {
		writeError(w, http.StatusServiceUnavailable, "translate_unavailable",
			"manga title translation is not configured (set KEEPER_TRANSLATE_API_KEY and ship the translator script)")
		return
	}

	translated, err := s.mangaSvc.Translator.TranslateTitle(r.Context(), title)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		writeError(w, status, "translate_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"title":      title,
		"translated": translated,
	})
}

func (s *Server) handleMangaProxyStatus(w http.ResponseWriter, _ *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable", "clash proxy selector not configured")
		return
	}
	writeJSON(w, http.StatusOK, s.mangaSvc.Proxy.Status())
}

func (s *Server) handleMangaProxyProbe(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable", "clash proxy selector not configured")
		return
	}
	var req struct {
		ProbeURL string `json:"probe_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	st, err := s.mangaSvc.Proxy.ProbeAndSelectFastest(r.Context(), req.ProbeURL)
	if err != nil && !st.Available {
		writeJSON(w, http.StatusOK, st)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleMangaProxySelect(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Proxy == nil {
		writeError(w, http.StatusServiceUnavailable, "proxy_unavailable", "clash proxy selector not configured")
		return
	}
	var req struct {
		Node string `json:"node"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	st, err := s.mangaSvc.Proxy.SelectNode(r.Context(), req.Node)
	if err != nil {
		writeError(w, http.StatusBadGateway, "proxy_select_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleMangaHome(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	res, err := src.Home(r.Context(), queryInt(r, "page", 1))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaCategories(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	cs, ok := src.(manga.CategorySource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := cs.Categories(r.Context())
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaKeywords(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ks, ok := src.(manga.KeywordSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	kws, err := ks.Keywords(r.Context())
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"source_id": src.ID(),
		"keywords":  kws,
	})
}

func (s *Server) handleMangaLeaderboard(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ls, ok := src.(manga.LeaderboardSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	tt := strings.TrimSpace(r.URL.Query().Get("tt"))
	res, err := ls.Leaderboard(r.Context(), tt)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaRandom(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	rs, ok := src.(manga.RandomSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := rs.Random(r.Context())
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaFilter(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	order := strings.TrimSpace(q.Get("o"))
	if order == "" {
		order = strings.TrimSpace(q.Get("s"))
	}
	page := queryInt(r, "page", 1)

	if efs, ok := src.(manga.ExtendedFilterSource); ok {
		res, err := efs.FilterExtended(r.Context(), manga.FilterParams{
			Category:    q.Get("c"),
			SubCategory: q.Get("sub"),
			Tag:         q.Get("t"),
			Author:      q.Get("a"),
			Uploader:    q.Get("f"),
			CT:          q.Get("ct"),
			CA:          q.Get("ca"),
			Order:       order,
			Page:        page,
		})
		if err != nil {
			writeMangaErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	cs, ok := src.(manga.CategorySource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := cs.Filter(r.Context(), q.Get("c"), q.Get("sub"), order, page)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaSearch(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ss, ok := src.(manga.SearchSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "query parameter q is required")
		return
	}
	res, err := ss.Search(r.Context(), q, r.URL.Query().Get("o"), queryInt(r, "page", 1))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaDetail(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	det, err := src.Detail(r.Context(), id)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	if s.mangaSvc.Downloads != nil {
		for i := range det.Chapters {
			det.Chapters[i].Downloaded = s.mangaSvc.Downloads.IsDownloaded(src.ID(), det.Chapters[i].ID)
		}
	}
	if s.db != nil {
		if lf, err := s.db.GetLocalMangaFavorite(r.Context(), src.ID(), det.ID); err == nil && lf != nil {
			det.LocalFavorite = true
			det.LocalCategoryIDs = lf.CategoryIDs
			det.LocalCategoryNames = lf.CategoryNames
		}
	}
	writeJSON(w, http.StatusOK, det)
}

func (s *Server) handleMangaChapter(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	cid := strings.TrimSpace(r.PathValue("cid"))
	res, err := src.Chapter(r.Context(), cid)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaComments(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	soc, ok := src.(manga.SocialSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := soc.Comments(r.Context(), r.PathValue("id"), queryInt(r, "page", 1))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaPostComment(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	soc, ok := src.(manga.SocialSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "content is required")
		return
	}
	msg, err := soc.PostComment(r.Context(), r.PathValue("id"), req.Content)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleMangaFavorite(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	soc, ok := src.(manga.SocialSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := soc.ToggleFavorite(r.Context(), r.PathValue("id"))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaLike(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	soc, ok := src.(manga.SocialSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := soc.ToggleLike(r.Context(), r.PathValue("id"))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaAccount(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := ac.Account(r.Context())
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaLogin(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid json body")
		return
	}
	acct := strings.TrimSpace(req.Username)
	if acct == "" {
		acct = strings.TrimSpace(req.Email)
	}
	if acct == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "username and password are required")
		return
	}
	res, err := ac.Login(r.Context(), acct, req.Password)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaLogout(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	if err := ac.Logout(r.Context()); err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logged_in": false})
}

func (s *Server) handleMangaFavorites(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := ac.Favorites(r.Context(), queryInt(r, "page", 1), r.URL.Query().Get("folder"))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaHistory(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := ac.History(r.Context(), queryInt(r, "page", 1))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaNotifications(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	items, err := ac.Notifications(r.Context(), queryInt(r, "page", 1))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleMangaLines(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ls, ok := src.(manga.LineSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	res, err := ls.ProbeLines(r.Context())
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMangaSetLine(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ls, ok := src.(manga.LineSource)
	if !ok {
		writeMangaErr(w, manga.ErrUnsupported)
		return
	}
	var req struct {
		Host string `json:"host"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Host) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "host is required")
		return
	}
	res, err := ls.SetHost(r.Context(), req.Host)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_host", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeMedia(w http.ResponseWriter, data []byte, contentType string, maxAgeSec int) {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if maxAgeSec <= 0 {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(maxAgeSec))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleMangaMediaCover(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	data, ct, err := src.ServeCover(r.Context(), r.PathValue("id"))
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	maxAge := 86400
	if ct == "image/svg+xml" {
		maxAge = 600
	}
	writeMedia(w, data, ct, maxAge)
}

func (s *Server) handleMangaMediaPage(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	data, ct, err := src.ServePage(r.Context(), r.PathValue("cid"), r.PathValue("name"), "")
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeMedia(w, data, ct, 86400)
}

func (s *Server) handleMangaMediaProxy(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	rawURL := r.URL.Query().Get("u")
	if rawURL == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "u is required")
		return
	}
	data, ct, err := src.ServePage(r.Context(), "", "", rawURL)
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	maxAge := 86400
	if ct == "image/svg+xml" {
		// Placeholder SVGs are a degraded state, never a real page: make sure
		// Android Coil/OkHttp does not pin them in its disk/memory cache.
		maxAge = 0
	}
	writeMedia(w, data, ct, maxAge)
}

func (s *Server) handleMangaMediaAvatar(w http.ResponseWriter, r *http.Request) {
	src, ok := s.requireMangaSource(w, r)
	if !ok {
		return
	}
	ac, ok := src.(manga.AccountSource)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "avatar not supported")
		return
	}
	data, ct, err := ac.ServeAvatar(r.Context(), r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeMedia(w, data, ct, 3600)
}

/* ---------- Downloads / Offline Library ---------- */

func (s *Server) handleMangaListDownloads(w http.ResponseWriter, _ *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "downloads not available")
		return
	}
	items, err := s.mangaSvc.Downloads.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "download_list_failed", err.Error())
		return
	}
	var totalBytes int64
	for _, it := range items {
		totalBytes += it.Bytes
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"active_jobs": s.mangaSvc.Downloads.ActiveJobs(),
		"total_bytes": totalBytes,
	})
}

func (s *Server) handleMangaStartDownload(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "downloads not available")
		return
	}
	var body struct {
		ComicID      string `json:"comic_id"`
		ComicTitle   string `json:"comic_title"`
		ChapterName  string `json:"chapter_name"`
		ChapterIndex int    `json:"chapter_index"`
		CoverURL     string `json:"cover_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	job, err := s.mangaSvc.Downloads.Start(r.Context(), manga.StartDownloadRequest{
		SourceID:     r.PathValue("src"),
		ComicID:      body.ComicID,
		ComicTitle:   body.ComicTitle,
		ChapterID:    r.PathValue("cid"),
		ChapterName:  body.ChapterName,
		ChapterIndex: body.ChapterIndex,
		CoverURL:     body.CoverURL,
	})
	if err != nil {
		writeMangaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleMangaDownloadJob(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "downloads not available")
		return
	}
	job, ok := s.mangaSvc.Downloads.GetJob(r.PathValue("jobId"))
	if !ok {
		writeError(w, http.StatusNotFound, "job_not_found", "download job not found")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleMangaDownloadChapter(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "downloads not available")
		return
	}
	ch, err := s.mangaSvc.Downloads.GetChapterPages(r.PathValue("key"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleMangaDownloadFile(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "downloads not available")
		return
	}
	data, ct, err := s.mangaSvc.Downloads.ServeFile(r.PathValue("key"), r.PathValue("name"))
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeMedia(w, data, ct, 86400)
}

func (s *Server) handleMangaDeleteDownload(w http.ResponseWriter, r *http.Request) {
	if s.mangaSvc == nil || s.mangaSvc.Downloads == nil {
		writeError(w, http.StatusServiceUnavailable, "manga_disabled", "downloads not available")
		return
	}
	if err := s.mangaSvc.Downloads.Delete(r.PathValue("key")); err != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}
