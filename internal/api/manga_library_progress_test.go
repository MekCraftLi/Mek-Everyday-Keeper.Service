package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

type libProgressResp struct {
	OK           bool   `json:"ok"`
	Found        bool   `json:"found"`
	SourceID     string `json:"source_id"`
	ComicID      string `json:"comic_id"`
	Title        string `json:"title"`
	InLibrary    bool   `json:"in_library"`
	ChapterID    string `json:"chapter_id"`
	ChapterTitle string `json:"chapter_title"`
	PageIndex    int    `json:"page_index"`
	TotalPages   int    `json:"total_pages"`
	LastReadAtMs int64  `json:"last_read_at_ms"`
	ReadingMode  string `json:"reading_mode"`
	Chapters     []struct {
		ChapterID    string `json:"chapter_id"`
		ChapterTitle string `json:"chapter_title"`
		PageIndex    int    `json:"page_index"`
		TotalPages   int    `json:"total_pages"`
		LastReadAtMs int64  `json:"last_read_at_ms"`
		IsRead       bool   `json:"is_read"`
	} `json:"chapters"`
}

func TestMangaLibReadingProgressHTTP(t *testing.T) {
	src := newLibSyncSource("mock", true, 10, nil)
	srv, h := newMangaLibTestServer(t, src)
	saveLibFavorite(t, srv, "mock", "A", "Favorite A")

	putProgress := func(srcID, comicID, payload string) libProgressResp {
		t.Helper()
		code, raw := doLibRequest(t, h, http.MethodPut, "/api/v1/manga/library/progress/"+srcID+"/"+comicID, payload)
		if code != http.StatusOK {
			t.Fatalf("PUT progress HTTP %d: %s", code, raw)
		}
		var resp libProgressResp
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatalf("decode PUT progress: %v (%s)", err, raw)
		}
		return resp
	}

	// Existing favorite: in_library and richer title are preserved.
	got := putProgress("mock", "A", `{
		"title": "ignored",
		"chapter_id": "c1",
		"chapter_title": "Chapter 1",
		"page_index": 3,
		"total_pages": 10,
		"reading_mode": "webtoon",
		"last_read_at_ms": 1000
	}`)
	if !got.OK || !got.Found || !got.InLibrary || got.Title != "Favorite A" {
		t.Fatalf("unexpected favorite progress response: %#v", got)
	}
	if got.SourceID != "mock" || got.ComicID != "A" ||
		got.ChapterID != "c1" || got.ChapterTitle != "Chapter 1" ||
		got.PageIndex != 3 || got.TotalPages != 10 ||
		got.LastReadAtMs != 1000 || got.ReadingMode != "webtoon" {
		t.Fatalf("unexpected progress fields: %#v", got)
	}
	if len(got.Chapters) != 1 || got.Chapters[0].ChapterID != "c1" || got.Chapters[0].PageIndex != 3 {
		t.Fatalf("unexpected chapters: %#v", got.Chapters)
	}

	// GET returns the same stored progress.
	code, raw := doLibRequest(t, h, http.MethodGet, "/api/v1/manga/library/progress/mock/A", "")
	if code != http.StatusOK {
		t.Fatalf("GET progress HTTP %d: %s", code, raw)
	}
	var stored libProgressResp
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("decode GET progress: %v (%s)", err, raw)
	}
	if !stored.Found || stored.ChapterID != "c1" || stored.PageIndex != 3 || stored.ReadingMode != "webtoon" {
		t.Fatalf("unexpected GET progress: %#v", stored)
	}

	// Unknown comic reports found=false without an error.
	code, raw = doLibRequest(t, h, http.MethodGet, "/api/v1/manga/library/progress/mock/missing", "")
	if code != http.StatusOK {
		t.Fatalf("GET missing progress HTTP %d: %s", code, raw)
	}
	var missing libProgressResp
	if err := json.Unmarshal(raw, &missing); err != nil {
		t.Fatalf("decode missing progress: %v (%s)", err, raw)
	}
	if missing.Found {
		t.Fatalf("expected found=false for unread comic: %#v", missing)
	}

	// Non-favorite comic B is readable without entering the local library.
	gotB := putProgress("mock", "B", `{
		"comic_title": "Comic B",
		"chapter_id": "cb1",
		"chapter_title": "Chapter B1",
		"page_index": 0,
		"total_pages": 5,
		"last_read_at_ms": 2000
	}`)
	if gotB.InLibrary || gotB.Title != "Comic B" || gotB.ChapterID != "cb1" {
		t.Fatalf("unexpected non-library progress: %#v", gotB)
	}

	// Update A to a second chapter so history picks the latest chapter and ordering.
	got = putProgress("mock", "A", `{
		"chapter_id": "c2",
		"chapter_title": "Chapter 2",
		"last_page": 1,
		"total_pages": 20,
		"last_read_at_ms": 3000
	}`)
	if got.ChapterID != "c2" || got.PageIndex != 1 || got.TotalPages != 20 || len(got.Chapters) != 2 {
		t.Fatalf("unexpected updated progress: %#v", got)
	}

	type historyResp struct {
		OK    bool `json:"ok"`
		Items []struct {
			SourceID     string `json:"source_id"`
			ComicID      string `json:"comic_id"`
			Title        string `json:"title"`
			InLibrary    bool   `json:"in_library"`
			ChapterID    string `json:"chapter_id"`
			ChapterTitle string `json:"chapter_title"`
			PageIndex    int    `json:"page_index"`
			TotalPages   int    `json:"total_pages"`
			LastReadAtMs int64  `json:"last_read_at_ms"`
		} `json:"items"`
		Total   int  `json:"total"`
		Page    int  `json:"page"`
		Limit   int  `json:"limit"`
		Pages   int  `json:"pages"`
		HasMore bool `json:"has_more"`
	}
	code, raw = doLibRequest(t, h, http.MethodGet, "/api/v1/manga/library/history?page=1&limit=1", "")
	if code != http.StatusOK {
		t.Fatalf("GET history HTTP %d: %s", code, raw)
	}
	var hist historyResp
	if err := json.Unmarshal(raw, &hist); err != nil {
		t.Fatalf("decode history: %v (%s)", err, raw)
	}
	if !hist.OK || hist.Total != 2 || hist.Page != 1 || hist.Limit != 1 || hist.Pages != 2 || !hist.HasMore {
		t.Fatalf("unexpected history paging: %#v", hist)
	}
	if len(hist.Items) != 1 || hist.Items[0].ComicID != "A" ||
		hist.Items[0].ChapterID != "c2" || hist.Items[0].PageIndex != 1 ||
		hist.Items[0].TotalPages != 20 || !hist.Items[0].InLibrary ||
		hist.Items[0].LastReadAtMs != 3000 {
		t.Fatalf("unexpected newest history item: %#v", hist.Items)
	}

	code, raw = doLibRequest(t, h, http.MethodGet, "/api/v1/manga/library/history?page=2&limit=1", "")
	if code != http.StatusOK {
		t.Fatalf("GET history page 2 HTTP %d: %s", code, raw)
	}
	var hist2 historyResp
	if err := json.Unmarshal(raw, &hist2); err != nil {
		t.Fatalf("decode history page 2: %v (%s)", err, raw)
	}
	if len(hist2.Items) != 1 || hist2.Items[0].ComicID != "B" || hist2.Items[0].InLibrary || hist2.HasMore {
		t.Fatalf("unexpected second history page: %#v", hist2)
	}

	// B must remain outside the local favorites list.
	if fav := getLibFavorite(t, srv, "mock", "B"); fav != nil {
		t.Fatalf("reading a comic must not add it to favorites: %#v", fav)
	}
}
