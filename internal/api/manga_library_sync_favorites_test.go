package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

type libSocialSource struct {
	*libSyncSource
	detailFavorite bool
	detailErr      error
	toggleErr      error
	toggleCalls    int
	lastToggleID   string
}

func (s *libSocialSource) Detail(_ context.Context, comicID string) (*manga.ComicDetail, error) {
	if s.detailErr != nil {
		return nil, s.detailErr
	}
	return &manga.ComicDetail{ID: comicID, SourceID: s.id, IsFavorite: s.detailFavorite}, nil
}

func (s *libSocialSource) Comments(context.Context, string, int) (*manga.CommentPage, error) {
	return nil, manga.ErrUnsupported
}

func (s *libSocialSource) PostComment(context.Context, string, string) (string, error) {
	return "", manga.ErrUnsupported
}

func (s *libSocialSource) ToggleFavorite(_ context.Context, comicID string) (*manga.SocialActionResult, error) {
	s.toggleCalls++
	s.lastToggleID = comicID
	if s.toggleErr != nil {
		return nil, s.toggleErr
	}
	fav := true
	return &manga.SocialActionResult{IsFavorite: &fav, Message: "已收藏"}, nil
}

func (s *libSocialSource) ToggleLike(context.Context, string) (*manga.SocialActionResult, error) {
	return nil, manga.ErrUnsupported
}

type libSaveFavoriteResp struct {
	Favorited    bool   `json:"favorited"`
	RemoteNote   string `json:"remote_note"`
	RemoteSynced bool   `json:"remote_synced"`
	RemoteError  string `json:"remote_error"`
}

func saveLibFavoriteViaAPI(t *testing.T, h http.Handler, sourceID, comicID string) libSaveFavoriteResp {
	t.Helper()
	payload := `{"source_id":"` + sourceID + `","comic_id":"` + comicID + `","title":"T","sync_remote":true}`
	code, raw := doLibRequest(t, h, http.MethodPost, "/api/v1/manga/library/favorites", payload)
	if code != http.StatusOK {
		t.Fatalf("save favorite HTTP %d: %s", code, raw)
	}
	var resp libSaveFavoriteResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode save favorite response: %v (%s)", err, raw)
	}
	return resp
}

func TestMangaLibSaveFavoriteSyncRemoteIsIdempotent(t *testing.T) {
	t.Run("already favorited does not toggle off", func(t *testing.T) {
		src := &libSocialSource{libSyncSource: newLibSyncSource("mock", true, 10, nil), detailFavorite: true}
		_, h := newMangaLibTestServer(t, src)

		resp := saveLibFavoriteViaAPI(t, h, "mock", "A")
		if src.toggleCalls != 0 {
			t.Fatalf("ToggleFavorite must not be called for an already-favorited comic, got %d calls", src.toggleCalls)
		}
		if !resp.RemoteSynced || resp.RemoteError != "" {
			t.Fatalf("expected remote_synced=true remote_error empty, got %#v", resp)
		}
	})

	t.Run("toggle error is surfaced", func(t *testing.T) {
		src := &libSocialSource{
			libSyncSource:  newLibSyncSource("mock", true, 10, nil),
			detailFavorite: false,
			toggleErr:      errors.New("remote boom"),
		}
		_, h := newMangaLibTestServer(t, src)

		resp := saveLibFavoriteViaAPI(t, h, "mock", "B")
		if src.toggleCalls != 1 || src.lastToggleID != "B" {
			t.Fatalf("expected one ToggleFavorite call for B, got calls=%d id=%q", src.toggleCalls, src.lastToggleID)
		}
		if resp.RemoteSynced {
			t.Fatalf("expected remote_synced=false on toggle failure, got %#v", resp)
		}
		if !strings.Contains(resp.RemoteError, "remote boom") {
			t.Fatalf("expected remote_error to surface toggle failure, got %q", resp.RemoteError)
		}
	})

	t.Run("not favorited toggles on", func(t *testing.T) {
		src := &libSocialSource{libSyncSource: newLibSyncSource("mock", true, 10, nil), detailFavorite: false}
		_, h := newMangaLibTestServer(t, src)

		resp := saveLibFavoriteViaAPI(t, h, "mock", "C")
		if src.toggleCalls != 1 || src.lastToggleID != "C" {
			t.Fatalf("expected one ToggleFavorite call for C, got calls=%d id=%q", src.toggleCalls, src.lastToggleID)
		}
		if !resp.RemoteSynced || resp.RemoteError != "" || resp.RemoteNote != "已收藏" {
			t.Fatalf("unexpected successful sync response: %#v", resp)
		}
	})
}

