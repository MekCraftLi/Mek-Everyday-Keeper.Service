package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const libTestToken = "test-secret"

/* ---------- Mock AccountSource ---------- */

// libSyncSource is a folderless AccountSource whose favorites pages are pure fixtures.
// It implements manga.Source + manga.AccountSource + newestFirstFavorites so sync tests can
// exercise both head-first and tail-first remote orderings.
type libSyncSource struct {
	id          string
	newestFirst bool
	totalPages  int
	totalItems  int
	pages       map[int][]manga.ComicSummary
}

func newLibSyncSource(id string, newestFirst bool, perPage int, flat []manga.ComicSummary) *libSyncSource {
	for i := range flat {
		if flat[i].SourceID == "" {
			flat[i].SourceID = id
		}
	}
	pages, total := splitNewestFirstPages(flat, perPage, newestFirst)
	return &libSyncSource{id: id, newestFirst: newestFirst, totalPages: total, totalItems: len(flat), pages: pages}
}

// splitNewestFirstPages lays a newest-first flat list out into remote pages. Sources that list
// oldest-first get both the page numbers and each page's item order reversed, which is exactly
// the layout favoriteScanner expects when it addresses pages from the tail.
func splitNewestFirstPages(flat []manga.ComicSummary, perPage int, newestFirst bool) (map[int][]manga.ComicSummary, int) {
	if perPage <= 0 {
		perPage = 20
	}
	pages := map[int][]manga.ComicSummary{}
	total := (len(flat) + perPage - 1) / perPage
	for i := 0; i < total; i++ {
		start := i * perPage
		end := start + perPage
		if end > len(flat) {
			end = len(flat)
		}
		chunk := append([]manga.ComicSummary(nil), flat[start:end]...)
		if newestFirst {
			pages[i+1] = chunk
			continue
		}
		for l, r := 0, len(chunk)-1; l < r; l, r = l+1, r-1 {
			chunk[l], chunk[r] = chunk[r], chunk[l]
		}
		pages[total-i] = chunk
	}
	return pages, total
}

func libTestSummary(comicID, title string) manga.ComicSummary {
	return manga.ComicSummary{ID: comicID, Title: title, CoverURL: "/cover/" + comicID}
}

func (s *libSyncSource) ID() string                      { return s.id }
func (s *libSyncSource) Name() string                    { return s.id }
func (s *libSyncSource) Description() string             { return "test source" }
func (s *libSyncSource) SortOptions() []manga.SortOption { return nil }
func (s *libSyncSource) Capabilities() manga.SourceCapabilities {
	return manga.SourceCapabilities{Account: true}
}

func (s *libSyncSource) Info(context.Context) manga.SourceInfo {
	return manga.SourceInfo{ID: s.id, Name: s.id}
}

func (s *libSyncSource) Home(context.Context, int) (*manga.HomeResponse, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSyncSource) Detail(context.Context, string) (*manga.ComicDetail, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSyncSource) Chapter(context.Context, string) (*manga.ChapterPages, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSyncSource) ServeCover(context.Context, string) ([]byte, string, error) {
	return nil, "", manga.ErrUnsupported
}

func (s *libSyncSource) ServePage(context.Context, string, string, string) ([]byte, string, error) {
	return nil, "", manga.ErrUnsupported
}

func (s *libSyncSource) Account(context.Context) (*manga.AccountStatus, error) {
	return &manga.AccountStatus{SourceID: s.id, LoggedIn: true}, nil
}

func (s *libSyncSource) Login(context.Context, string, string) (*manga.AccountStatus, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSyncSource) Logout(context.Context) error { return nil }

func (s *libSyncSource) Favorites(_ context.Context, page int, folder string) (*manga.FavoritesPage, error) {
	if folder != "" {
		return nil, manga.ErrUnsupported
	}
	return &manga.FavoritesPage{
		SourceID: s.id,
		Items:    append([]manga.ComicSummary(nil), s.pages[page]...),
		Total:    s.totalItems,
		Page:     page,
		Pages:    s.totalPages,
		HasMore:  page < s.totalPages,
	}, nil
}

