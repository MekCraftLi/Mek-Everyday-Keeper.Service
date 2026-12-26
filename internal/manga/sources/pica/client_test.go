package pica

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
)

func TestSignDeterministicHex(t *testing.T) {
	sig1 := Sign("categories", "GET", "1700000000", "0123456789abcdef0123456789abcdef")
	sig2 := Sign("categories", "get", "1700000000", "0123456789abcdef0123456789abcdef")
	if len(sig1) != 64 {
		t.Fatalf("expected 64-char sha256 hmac hex, got %d", len(sig1))
	}
	if sig1 != sig2 {
		t.Fatalf("expected case-insensitive signing match, got %s vs %s", sig1, sig2)
	}
}

func TestStaticURLAvoidsDoubleStatic(t *testing.T) {
	got1 := staticURL(map[string]any{
		"fileServer": "https://storage-b.picacomic.com",
		"path":       "tobs/xxx.jpg",
	})
	if got1 != "https://storage-b.picacomic.com/static/tobs/xxx.jpg" {
		t.Fatalf("unexpected normal static url: %s", got1)
	}

	got2 := staticURL(map[string]any{
		"fileServer": "https://diwodiwo.xyz/static",
		"path":       "every-see.jpg",
	})
	if got2 != "https://diwodiwo.xyz/static/every-see.jpg" {
		t.Fatalf("unexpected diwodiwo static url (double /static bug): %s", got2)
	}

	got3 := staticURL(map[string]any{
		"fileServer": "https://diwodiwo.xyz/static/",
		"path":       "/every-see.jpg",
	})
	if got3 != "https://diwodiwo.xyz/static/every-see.jpg" {
		t.Fatalf("unexpected trimmed static url: %s", got3)
	}
}

func TestBuildListPathParams(t *testing.T) {
	latest := buildListPath(manga.FilterParams{Page: 1})
	if latest != "comics?page=1&s=dd" {
		t.Fatalf("expected latest default s=dd, got %s", latest)
	}

	byTag := buildListPath(manga.FilterParams{Tag: "純愛", Order: "ld", Page: 2})
	if !strings.Contains(byTag, "page=2") || !strings.Contains(byTag, "t=%E7%B4%94%E6%84%9B") || !strings.Contains(byTag, "s=ld") {
		t.Fatalf("unexpected tag query: %s", byTag)
	}

	byAuthor := buildListPath(manga.FilterParams{Author: "夢乃狸", Page: 1})
	if !strings.Contains(byAuthor, "a=%E5%A4%A2%E4%B9%83%E7%8B%B8") {
		t.Fatalf("unexpected author query: %s", byAuthor)
	}
}

// TestFavoritesRequestsNewestFirstPath pins the upstream URL of Favorites(). Incremental
// library sync depends on `s=dd`, which reverses PicACG's oldest-first favorite ordering, so
// page 1 must hold the most recently favorited comics.
func TestFavoritesRequestsNewestFirstPath(t *testing.T) {
	type captured struct {
		path  string
		query url.Values
	}
	got := captured{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.query = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"comics":{"docs":[{"_id":"comic-1","title":"新收藏"}],"total":42,"page":2,"pages":5}}}`))
	}))
	defer srv.Close()

	c := New(t.TempDir(), nil)
	c.baseURL = srv.URL
	c.httpClient = srv.Client()
	c.mu.Lock()
	c.session = &persistedSession{Token: "test-token", Email: "tester@example.com"}
	c.mu.Unlock()

	fp, err := c.Favorites(context.Background(), 2, "")
	if err != nil {
		t.Fatalf("Favorites: %v", err)
	}
	if got.path != "/users/favourite" {
		t.Fatalf("expected /users/favourite, got %s", got.path)
	}
	if got.query.Get("page") != "2" || got.query.Get("s") != "dd" {
		t.Fatalf("expected page=2&s=dd, got %s", got.query.Encode())
	}
	if fp.Page != 2 || fp.Pages != 5 || fp.Total != 42 {
		t.Fatalf("unexpected favorites paging: page=%d pages=%d total=%d", fp.Page, fp.Pages, fp.Total)
	}
	if len(fp.Items) != 1 || fp.Items[0].ID != "comic-1" || fp.Items[0].SourceID != "pica" {
		t.Fatalf("unexpected favorites items: %#v", fp.Items)
	}
}

// newTestClient returns a client wired to a local httptest server with the 429 backoff
// shortened so unit tests stay fast.
func newTestClient(t *testing.T, srv *httptest.Server, wait time.Duration) *Client {
	t.Helper()
	c := New(t.TempDir(), nil)
	c.baseURL = srv.URL
	c.httpClient = srv.Client()
	c.retry429Wait = wait
	return c
}

// TestCallRetriesOnceAfter429 verifies a single 429 is absorbed by one short wait + retry.
func TestCallRetriesOnceAfter429(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"rate limited"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"comics":{"docs":[]}}}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv, 10*time.Millisecond)
	status, _, err := c.call(context.Background(), http.MethodGet, "comics?page=1", nil, true)
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("expected HTTP 200 after the retry, got %d", status)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("expected exactly 2 upstream attempts (initial + one retry), got %d", got)
	}
}

// TestCall429PersistsReturnsRateLimitError verifies a still-limited retry surfaces a clear error.
func TestCall429PersistsReturnsRateLimitError(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"rate limited"}`))
	}))
	defer srv.Close()

	c := newTestClient(t, srv, 10*time.Millisecond)
	start := time.Now()
	status, _, err := c.call(context.Background(), http.MethodGet, "comics?page=1", nil, true)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected an error when 429 persists after the retry")
	}
	if status != http.StatusTooManyRequests {
		t.Fatalf("expected HTTP 429 status, got %d", status)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("expected exactly 2 upstream attempts, got %d", got)
	}
	if elapsed < c.retry429Wait {
		t.Fatalf("retry did not wait before retrying (took %s, wait %s)", elapsed, c.retry429Wait)
	}
	msg := err.Error()
	if !strings.Contains(msg, "HTTP 429") || !strings.Contains(msg, "频率限制") {
		t.Fatalf("expected a clear rate-limit error, got %q", msg)
	}
	if !strings.Contains(msg, c.retry429Wait.String()) {
		t.Fatalf("expected the error to mention the %s wait, got %q", c.retry429Wait, msg)
	}
}

