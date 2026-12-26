package jm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/clashproxy"
)

func newJMHTTPSClient(t *testing.T, srv *httptest.Server) *Client {
	t.Helper()
	c := New(t.TempDir(), clashproxy.New(clashproxy.Config{}))
	c.host = strings.TrimPrefix(srv.URL, "https://")
	c.httpClient = srv.Client()
	return c
}

func TestSearchJMCodeUsesDetail(t *testing.T) {
	var albumHits, searchHits int32
	var gotID string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/album":
			atomic.AddInt32(&albumHits, 1)
			gotID = r.URL.Query().Get("id")
			_, _ = w.Write([]byte(`{"code":200,"data":{"id":"123456","name":"Direct Album","author":["Alice"],"tags":["tag1"],"total_views":10,"likes":2,"total_photos":5}}`))
		case "/search":
			atomic.AddInt32(&searchHits, 1)
			_, _ = w.Write([]byte(`{"code":200,"data":{"content":[{"id":"999","name":"Wrong Search Hit"}],"total":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newJMHTTPSClient(t, srv)
	for _, query := range []string{"123456", "JM123456", " jm_123456 "} {
		page, err := c.Search(context.Background(), query, "", 1)
		if err != nil {
			t.Fatalf("Search(%q): %v", query, err)
		}
		if atomic.LoadInt32(&searchHits) != 0 {
			t.Fatalf("Search(%q) must not fall back to /search", query)
		}
		if gotID != "123456" {
			t.Fatalf("Search(%q) called /album with id %q", query, gotID)
		}
		if page == nil || len(page.Items) != 1 {
			t.Fatalf("Search(%q) expected 1-item page, got %#v", query, page)
		}
		item := page.Items[0]
		if item.ID != "123456" || item.Title != "Direct Album" || item.Author != "Alice" ||
			item.SourceID != "jm" || item.Pages != 5 || item.Likes != 2 || item.Views != 10 {
			t.Fatalf("Search(%q) unexpected item: %#v", query, item)
		}
		if len(item.Tags) != 1 || item.Tags[0] != "tag1" {
			t.Fatalf("Search(%q) unexpected tags: %#v", query, item.Tags)
		}
		if page.Total != 1 || page.Page != 1 || page.Pages != 1 || page.HasMore {
			t.Fatalf("Search(%q) unexpected paging: %#v", query, page)
		}
	}
	if got := atomic.LoadInt32(&albumHits); got == 0 {
		t.Fatalf("expected /album to be hit for JM code lookups")
	}
}

func TestSearchJMCodeFallsBackToSearchOnNotFound(t *testing.T) {
	var albumHits, searchHits int32
	var gotQuery string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/album":
			atomic.AddInt32(&albumHits, 1)
			_, _ = w.Write([]byte(`{"code":200,"data":{}}`))
		case "/search":
			atomic.AddInt32(&searchHits, 1)
			gotQuery = r.URL.Query().Get("search_query")
			_, _ = w.Write([]byte(`{"code":200,"data":{"content":[{"id":"777","name":"Search Hit"}],"total":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newJMHTTPSClient(t, srv)
	page, err := c.Search(context.Background(), "999999", "", 1)
	if err != nil {
		t.Fatalf("Search fallback: %v", err)
	}
	if albumHits != 1 || searchHits != 1 {
		t.Fatalf("expected album=1 search=1 hits, got album=%d search=%d", albumHits, searchHits)
	}
	if gotQuery != "999999" {
		t.Fatalf("expected fallback /search with query 999999, got %q", gotQuery)
	}
	if page == nil || len(page.Items) != 1 || page.Items[0].ID != "777" || page.Items[0].Title != "Search Hit" {
		t.Fatalf("unexpected fallback result: %#v", page)
	}
}

func TestSearchNonCodeQueryUsesSearchDirectly(t *testing.T) {
	var albumHits, searchHits int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/album":
			atomic.AddInt32(&albumHits, 1)
		case "/search":
			atomic.AddInt32(&searchHits, 1)
			_, _ = w.Write([]byte(`{"code":200,"data":{"content":[{"id":"555","name":"Keyword Hit"}],"total":1}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newJMHTTPSClient(t, srv)
	page, err := c.Search(context.Background(), "some keyword", "", 1)
	if err != nil {
		t.Fatalf("Search keyword: %v", err)
	}
	if albumHits != 0 || searchHits != 1 {
		t.Fatalf("expected album=0 search=1 hits, got album=%d search=%d", albumHits, searchHits)
	}
	if page == nil || len(page.Items) != 1 || page.Items[0].ID != "555" {
		t.Fatalf("unexpected keyword result: %#v", page)
	}
}
