package pica

import (
	"strings"
	"testing"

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