func (s *libSyncSource) History(context.Context, int) (*manga.ComicListPage, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSyncSource) Notifications(context.Context, int) ([]manga.NotificationItem, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSyncSource) ServeAvatar(context.Context, string) ([]byte, string, error) {
	return nil, "", manga.ErrUnsupported
}

// FavoritesNewestFirst opts into the head-first walk (and out of it when false).
func (s *libSyncSource) FavoritesNewestFirst() bool { return s.newestFirst }

// libFolderSyncSource adds JM-style favorite folders to libSyncSource so folder-only
// sync behavior can be tested.
type libFolderSyncSource struct {
	*libSyncSource
	folders      []manga.FavoriteFolder
	folderPages  map[string]map[int][]manga.ComicSummary
	folderTotals map[string]int
}

func (s *libFolderSyncSource) Favorites(_ context.Context, page int, folder string) (*manga.FavoritesPage, error) {
	if page <= 0 {
		page = 1
	}
	if folder == "" {
		fp, err := s.libSyncSource.Favorites(context.Background(), page, "")
		if err != nil {
			return nil, err
		}
		if page == 1 {
			fp.Folders = append([]manga.FavoriteFolder(nil), s.folders...)
		}
		return fp, nil
	}
	pages := s.folderPages[folder]
	items := append([]manga.ComicSummary(nil), pages[page]...)
	totalPages := len(pages)
	if totalPages <= 0 {
		totalPages = 1
	}
	return &manga.FavoritesPage{
		SourceID: s.id,
		Items:    items,
		Page:     page,
		Pages:    totalPages,
		Total:    s.folderTotals[folder],
		HasMore:  page < totalPages,
	}, nil
}

/* ---------- Harness ---------- */

func newMangaLibTestServer(t *testing.T, sources ...manga.Source) (*Server, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	as, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("assets store: %v", err)
	}
	cfg := config.Default()
	cfg.Server.AuthToken = libTestToken
	srv := NewServer(cfg, db, as)
	reg := manga.NewRegistry()
	for _, src := range sources {
		reg.Register(src)
	}
	srv.SetMangaService(manga.NewService(dir, nil, reg, nil, false))
	return srv, srv.Handler()
}