// TestCallDoesNotRetryWhenDisabled covers login-style calls, which must not repeat a 429.
func TestCallDoesNotRetryWhenDisabled(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c := newTestClient(t, srv, 10*time.Millisecond)
	status, _, err := c.call(context.Background(), http.MethodPost, "auth/sign-in", nil, false)
	if err == nil {
		t.Fatal("expected an error for a 429 without retry")
	}
	if status != http.StatusTooManyRequests {
		t.Fatalf("expected HTTP 429 status, got %d", status)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("expected exactly 1 upstream attempt, got %d", got)
	}
}

/* ---------- ServePage: transient failures must never poison the cache ---------- */

func validJPEG() []byte {
	buf := make([]byte, 512)
	buf[0], buf[1], buf[2] = 0xFF, 0xD8, 0xFF
	buf[len(buf)-2], buf[len(buf)-1] = 0xFF, 0xD9
	return buf
}

func newServePageTestClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	c := New(t.TempDir(), nil)
	c.httpClient = srv.Client()
	c.allowAnyImgHost = true
	c.imgRetryDelays = []time.Duration{0}
	return c
}

// TestServePageRetryableFailuresReturnError pins the production regression: a 403 /
// 429 / 5xx / Cloudflare HTML challenge used to become a fake 200 SVG placeholder
// plus a 60s negative cache entry, so Coil showed broken pages long after recovery.
func TestServePageRetryableFailuresReturnError(t *testing.T) {
	challenge := []byte("<!DOCTYPE html><html><head><title>Just a moment...</title></head>" +
		"<body>Checking your browser before accessing the site.</body></html>")
	cases := []struct {
		name   string
		status int
		body   []byte
	}{
		{name: "forbidden", status: http.StatusForbidden, body: []byte("blocked")},
		{name: "rate_limited", status: http.StatusTooManyRequests, body: []byte("slow down")},
		{name: "server_error", status: http.StatusInternalServerError, body: []byte("boom")},
		{name: "bad_gateway", status: http.StatusBadGateway, body: []byte("bad gateway")},
		{name: "cloudflare_challenge", status: http.StatusOK, body: challenge},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&hits, 1)
				w.WriteHeader(tc.status)
				_, _ = w.Write(tc.body)
			}))
			defer srv.Close()

			c := newServePageTestClient(t, srv)
			rawURL := srv.URL + "/static/page.jpg"

			data, ct, err := c.ServePage(context.Background(), "", "", rawURL)
			if err == nil {
				t.Fatalf("expected a real error, got data=%d bytes ct=%q", len(data), ct)
			}
			if data != nil || ct != "" {
				t.Fatalf("expected no placeholder payload on failure, got %d bytes ct=%q", len(data), ct)
			}
			if errors.Is(err, manga.ErrNotFound) {
				t.Fatalf("transient failure must not masquerade as ErrNotFound: %v", err)
			}

			// The next call must reach upstream again: no 60s negative cache.
			if _, _, err := c.ServePage(context.Background(), "", "", rawURL); err == nil {
				t.Fatal("expected the second call to keep failing while upstream is unhealthy")
			}
			if got := atomic.LoadInt32(&hits); got != 2 {
				t.Fatalf("expected 2 upstream attempts (no negative caching), got %d", got)
			}
		})
	}
}

// TestServePageSucceedsAfterUpstreamRecovers proves failures are not sticky: the very
// next call works and is then served from the validated disk cache.
func TestServePageSucceedsAfterUpstreamRecovers(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	var hits int32
	jpg := validJPEG()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&hits, 1)
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("temporarily unavailable"))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(jpg)
	}))
	defer srv.Close()

	c := newServePageTestClient(t, srv)
	rawURL := srv.URL + "/static/page.jpg"

	if _, _, err := c.ServePage(context.Background(), "", "", rawURL); err == nil {
		t.Fatal("expected the first call to fail while upstream returns 503")
	}
	fail.Store(false)

	data, ct, err := c.ServePage(context.Background(), "", "", rawURL)
	if err != nil {
		t.Fatalf("expected the call after recovery to succeed: %v", err)
	}
	if ct != "image/jpeg" || len(data) != len(jpg) {
		t.Fatalf("unexpected recovered payload: ct=%q len=%d", ct, len(data))
	}

	// Third call is served from disk without another upstream request.
	if _, _, err := c.ServePage(context.Background(), "", "", rawURL); err != nil {
		t.Fatalf("expected cached read: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("expected 2 upstream hits (fail + recover), got %d", got)
	}
}

