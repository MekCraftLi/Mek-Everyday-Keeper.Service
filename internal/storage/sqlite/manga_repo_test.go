package sqlite

import (
	"context"
	"path/filepath"
	"testing"
)

func TestMangaFavoriteRefavoriteUpdatesFavoritedAt(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "manga.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	upsert := func(favAt int64) *LocalMangaFavorite {
		t.Helper()
		fav, err := db.UpsertLocalMangaFavorite(ctx, UpsertMangaFavoriteInput{
			SourceID:      "jm",
			ComicID:       "123",
			Title:         "T",
			FavoritedAtMs: favAt,
		})
		if err != nil {
			t.Fatalf("UpsertLocalMangaFavorite(%d): %v", favAt, err)
		}
		return fav
	}

	if fav := upsert(1000); fav.FavoritedAtMs != 1000 {
		t.Fatalf("expected initial favorited_at 1000, got %d", fav.FavoritedAtMs)
	}
	// Saving an in-library comic without an explicit timestamp preserves its original order.
	if fav := upsert(0); fav.FavoritedAtMs != 1000 {
		t.Fatalf("expected in-library favorited_at preserved at 1000, got %d", fav.FavoritedAtMs)
	}
	// A newer explicit timestamp is allowed to refresh an in-library comic.
	if fav := upsert(2000); fav.FavoritedAtMs != 2000 {
		t.Fatalf("expected newer explicit timestamp to update to 2000, got %d", fav.FavoritedAtMs)
	}

	if err := db.RemoveLocalMangaFavorite(ctx, "jm", "123"); err != nil {
		t.Fatalf("RemoveLocalMangaFavorite: %v", err)
	}
	// Re-favoriting a removed comic (in_library 0 -> 1) resets favorited_at even to an older value.
	if fav := upsert(500); fav.FavoritedAtMs != 500 {
		t.Fatalf("expected re-favorite to reset favorited_at to 500, got %d", fav.FavoritedAtMs)
	}
}

func TestListLocalMangaFavoritesSorting(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "manga_sort.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	seed := []struct {
		id      string
		title   string
		favAt   int64
		updated int64
	}{
		{id: "c1", title: "zeta", favAt: 1000, updated: 3000},
		{id: "c2", title: "alpha", favAt: 3000, updated: 1000},
		{id: "c3", title: "beta", favAt: 2000, updated: 2000},
	}
	for _, s := range seed {
		if _, err := db.UpsertLocalMangaFavorite(ctx, UpsertMangaFavoriteInput{
			SourceID:      "jm",
			ComicID:       s.id,
			Title:         s.title,
			FavoritedAtMs: s.favAt,
		}); err != nil {
			t.Fatalf("seed %s: %v", s.id, err)
		}
		if _, err := db.writeDB.ExecContext(ctx, `UPDATE manga_items SET updated_at = ? WHERE id = ?`,
			s.updated, LocalMangaID("jm", s.id)); err != nil {
			t.Fatalf("update %s: %v", s.id, err)
		}
	}

	orderFor := func(sort string) []string {
		t.Helper()
		res, err := db.ListLocalMangaFavorites(ctx, ListLocalMangaFavoritesFilter{Sort: sort, Limit: 10})
		if err != nil {
			t.Fatalf("ListLocalMangaFavorites(%q): %v", sort, err)
		}
		out := make([]string, 0, len(res.Items))
		for _, it := range res.Items {
			out = append(out, it.ID)
		}
		return out
	}

	cases := []struct {
		sort string
		want []string
	}{
		{sort: "", want: []string{"jm:c2", "jm:c3", "jm:c1"}},
		{sort: "favorited_desc", want: []string{"jm:c2", "jm:c3", "jm:c1"}},
		{sort: "favorited_asc", want: []string{"jm:c1", "jm:c3", "jm:c2"}},
		{sort: "updated_desc", want: []string{"jm:c1", "jm:c3", "jm:c2"}},
		{sort: "title", want: []string{"jm:c2", "jm:c3", "jm:c1"}},
	}
	for _, tc := range cases {
		got := orderFor(tc.sort)
		if len(got) != len(tc.want) {
			t.Fatalf("sort=%q got %v, want %v", tc.sort, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("sort=%q got %v, want %v", tc.sort, got, tc.want)
			}
		}
	}
}