func doLibRequest(t *testing.T, h http.Handler, method, path, payload string) (int, []byte) {
	t.Helper()
	var body *strings.Reader
	if payload != "" {
		body = strings.NewReader(payload)
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	req.Header.Set("Authorization", "Bearer "+libTestToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

type libSyncResp struct {
	SourceID        string `json:"source_id"`
	Mode            string `json:"mode"`
	Imported        int    `json:"imported"`
	NewImported     int    `json:"new_imported"`
	SkippedExisting int    `json:"skipped_existing"`
	Failed          int    `json:"failed"`
	PagesFetched    int    `json:"pages_fetched"`
	TotalRemote     int    `json:"total_remote"`
	TotalLocal      int    `json:"total_local"`
	NextPage        int    `json:"next_page"`
	HasMore         bool   `json:"has_more"`
	StoppedReason   string `json:"stopped_reason"`
}

func runLibSync(t *testing.T, h http.Handler, srcID, payload string) libSyncResp {
	t.Helper()
	code, raw := doLibRequest(t, h, http.MethodPost, "/api/v1/manga/library/sync/"+srcID, payload)
	if code != http.StatusOK {
		t.Fatalf("sync %s HTTP %d: %s", srcID, code, raw)
	}
	var resp libSyncResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode sync response: %v (%s)", err, raw)
	}
	return resp
}

type libBatchResp struct {
	SourceID   string `json:"source_id"`
	Imported   int    `json:"imported"`
	Skipped    int    `json:"skipped"`
	Failed     int    `json:"failed"`
	TotalLocal int    `json:"total_local"`
}

func runLibBatch(t *testing.T, h http.Handler, payload string, wantCode int) libBatchResp {
	t.Helper()
	code, raw := doLibRequest(t, h, http.MethodPost, "/api/v1/manga/library/favorites/batch", payload)
	if code != wantCode {
		t.Fatalf("batch HTTP %d (want %d): %s", code, wantCode, raw)
	}
	var resp libBatchResp
	if code == http.StatusOK {
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode batch response: %v (%s)", err, raw)
		}
	}
	return resp
}

// saveLibFavorite seeds the local library directly, as a previous sync or app save would.
func saveLibFavorite(t *testing.T, srv *Server, sourceID, comicID, title string, categoryIDs ...string) {
	t.Helper()
	if _, err := srv.db.UpsertLocalMangaFavorite(context.Background(), sqlite.UpsertMangaFavoriteInput{
		SourceID:    sourceID,
		ComicID:     comicID,
		Title:       title,
		CoverURL:    "/cover/" + comicID,
		CategoryIDs: categoryIDs,
	}); err != nil {
		t.Fatalf("seed favorite %s/%s: %v", sourceID, comicID, err)
	}
}

func getLibFavorite(t *testing.T, srv *Server, sourceID, comicID string) *sqlite.LocalMangaFavorite {
	t.Helper()
	fav, err := srv.db.GetLocalMangaFavorite(context.Background(), sourceID, comicID)
	if err != nil {
		t.Fatalf("get favorite %s/%s: %v", sourceID, comicID, err)
	}
	return fav
}

/* ---------- Incremental watermark ---------- */

// TestMangaLibSyncIncrementalWatermark walks multiple pages of fresh favorites before it hits
// stop_after_known known comics, for both head-first (newestFirst=true) and tail-first
// (newestFirst=false) remote orderings.
func TestMangaLibSyncIncrementalWatermark(t *testing.T) {
	for _, newestFirst := range []bool{true, false} {
		name := fmt.Sprintf("newestFirst=%t", newestFirst)
		t.Run(name, func(t *testing.T) {
			flat := []manga.ComicSummary{
				libTestSummary("n1", "new 1"), libTestSummary("n2", "new 2"), libTestSummary("n3", "new 3"),
				libTestSummary("n4", "new 4"), libTestSummary("n5", "new 5"), libTestSummary("n6", "new 6"),
				libTestSummary("k1", "known 1"), libTestSummary("k2", "known 2"), libTestSummary("k3", "known 3"),
				libTestSummary("t1", "tail 1"), libTestSummary("t2", "tail 2"),
			}
			src := newLibSyncSource("mock", newestFirst, 3, flat)
			srv, h := newMangaLibTestServer(t, src)
			for _, id := range []string{"k1", "k2", "k3"} {
				saveLibFavorite(t, srv, "mock", id, "known "+id)
			}

			resp := runLibSync(t, h, "mock", `{"mode":"incremental","stop_after_known":3}`)
			if resp.Mode != "incremental" {
				t.Fatalf("expected mode incremental, got %q", resp.Mode)
			}
			if resp.Imported != 6 || resp.NewImported != 6 {
				t.Fatalf("expected 6 fresh imports, got imported=%d new=%d", resp.Imported, resp.NewImported)
			}
			if resp.SkippedExisting != 3 {
				t.Fatalf("expected 3 skipped known comics, got %d", resp.SkippedExisting)
			}
			if resp.Failed != 0 {
				t.Fatalf("expected no failures, got %d", resp.Failed)
			}
			if resp.StoppedReason != mangaSyncStoppedWatermark {
				t.Fatalf("expected %q, got %q", mangaSyncStoppedWatermark, resp.StoppedReason)
			}
			if resp.NextPage != 4 || !resp.HasMore {
				t.Fatalf("expected next_page=4 has_more=true, got next_page=%d has_more=%t", resp.NextPage, resp.HasMore)
			}
			if resp.TotalLocal != 9 {
				t.Fatalf("expected 9 local comics, got %d", resp.TotalLocal)
			}
			for i := 1; i <= 6; i++ {
				if fav := getLibFavorite(t, srv, "mock", fmt.Sprintf("n%d", i)); fav == nil {
					t.Fatalf("expected n%d imported", i)
				}
			}
			if fav := getLibFavorite(t, srv, "mock", "t1"); fav != nil {
				t.Fatalf("watermark must stop before the tail page, but t1 was imported")
			}
		})
	}
}

/* ---------- include_removed ---------- */

// TestMangaLibSyncIncludeRemovedKeepsRemovedSkipped proves the default (include_removed=true)
// never resurrects a locally deleted favorite, while an explicit include_removed=false lets the
// next pass re-import it.
func TestMangaLibSyncIncludeRemovedKeepsRemovedSkipped(t *testing.T) {
	flat := []manga.ComicSummary{
		libTestSummary("r1", "removed 1"),
		libTestSummary("n1", "new 1"),
	}
	src := newLibSyncSource("mock", true, 10, flat)
	srv, h := newMangaLibTestServer(t, src)

	saveLibFavorite(t, srv, "mock", "r1", "removed 1")
	if err := srv.db.RemoveLocalMangaFavorite(context.Background(), "mock", "r1"); err != nil {
		t.Fatalf("remove r1: %v", err)
	}
	if fav := getLibFavorite(t, srv, "mock", "r1"); fav != nil {
		t.Fatalf("expected r1 to be out of the library after removal")
	}

	defaultResp := runLibSync(t, h, "mock", `{"mode":"incremental","stop_after_known":10}`)
	if defaultResp.SkippedExisting != 1 {
		t.Fatalf("expected the removed comic to count as known/skipped, got skipped=%d", defaultResp.SkippedExisting)
	}
	if defaultResp.Imported != 1 || defaultResp.NewImported != 1 {
		t.Fatalf("expected only n1 imported, got imported=%d new=%d", defaultResp.Imported, defaultResp.NewImported)
	}
	if defaultResp.TotalLocal != 1 {
		t.Fatalf("expected 1 local comic, got %d", defaultResp.TotalLocal)
	}
	if fav := getLibFavorite(t, srv, "mock", "r1"); fav != nil {
		t.Fatalf("include_removed=true must not resurrect r1")
	}

	noRemoved := runLibSync(t, h, "mock", `{"mode":"incremental","stop_after_known":10,"include_removed":false}`)
	if noRemoved.Imported != 1 || noRemoved.NewImported != 1 {
		t.Fatalf("expected r1 re-imported once, got imported=%d new=%d", noRemoved.Imported, noRemoved.NewImported)
	}
	if noRemoved.SkippedExisting != 1 {
		t.Fatalf("expected n1 skipped as known, got %d", noRemoved.SkippedExisting)
	}
	if noRemoved.TotalLocal != 2 {
		t.Fatalf("expected 2 local comics after re-import, got %d", noRemoved.TotalLocal)
	}
	if fav := getLibFavorite(t, srv, "mock", "r1"); fav == nil {
		t.Fatalf("include_removed=false should re-import r1")
	}
}

/* ---------- full mode + chunking ---------- */

func TestMangaLibSyncFullModeChunksPages(t *testing.T) {
	var flat []manga.ComicSummary
	for i := 1; i <= 10; i++ {
		flat = append(flat, libTestSummary(fmt.Sprintf("f%d", i), fmt.Sprintf("full %d", i)))
	}
	src := newLibSyncSource("mock", true, 2, flat) // 5 remote pages, 2 items each
	srv, h := newMangaLibTestServer(t, src)

	first := runLibSync(t, h, "mock", `{"mode":"full","max_pages":2,"start_page":1}`)
	if first.Mode != "full" {
		t.Fatalf("expected mode full, got %q", first.Mode)
	}
	if first.Imported != 4 || first.NewImported != 4 {
		t.Fatalf("expected 4 imports from 2 pages, got imported=%d new=%d", first.Imported, first.NewImported)
	}
	if first.StoppedReason != mangaSyncStoppedMaxPages {
		t.Fatalf("expected %q, got %q", mangaSyncStoppedMaxPages, first.StoppedReason)
	}
	if first.NextPage != 3 || !first.HasMore || first.TotalLocal != 4 {
		t.Fatalf("unexpected chunk 1: next_page=%d has_more=%t total_local=%d", first.NextPage, first.HasMore, first.TotalLocal)
	}

	second := runLibSync(t, h, "mock", `{"mode":"full","max_pages":2,"start_page":3}`)
	if second.Imported != 4 || second.StoppedReason != mangaSyncStoppedMaxPages {
		t.Fatalf("unexpected chunk 2: imported=%d reason=%q", second.Imported, second.StoppedReason)
	}
	if second.NextPage != 5 || !second.HasMore || second.TotalLocal != 8 {
		t.Fatalf("unexpected chunk 3 cursor: next_page=%d has_more=%t total_local=%d", second.NextPage, second.HasMore, second.TotalLocal)
	}

	third := runLibSync(t, h, "mock", `{"mode":"full","max_pages":2,"start_page":5}`)
	if third.Imported != 2 || third.StoppedReason != mangaSyncStoppedEndOfList {
		t.Fatalf("unexpected final chunk: imported=%d reason=%q", third.Imported, third.StoppedReason)
	}
	if third.NextPage != 6 || third.HasMore {
		t.Fatalf("expected next_page=6 has_more=false, got next_page=%d has_more=%t", third.NextPage, third.HasMore)
	}
	if third.TotalLocal != 10 {
		t.Fatalf("expected all 10 comics imported, got %d", third.TotalLocal)
	}
	for i := 1; i <= 10; i++ {
		if fav := getLibFavorite(t, srv, "mock", fmt.Sprintf("f%d", i)); fav == nil {
			t.Fatalf("expected f%d imported", i)
		}
	}
}

/* ---------- failed upserts ---------- */

func TestMangaLibSyncCountsEmptyIDAsFailed(t *testing.T) {
	flat := []manga.ComicSummary{
		libTestSummary("g1", "good 1"),
		libTestSummary("", "missing id"),
		libTestSummary("g2", "good 2"),
	}
	src := newLibSyncSource("mock", true, 10, flat)
	_, h := newMangaLibTestServer(t, src)

	resp := runLibSync(t, h, "mock", `{"mode":"incremental","stop_after_known":10}`)
	if resp.Failed != 1 {
		t.Fatalf("expected 1 failure for the empty-ID item, got %d", resp.Failed)
	}
	if resp.Imported != 2 || resp.NewImported != 2 {
		t.Fatalf("expected 2 imports, got imported=%d new=%d", resp.Imported, resp.NewImported)
	}
	if resp.TotalLocal != 2 {
		t.Fatalf("expected 2 local comics, got %d", resp.TotalLocal)
	}
	if resp.StoppedReason != mangaSyncStoppedEndOfList || resp.HasMore {
		t.Fatalf("unexpected stop state: reason=%q has_more=%t", resp.StoppedReason, resp.HasMore)
	}
}

/* ---------- batch endpoint ---------- */

func TestMangaLibSaveFavoritesBatch(t *testing.T) {
	src := newLibSyncSource("mock", true, 10, nil)
	srv, h := newMangaLibTestServer(t, src)

	saveLibFavorite(t, srv, "mock", "A", "A", sqlite.DefaultMangaCategoryPureLove)

	// `comic_id` and `id` both import, skip_existing and the default keep_existing_categories hold.
	code, raw := doLibRequest(t, h, http.MethodPost, "/api/v1/manga/library/favorites/batch", `{
		"source_id": "mock",
		"category_ids": ["`+sqlite.DefaultMangaCategoryStarTalk+`"],
		"skip_existing": true,
		"items": [
			{"comic_id": "A", "title": "A again", "description": "ignored"},
			{"id": "B", "comic_id": "B-alias", "title": "B title", "description": "desc B", "status": "completed"},
			{"id": "   ", "title": "no id"},
			{"id": "C", "source_id": "jm", "title": "wrong source"}
		]
	}`)
	if code != http.StatusOK {
		t.Fatalf("batch HTTP %d: %s", code, raw)
	}
	var resp libBatchResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode batch response: %v", err)
	}
	if resp.SourceID != "mock" || resp.Imported != 1 || resp.Skipped != 1 || resp.Failed != 2 || resp.TotalLocal != 2 {
		t.Fatalf("unexpected batch result: %#v", resp)
	}

	existing := getLibFavorite(t, srv, "mock", "A")
	if existing == nil {
		t.Fatalf("expected A to still exist")
	}
	if existing.Title != "A" || existing.Description != "" {
		t.Fatalf("skipped item must not be rewritten, got title=%q description=%q", existing.Title, existing.Description)
	}
	if len(existing.CategoryIDs) != 1 || existing.CategoryIDs[0] != sqlite.DefaultMangaCategoryPureLove {
		t.Fatalf("keep_existing_categories must preserve curated categories, got %#v", existing.CategoryIDs)
	}

	imported := getLibFavorite(t, srv, "mock", "B")
	if imported == nil {
		t.Fatalf("expected B imported through the `id` field")
	}
	if imported.ComicID != "B" {
		t.Fatalf("`id` must win over `comic_id`, got %q", imported.ComicID)
	}
	if imported.Description != "desc B" || imported.Status != "completed" {
		t.Fatalf("description/status not persisted: %#v", imported)
	}
	if len(imported.CategoryIDs) != 1 || imported.CategoryIDs[0] != sqlite.DefaultMangaCategoryStarTalk {
		t.Fatalf("unexpected categories for B: %#v", imported.CategoryIDs)
	}
	if alias := getLibFavorite(t, srv, "mock", "B-alias"); alias != nil {
		t.Fatalf("comic_id alias must not create a second item")
	}
	if wrongSource := getLibFavorite(t, srv, "jm", "C"); wrongSource != nil {
		t.Fatalf("item carrying a foreign source_id must be rejected")
	}

	// `comic_id` alone imports, and keep_existing_categories=false overwrites categories.
	overwrite := runLibBatch(t, h, `{
		"source_id": "mock",
		"category_ids": ["`+sqlite.DefaultMangaCategoryShenren+`"],
		"keep_existing_categories": false,
		"items": [{"comic_id": "A", "title": "A again"}]
	}`, http.StatusOK)
	if overwrite.Imported != 1 || overwrite.Skipped != 0 || overwrite.Failed != 0 {
		t.Fatalf("unexpected overwrite result: %#v", overwrite)
	}
	recatted := getLibFavorite(t, srv, "mock", "A")
	if recatted == nil || recatted.Title != "A again" {
		t.Fatalf("expected A updated through comic_id, got %#v", recatted)
	}
	if len(recatted.CategoryIDs) != 1 || recatted.CategoryIDs[0] != sqlite.DefaultMangaCategoryShenren {
		t.Fatalf("keep_existing_categories=false must replace categories, got %#v", recatted.CategoryIDs)
	}

	// skip_existing=false re-upserts already known comics instead of skipping them.
	reimport := runLibBatch(t, h, `{
		"source_id": "mock",
		"skip_existing": false,
		"items": [{"id": "A"}, {"comic_id": "B"}]
	}`, http.StatusOK)
	if reimport.Imported != 2 || reimport.Skipped != 0 || reimport.Failed != 0 {
		t.Fatalf("unexpected re-import result: %#v", reimport)
	}

	// Validation: source_id and items are both required.
	runLibBatch(t, h, `{"items":[{"id":"X"}]}`, http.StatusBadRequest)
	runLibBatch(t, h, `{"source_id":"mock","items":[]}`, http.StatusBadRequest)
}

