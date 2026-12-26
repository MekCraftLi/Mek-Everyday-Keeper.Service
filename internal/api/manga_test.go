package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/config"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/clashproxy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/sources/jm"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/sources/local"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/sources/pica"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

func TestMangaAPISourcesAndAuthRequiredContract(t *testing.T) {
	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	as, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("assets: %v", err)
	}

	cfg := config.Default()
	cfg.Server.AuthToken = "test-secret"
	srv := NewServer(cfg, db, as)

	mangaDir := filepath.Join(dir, "manga")
	sel := clashproxy.New(clashproxy.Config{})
	reg := manga.NewRegistry()
	reg.Register(jm.New(mangaDir, sel))
	reg.Register(pica.New(mangaDir, sel))
	reg.Register(local.New(filepath.Join(mangaDir, "local")))
	dl := manga.NewDownloadManager(filepath.Join(mangaDir, "library"), reg)
	srv.SetMangaService(manga.NewService(mangaDir, sel, reg, dl, false))

	handler := srv.Handler()

	// 1. GET /api/v1/manga/sources should return jm, pica, local
	req := httptest.NewRequest(http.MethodGet, "/api/v1/manga/sources", nil)
	req.Header.Set("Authorization", "Bearer test-secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sources HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var srcResp struct {
		Sources  []manga.SourceInfo `json:"sources"`
		RecordDB bool               `json:"record_db"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &srcResp); err != nil {
		t.Fatalf("decode sources: %v", err)
	}
	if len(srcResp.Sources) != 3 || srcResp.Sources[0].ID != "jm" || srcResp.Sources[1].ID != "pica" || srcResp.Sources[2].ID != "local" {
		t.Fatalf("unexpected sources order: %#v", srcResp.Sources)
	}
	if srcResp.RecordDB {
		t.Fatalf("expected record_db=false by default")
	}

	// 2. Unauthenticated PicACG favorites must return 401 source_auth_required
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/manga/sources/pica/favorites?page=1", nil)
	req2.Header.Set("Authorization", "Bearer test-secret")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauth pica favorites, got %d: %s", rec2.Code, rec2.Body.String())
	}
	var errResp struct {
		Error struct {
			Code   string `json:"code"`
			Source string `json:"source"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &errResp)
	if errResp.Error.Code != "source_auth_required" || errResp.Error.Source != "pica" {
		t.Fatalf("unexpected 401 error payload: %s", rec2.Body.String())
	}

	// 3. Local DB default 4 categories: 未分类 / 纯爱 / ⭐语 / 神人
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/manga/library/categories", nil)
	req3.Header.Set("Authorization", "Bearer test-secret")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("categories HTTP %d: %s", rec3.Code, rec3.Body.String())
	}
	var catResp struct {
		Categories []sqlite.MangaCategoryRecord `json:"categories"`
	}
	_ = json.Unmarshal(rec3.Body.Bytes(), &catResp)
	if len(catResp.Categories) != 4 ||
		catResp.Categories[0].Name != "未分类" ||
		catResp.Categories[1].Name != "纯爱" ||
		catResp.Categories[2].Name != "⭐语" ||
		catResp.Categories[3].Name != "神人" {
		t.Fatalf("unexpected default categories: %#v", catResp.Categories)
	}

	// 4. Save cross-platform favorites (JM + PicACG) into local DB & filter by category/source
	saveFav := func(payload string) {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/manga/library/favorites", bytes.NewBufferString(payload))
		r.Header.Set("Authorization", "Bearer test-secret")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("save favorite HTTP %d: %s", w.Code, w.Body.String())
		}
	}
	saveFav(`{"source_id":"jm","comic_id":"1473370","title":"纯爱短篇A","author":"作者A","cover_url":"/api/v1/manga/sources/jm/media/cover/1473370","category_ids":["cat_pure_love"],"meta":{"pages":28,"finished":true}}`)
	saveFav(`{"source_id":"pica","comic_id":"5821859d","title":"哔咔短篇B","author":"作者B","cover_url":"/api/v1/manga/sources/pica/media/proxy?u=x","meta":{"pages":42,"finished":true}}`)

	// List all platforms together
	reqAll := httptest.NewRequest(http.MethodGet, "/api/v1/manga/library/favorites", nil)
	reqAll.Header.Set("Authorization", "Bearer test-secret")
	recAll := httptest.NewRecorder()
	handler.ServeHTTP(recAll, reqAll)
	var listRes sqlite.ListLocalMangaFavoritesResult
	_ = json.Unmarshal(recAll.Body.Bytes(), &listRes)
	if listRes.TotalAll != 2 || len(listRes.Items) != 2 {
		t.Fatalf("expected 2 cross-platform favorites, got %#v", listRes)
	}

	// Move PicACG item from 未分类 to ⭐语
	recatReq := httptest.NewRequest(http.MethodPut, "/api/v1/manga/library/favorites/pica/5821859d/categories", bytes.NewBufferString(`{"category_ids":["cat_star_talk"]}`))
	recatReq.Header.Set("Authorization", "Bearer test-secret")
	recatRec := httptest.NewRecorder()
	handler.ServeHTTP(recatRec, recatReq)
	if recatRec.Code != http.StatusOK {
		t.Fatalf("recat HTTP %d: %s", recatRec.Code, recatRec.Body.String())
	}

	// Filter by ⭐语 should return only the PicACG item
	reqStar := httptest.NewRequest(http.MethodGet, "/api/v1/manga/library/favorites?category=cat_star_talk", nil)
	reqStar.Header.Set("Authorization", "Bearer test-secret")
	recStar := httptest.NewRecorder()
	handler.ServeHTTP(recStar, reqStar)
	var starRes sqlite.ListLocalMangaFavoritesResult
	_ = json.Unmarshal(recStar.Body.Bytes(), &starRes)
	if starRes.Total != 1 || starRes.Items[0].SourceID != "pica" || starRes.Items[0].CategoryNames[0] != "⭐语" {
		t.Fatalf("unexpected ⭐语 filter result: %#v", starRes)
	}
}