func TestMangaReadingProgressAndHistory(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "manga_progress.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	ctx := context.Background()

	if _, err := db.UpsertLocalMangaFavorite(ctx, UpsertMangaFavoriteInput{
		SourceID: "jm",
		ComicID:  "A",
		Title:    "Favorite A",
	}); err != nil {
		t.Fatalf("seed favorite A: %v", err)
	}

	// Missing progress returns nil without error.
	if prog, err := db.GetMangaReadingProgress(ctx, "jm", "missing"); err != nil || prog != nil {
		t.Fatalf("expected nil progress for unread comic, got %#v err=%v", prog, err)
	}

	// Reading an existing favorite preserves in_library and its richer title.
	prog, err := db.UpsertMangaReadingProgress(ctx, UpsertReadingProgressInput{
		SourceID:     "jm",
		ComicID:      "A",
		ChapterID:    "ch1",
		ChapterTitle: "Chapter 1",
		PageIndex:    2,
		TotalPages:   10,
		ReadingMode:  "webtoon",
		LastReadAtMs: 1000,
	})
	if err != nil {
		t.Fatalf("UpsertMangaReadingProgress(A/ch1): %v", err)
	}
	if !prog.InLibrary || prog.Title != "Favorite A" {
		t.Fatalf("favorite metadata not preserved: %#v", prog)
	}
	if prog.ChapterID != "ch1" || prog.ChapterTitle != "Chapter 1" || prog.PageIndex != 2 ||
		prog.TotalPages != 10 || prog.LastReadAtMs != 1000 || prog.ReadingMode != "webtoon" {
		t.Fatalf("unexpected progress: %#v", prog)
	}
	if len(prog.Chapters) != 1 || prog.Chapters[0].ChapterID != "ch1" {
		t.Fatalf("unexpected chapter progress list: %#v", prog.Chapters)
	}

	// Reading a non-favorited comic creates an in_library=0 item.
	progB, err := db.UpsertMangaReadingProgress(ctx, UpsertReadingProgressInput{
		SourceID:     "jm",
		ComicID:      "B",
		Title:        "Comic B",
		ChapterID:    "b1",
		ChapterTitle: "B Chapter 1",
		PageIndex:    0,
		TotalPages:   5,
		LastReadAtMs: 2000,
	})
	if err != nil {
		t.Fatalf("UpsertMangaReadingProgress(B/b1): %v", err)
	}
	if progB.InLibrary || progB.Title != "Comic B" || progB.ChapterID != "b1" {
		t.Fatalf("unexpected non-library progress: %#v", progB)
	}

	// Updating the same chapter rewrites its page and adds a second chapter cleanly.
	prog, err = db.UpsertMangaReadingProgress(ctx, UpsertReadingProgressInput{
		SourceID:     "jm",
		ComicID:      "A",
		ChapterID:    "ch1",
		ChapterTitle: "Chapter 1",
		PageIndex:    4,
		TotalPages:   10,
		LastReadAtMs: 3000,
	})
	if err != nil {
		t.Fatalf("update A/ch1: %v", err)
	}
	if prog.PageIndex != 4 || prog.LastReadAtMs != 3000 || prog.ReadingMode != "webtoon" || !prog.InLibrary {
		t.Fatalf("unexpected updated progress: %#v", prog)
	}
	if len(prog.Chapters) != 1 || prog.Chapters[0].PageIndex != 4 {
		t.Fatalf("same chapter should update in place: %#v", prog.Chapters)
	}

	prog, err = db.UpsertMangaReadingProgress(ctx, UpsertReadingProgressInput{
		SourceID:     "jm",
		ComicID:      "A",
		ChapterID:    "ch2",
		ChapterTitle: "Chapter 2",
		PageIndex:    0,
		TotalPages:   20,
		LastReadAtMs: 4000,
	})
	if err != nil {
		t.Fatalf("UpsertMangaReadingProgress(A/ch2): %v", err)
	}
	if prog.ChapterID != "ch2" || prog.PageIndex != 0 || len(prog.Chapters) != 2 {
		t.Fatalf("expected latest chapter ch2 with both chapters listed: %#v", prog)
	}
	if prog.Chapters[0].ChapterID != "ch2" || prog.Chapters[1].ChapterID != "ch1" {
		t.Fatalf("expected chapters ordered newest-read first, got %#v", prog.Chapters)
	}
	if fav, err := db.GetLocalMangaFavorite(ctx, "jm", "A"); err != nil || fav == nil {
		t.Fatalf("reading progress must not clear favorite: fav=%#v err=%v", fav, err)
	}
	if favB, err := db.GetLocalMangaFavorite(ctx, "jm", "B"); err != nil || favB != nil {
		t.Fatalf("read-only comic must not appear as favorite: fav=%#v err=%v", favB, err)
	}

	// History is ordered by last_read_at descending and paginates.
	hist, err := db.ListMangaReadingHistory(ctx, 1, 1)
	if err != nil {
		t.Fatalf("ListMangaReadingHistory page 1: %v", err)
	}
	if hist.Total != 2 || hist.Page != 1 || hist.Limit != 1 || hist.Pages != 2 || !hist.HasMore {
		t.Fatalf("unexpected history paging: %#v", hist)
	}
	if len(hist.Items) != 1 || hist.Items[0].ComicID != "A" ||
		hist.Items[0].ChapterID != "ch2" || hist.Items[0].PageIndex != 0 ||
		hist.Items[0].TotalPages != 20 || !hist.Items[0].InLibrary ||
		hist.Items[0].LastReadAtMs != 4000 {
		t.Fatalf("unexpected first history item: %#v", hist.Items)
	}
	hist2, err := db.ListMangaReadingHistory(ctx, 2, 1)
	if err != nil {
		t.Fatalf("ListMangaReadingHistory page 2: %v", err)
	}
	if len(hist2.Items) != 1 || hist2.Items[0].ComicID != "B" || hist2.HasMore {
		t.Fatalf("unexpected second history page: %#v", hist2)
	}

	// Optional session payload records and updates manga_reading_sessions.
	if _, err := db.UpsertMangaReadingProgress(ctx, UpsertReadingProgressInput{
		SourceID:    "jm",
		ComicID:     "A",
		ChapterID:   "ch2",
		PageIndex:   3,
		TotalPages:  20,
		ReadingMode: "webtoon",
		SessionID:   "sess-1",
		DeviceID:    "tablet",
		StartedAtMs: 1000,
		EndedAtMs:   4000,
		DurationMs:  3000,
		StartPage:   1,
	}); err != nil {
		t.Fatalf("record session: %v", err)
	}
	if _, err := db.UpsertMangaReadingProgress(ctx, UpsertReadingProgressInput{
		SourceID:    "jm",
		ComicID:     "A",
		ChapterID:   "ch2",
		PageIndex:   5,
		TotalPages:  20,
		ReadingMode: "webtoon",
		SessionID:   "sess-1",
		DeviceID:    "tablet",
		StartedAtMs: 1000,
		EndedAtMs:   6000,
		DurationMs:  5000,
	}); err != nil {
		t.Fatalf("update session: %v", err)
	}
	var sessCount int
	var durationMs int64
	if err := db.readDB.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(MAX(duration_ms), 0) FROM manga_reading_sessions WHERE manga_id = ?`, LocalMangaID("jm", "A")).Scan(&sessCount, &durationMs); err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	if sessCount != 1 || durationMs != 5000 {
		t.Fatalf("expected one upserted session with duration 5000, got count=%d duration=%d", sessCount, durationMs)
	}
}