// TestMangaSchemaEndpoint covers the machine-readable discovery endpoint: it must report live
// sources, live local categories and a compact endpoint map that MCP tools/agents rely on.
func TestMangaSchemaEndpoint(t *testing.T) {
	src := newLibSyncSource("mock", true, 20, []manga.ComicSummary{libTestSummary("1", "one")})
	_, h := newMangaLibTestServer(t, src)

	code, body := doLibRequest(t, h, http.MethodGet, "/api/v1/manga/schema", "")
	if code != http.StatusOK {
		t.Fatalf("schema HTTP %d: %s", code, body)
	}

	var resp struct {
		Sources []struct {
			ID string `json:"id"`
		} `json:"sources"`
		Categories []sqlite.MangaCategoryRecord `json:"categories"`
		TotalLocal int                          `json:"total_local"`
		Endpoints  []struct {
			Name   string `json:"name"`
			Method string `json:"method"`
			Path   string `json:"path"`
		} `json:"endpoints"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal schema: %v\n%s", err, body)
	}

	if len(resp.Sources) != 1 || resp.Sources[0].ID != "mock" {
		t.Fatalf("expected live registry sources, got %#v", resp.Sources)
	}
	if len(resp.Categories) < 4 {
		t.Fatalf("expected the 4 default categories, got %#v", resp.Categories)
	}

	got := map[string]bool{}
	for _, ep := range resp.Endpoints {
		if ep.Method == "" || ep.Path == "" {
			t.Fatalf("endpoint %q is missing method or path: %#v", ep.Name, ep)
		}
		got[ep.Name] = true
	}
	want := []string{
		"sources", "categories", "keywords", "leaderboard", "random", "filter",
		"search", "detail", "favorites", "library_favorites", "library_favorites_batch",
		"library_sync", "downloads", "download_start", "download_job",
	}
	for _, name := range want {
		if !got[name] {
			t.Errorf("schema endpoints missing %q (have %v)", name, got)
		}
	}
}

func TestMangaLibSyncImportsJMFolderOnlyComics(t *testing.T) {
	flat := []manga.ComicSummary{
		libTestSummary("A", "common A"),
		libTestSummary("B", "common B"),
	}
	src := &libFolderSyncSource{
		libSyncSource: newLibSyncSource("jm", true, 10, flat),
		folders: []manga.FavoriteFolder{
			{ID: "0", Name: "默认收藏"},
			{ID: "f-pure", Name: "纯爱"},
			{ID: "f-star", Name: "性欲"},
		},
		folderPages: map[string]map[int][]manga.ComicSummary{
			"0": {1: {libTestSummary("D", "default only")}},
			"f-pure": {1: {
				libTestSummary("A", "common A"),
				libTestSummary("C", "folder only C"),
			}},
			"f-star": {1: {libTestSummary("C", "folder only C")}},
		},
		folderTotals: map[string]int{"0": 1, "f-pure": 2, "f-star": 1},
	}
	srv, h := newMangaLibTestServer(t, src)

	resp := runLibSync(t, h, "jm", `{"mode":"full"}`)
	if resp.Imported != 3 || resp.NewImported != 3 || resp.Failed != 0 {
		t.Fatalf("expected A, B and folder-only C imported once each, got %#v", resp)
	}

	if fav := getLibFavorite(t, srv, "jm", "D"); fav != nil {
		t.Fatalf("default-folder-only comic D must not be imported by folder pass: %#v", fav)
	}
	c := getLibFavorite(t, srv, "jm", "C")
	if c == nil || c.Title != "folder only C" {
		t.Fatalf("expected folder-only comic C imported, got %#v", c)
	}
	if len(c.CategoryIDs) != 2 ||
		c.CategoryIDs[0] != sqlite.DefaultMangaCategoryPureLove ||
		c.CategoryIDs[1] != sqlite.DefaultMangaCategoryStarTalk {
		t.Fatalf("expected both folder categories on C, got %#v", c.CategoryIDs)
	}

	a := getLibFavorite(t, srv, "jm", "A")
	b := getLibFavorite(t, srv, "jm", "B")
	if a == nil || b == nil {
		t.Fatalf("expected unfiltered comics A and B imported: A=%#v B=%#v", a, b)
	}
	if !(a.FavoritedAtMs > b.FavoritedAtMs && b.FavoritedAtMs > c.FavoritedAtMs) {
		t.Fatalf("expected descending synthetic favorited_at A>B>C, got A=%d B=%d C=%d",
			a.FavoritedAtMs, b.FavoritedAtMs, c.FavoritedAtMs)
	}
}