// TestServePageNotFoundReturnsErrNotFound pins 404/410 handling: a missing object is
// definitive, not retryable, and must surface ErrNotFound instead of an SVG placeholder.
func TestServePageNotFoundReturnsErrNotFound(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				atomic.AddInt32(&hits, 1)
				w.WriteHeader(status)
			}))
			defer srv.Close()

			c := newServePageTestClient(t, srv)
			// Several retries configured, yet a 404/410 must return immediately.
			c.imgRetryDelays = []time.Duration{0, time.Millisecond, time.Millisecond}
			data, ct, err := c.ServePage(context.Background(), "", "", srv.URL+"/static/missing.jpg")
			if !errors.Is(err, manga.ErrNotFound) {
				t.Fatalf("expected ErrNotFound, got data=%d ct=%q err=%v", len(data), ct, err)
			}
			if got := atomic.LoadInt32(&hits); got != 1 {
				t.Fatalf("expected a single upstream attempt for %d, got %d", status, got)
			}
		})
	}
}

// TestAllowedImageHosts covers the CDN families PicACG currently rotates through.
func TestAllowedImageHosts(t *testing.T) {
	allowed := []string{
		"picacomic.com",
		"storage1.picacomic.com",
		"storage-b.picacomic.com",
		"diwodiwo.xyz",
		"bidobido.xyz",
		"wikawika.xyz",
		"img.wikawika.xyz",
		"pica-web.wakamoment.tk",
		"pica-web.waka.moe",
	}
	for _, host := range allowed {
		if !allowedImgHostRe.MatchString(host) {
			t.Errorf("expected %q to be an allowed PicACG image host", host)
		}
	}
	disallowed := []string{
		"evil.com",
		"picacomic.com.evil.com",
		"notpicacomic.com",
		"wikawika.xyz.evil.com",
	}
	for _, host := range disallowed {
		if allowedImgHostRe.MatchString(host) {
			t.Errorf("expected %q to be rejected", host)
		}
	}
}

func TestFavoritesNewestFirst(t *testing.T) {
	c := New(t.TempDir(), nil)
	if !c.FavoritesNewestFirst() {
		t.Fatal("expected pica favorites pages to be newest-first")
	}
}

func TestAccountPopulatesFavoritesCount(t *testing.T) {
	t.Run("successful favorites fetch fills profile count", func(t *testing.T) {
		var favoriteHits int32
		var favoriteQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/users/favourite":
				atomic.AddInt32(&favoriteHits, 1)
				favoriteQuery = r.URL.Query().Encode()
				_, _ = w.Write([]byte(`{"data":{"comics":{"docs":[],"total":37,"page":1,"pages":4}}}`))
			case "/users/profile":
				_, _ = w.Write([]byte(`{"data":{"user":{"_id":"u1","name":"Tester","email":"t@example.com"}}}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		c := newTestClient(t, srv, 10*time.Millisecond)
		c.mu.Lock()
		c.session = &persistedSession{
			Token:   "test-token",
			Email:   "t@example.com",
			Profile: map[string]any{"_id": "u1", "name": "Tester", "email": "t@example.com"},
		}
		c.mu.Unlock()

		status, err := c.Account(context.Background())
		if err != nil {
			t.Fatalf("Account: %v", err)
		}
		if status.Profile == nil || status.Profile.Favorites != 37 {
			t.Fatalf("expected profile favorites=37, got %#v", status.Profile)
		}
		if atomic.LoadInt32(&favoriteHits) != 1 {
			t.Fatalf("expected one favorites request, got %d", atomic.LoadInt32(&favoriteHits))
		}
		if !strings.Contains(favoriteQuery, "s=dd") {
			t.Fatalf("expected favorites count request to use newest-first ordering, got %q", favoriteQuery)
		}
	})

	t.Run("favorites failure does not fail Account", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		}))
		defer srv.Close()

		c := newTestClient(t, srv, 10*time.Millisecond)
		c.mu.Lock()
		c.session = &persistedSession{
			Token:   "test-token",
			Email:   "t@example.com",
			Profile: map[string]any{"_id": "u1", "name": "Tester", "email": "t@example.com"},
		}
		c.mu.Unlock()

		status, err := c.Account(context.Background())
		if err != nil {
			t.Fatalf("Account should ignore favorites errors, got: %v", err)
		}
		if status.Profile == nil || status.Profile.Username != "Tester" || status.Profile.Favorites != 0 {
			t.Fatalf("unexpected profile after favorites failure: %#v", status.Profile)
		}
	})
}