func TestMangaLibSyncAssignsDescendingFavoritedAt(t *testing.T) {
	for _, newestFirst := range []bool{true, false} {
		t.Run("newestFirst="+boolString(newestFirst), func(t *testing.T) {
			flat := []manga.ComicSummary{
				libTestSummary("n1", "new 1"),
				libTestSummary("n2", "new 2"),
				libTestSummary("n3", "new 3"),
			}
			src := newLibSyncSource("mock", newestFirst, 2, flat)
			srv, h := newMangaLibTestServer(t, src)

			resp := runLibSync(t, h, "mock", `{"mode":"full"}`)
			if resp.Imported != 3 {
				t.Fatalf("expected 3 imports, got %d", resp.Imported)
			}

			f1 := getLibFavorite(t, srv, "mock", "n1")
			f2 := getLibFavorite(t, srv, "mock", "n2")
			f3 := getLibFavorite(t, srv, "mock", "n3")
			if f1 == nil || f2 == nil || f3 == nil {
				t.Fatalf("expected all three comics imported: %#v %#v %#v", f1, f2, f3)
			}
			if !(f1.FavoritedAtMs > f2.FavoritedAtMs && f2.FavoritedAtMs > f3.FavoritedAtMs) {
				t.Fatalf("expected descending favorited_at, got n1=%d n2=%d n3=%d",
					f1.FavoritedAtMs, f2.FavoritedAtMs, f3.FavoritedAtMs)
			}

			code, raw := doLibRequest(t, h, http.MethodGet, "/api/v1/manga/library/favorites?sort=favorited_asc", "")
			if code != http.StatusOK {
				t.Fatalf("list favorites HTTP %d: %s", code, raw)
			}
			var listed struct {
				Items []sqlite.LocalMangaFavorite `json:"items"`
			}
			if err := json.Unmarshal(raw, &listed); err != nil {
				t.Fatalf("decode favorites list: %v (%s)", err, raw)
			}
			if len(listed.Items) != 3 ||
				listed.Items[0].ID != "mock:n3" ||
				listed.Items[1].ID != "mock:n2" ||
				listed.Items[2].ID != "mock:n1" {
				t.Fatalf("expected favorited_asc order n3,n2,n1, got %#v", listed.Items)
			}
		})
	}
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

type libRemoveFavoriteResp struct {
	OK           bool   `json:"ok"`
	Favorited    bool   `json:"favorited"`
	RemoteSynced bool   `json:"remote_synced"`
	RemoteError  string `json:"remote_error"`
}

func removeLibFavoriteViaAPI(t *testing.T, h http.Handler, sourceID, comicID string, syncRemote bool) libRemoveFavoriteResp {
	t.Helper()
	path := "/api/v1/manga/library/favorites/" + sourceID + "/" + comicID
	if syncRemote {
		path += "?sync_remote=1"
	}
	code, raw := doLibRequest(t, h, http.MethodDelete, path, "")
	if code != http.StatusOK {
		t.Fatalf("remove favorite HTTP %d: %s", code, raw)
	}
	var resp libRemoveFavoriteResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode remove favorite response: %v (%s)", err, raw)
	}
	return resp
}