// TestMangaTranslateEndpointContract pins POST /api/v1/manga/translate: 400 for an empty
// or oversized title, 503 translate_unavailable when no API key / translator is configured.
// A successful call is covered by the manga package tests with a mock interpreter.
func TestMangaTranslateEndpointContract(t *testing.T) {
	t.Setenv("OPENCODE_GO_API_KEY", "")

	dir := t.TempDir()
	db, err := sqlite.Open(filepath.Join(dir, "keeper.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	as, err := assets.NewStore(filepath.Join(dir, "assets"))
	if err != nil {
		t.Fatalf("assets: %v", err)
	}
	cfg := config.Default()
	cfg.Server.AuthToken = "test-secret"
	srv := NewServer(cfg, db, as)

	mangaDir := filepath.Join(dir, "manga")
	sel := clashproxy.New(clashproxy.Config{})
	reg := manga.NewRegistry()
	dl := manga.NewDownloadManager(filepath.Join(mangaDir, "library"), reg)
	svc := manga.NewService(mangaDir, sel, reg, dl, false)
	srv.SetMangaService(svc)
	handler := srv.Handler()

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/manga/translate", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	errorCode := func(rec *httptest.ResponseRecorder) string {
		var payload struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
		return payload.Error.Code
	}

	// 1. No translator wired at all.
	rec := post(`{"title":"ナツメと性愛対決"}`)
	if rec.Code != http.StatusServiceUnavailable || errorCode(rec) != "translate_unavailable" {
		t.Fatalf("expected 503 translate_unavailable, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Translator present but without an API key.
	svc.Translator = manga.NewTitleTranslator(config.MangaConfig{
		TranslatePython: "sh",
		TranslateScript: "missing-translate-title.py",
	})
	rec = post(`{"title":"ナツメと性愛対決"}`)
	if rec.Code != http.StatusServiceUnavailable || errorCode(rec) != "translate_unavailable" {
		t.Fatalf("expected 503 without an API key, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Validation runs before availability checks.
	if rec = post(`{"title":"   "}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an empty title, got %d: %s", rec.Code, rec.Body.String())
	}
	tooLong := strings.Repeat("あ", 501)
	if rec = post(`{"title":"` + tooLong + `"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a 501-rune title, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec = post(`not json`); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a malformed body, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Exactly 500 runes passes validation and only fails on availability.
	atLimit := strings.Repeat("あ", 500)
	if rec = post(`{"title":"` + atLimit + `"}`); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for a 500-rune title, got %d: %s", rec.Code, rec.Body.String())
	}
}