func TestMangaLibRemoveFavoriteSyncRemoteIsIdempotent(t *testing.T) {
	t.Run("already not favorited remotely does not toggle back on", func(t *testing.T) {
		src := &libSocialSource{libSyncSource: newLibSyncSource("mock", true, 10, nil), detailFavorite: false}
		srv, h := newMangaLibTestServer(t, src)
		saveLibFavorite(t, srv, "mock", "A", "A")

		resp := removeLibFavoriteViaAPI(t, h, "mock", "A", true)
		if src.toggleCalls != 0 {
			t.Fatalf("ToggleFavorite must not be called when remote is already not favorited, got %d calls", src.toggleCalls)
		}
		if !resp.OK || resp.Favorited || !resp.RemoteSynced || resp.RemoteError != "" {
			t.Fatalf("unexpected idempotent remove response: %#v", resp)
		}
		if fav := getLibFavorite(t, srv, "mock", "A"); fav != nil {
			t.Fatalf("expected local favorite removed, got %#v", fav)
		}
	})

	t.Run("still favorited remotely toggles once", func(t *testing.T) {
		src := &libSocialSource{libSyncSource: newLibSyncSource("mock", true, 10, nil), detailFavorite: true}
		srv, h := newMangaLibTestServer(t, src)
		saveLibFavorite(t, srv, "mock", "B", "B")

		resp := removeLibFavoriteViaAPI(t, h, "mock", "B", true)
		if src.toggleCalls != 1 || src.lastToggleID != "B" {
			t.Fatalf("expected one ToggleFavorite call for B, got calls=%d id=%q", src.toggleCalls, src.lastToggleID)
		}
		if !resp.OK || resp.Favorited || !resp.RemoteSynced || resp.RemoteError != "" {
			t.Fatalf("unexpected remove response: %#v", resp)
		}
		if fav := getLibFavorite(t, srv, "mock", "B"); fav != nil {
			t.Fatalf("expected local favorite removed, got %#v", fav)
		}
	})

	t.Run("detail error is surfaced and toggle is skipped", func(t *testing.T) {
		src := &libSocialSource{
			libSyncSource: newLibSyncSource("mock", true, 10, nil),
			detailErr:     errors.New("detail boom"),
		}
		_, h := newMangaLibTestServer(t, src)

		resp := removeLibFavoriteViaAPI(t, h, "mock", "C", true)
		if src.toggleCalls != 0 {
			t.Fatalf("expected no ToggleFavorite call after Detail error, got %d", src.toggleCalls)
		}
		if !resp.OK || resp.Favorited || resp.RemoteSynced || !strings.Contains(resp.RemoteError, "detail boom") {
			t.Fatalf("expected surfaced detail error, got %#v", resp)
		}
	})

	t.Run("toggle error is surfaced", func(t *testing.T) {
		src := &libSocialSource{
			libSyncSource:  newLibSyncSource("mock", true, 10, nil),
			detailFavorite: true,
			toggleErr:      errors.New("remote boom"),
		}
		_, h := newMangaLibTestServer(t, src)

		resp := removeLibFavoriteViaAPI(t, h, "mock", "D", true)
		if src.toggleCalls != 1 || src.lastToggleID != "D" {
			t.Fatalf("expected one ToggleFavorite call for D, got calls=%d id=%q", src.toggleCalls, src.lastToggleID)
		}
		if !resp.OK || resp.Favorited || resp.RemoteSynced || !strings.Contains(resp.RemoteError, "remote boom") {
			t.Fatalf("expected surfaced toggle error, got %#v", resp)
		}
	})

	t.Run("without sync_remote only removes locally", func(t *testing.T) {
		src := &libSocialSource{libSyncSource: newLibSyncSource("mock", true, 10, nil), detailFavorite: true}
		_, h := newMangaLibTestServer(t, src)

		resp := removeLibFavoriteViaAPI(t, h, "mock", "E", false)
		if src.toggleCalls != 0 {
			t.Fatalf("expected no remote call without sync_remote, got %d", src.toggleCalls)
		}
		if !resp.OK || resp.Favorited || resp.RemoteSynced || resp.RemoteError != "" {
			t.Fatalf("unexpected local-only remove response: %#v", resp)
		}
	})
}
