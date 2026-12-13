package manga

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type cacheEntry struct {
	val       any
	expiresAt time.Time
}

// TTLCache is a bounded in-memory TTL cache to protect Podman 512m memory budget.
type TTLCache struct {
	mu      sync.RWMutex
	maxSize int
	items   map[string]cacheEntry
}

func NewTTLCache(maxSize int) *TTLCache {
	if maxSize <= 0 {
		maxSize = 512
	}
	return &TTLCache{
		maxSize: maxSize,
		items:   make(map[string]cacheEntry, 64),
	}
}

func (c *TTLCache) Get(key string) (any, bool) {
	c.mu.RLock()
	e, ok := c.items[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if time.Now().After(e.expiresAt) {
		c.mu.Lock()
		delete(c.items, key)
		c.mu.Unlock()
		return nil, false
	}
	return e.val, true
}

func (c *TTLCache) Set(key string, val any, ttl time.Duration) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.items) >= c.maxSize {
		// Evict expired first; if still full, drop oldest half.
		for k, v := range c.items {
			if now.After(v.expiresAt) {
				delete(c.items, k)
			}
		}
		if len(c.items) >= c.maxSize {
			removed := 0
			target := c.maxSize / 3
			for k := range c.items {
				delete(c.items, k)
				removed++
				if removed >= target {
					break
				}
			}
		}
	}
	c.items[key] = cacheEntry{val: val, expiresAt: now.Add(ttl)}
}

func (c *TTLCache) DeletePrefix(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.items {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(c.items, k)
		}
	}
}

// IsValidImage verifies magic bytes and minimum length (>200B) to prevent caching corrupt/empty CDN responses.
func IsValidImage(buf []byte) (bool, string) {
	if len(buf) < 200 {
		return false, ""
	}
	switch {
	case len(buf) >= 3 && buf[0] == 0xFF && buf[1] == 0xD8 && buf[2] == 0xFF:
		return true, "image/jpeg"
	case len(buf) >= 4 && buf[0] == 0x89 && buf[1] == 0x50 && buf[2] == 0x4E && buf[3] == 0x47:
		return true, "image/png"
	case len(buf) >= 12 && bytes.Equal(buf[0:4], []byte("RIFF")) && bytes.Equal(buf[8:12], []byte("WEBP")):
		return true, "image/webp"
	case len(buf) >= 3 && buf[0] == 0x47 && buf[1] == 0x49 && buf[2] == 0x46:
		return true, "image/gif"
	default:
		return false, ""
	}
}

// PlaceholderCoverSVG returns a clean vector fallback cover when an upstream cover is missing or deleted.
func PlaceholderCoverSVG(sourceLabel, id string) []byte {
	safeSrc := html.EscapeString(sourceLabel)
	safeID := html.EscapeString(id)
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="400">
<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1">
<stop offset="0" stop-color="#262b3a"/><stop offset="1" stop-color="#14161a"/>
</linearGradient></defs>
<rect width="300" height="400" fill="url(#g)"/>
<text x="150" y="196" text-anchor="middle" fill="#6b748c" font-family="sans-serif" font-size="24" font-weight="700">%s</text>
<text x="150" y="228" text-anchor="middle" fill="#4a5165" font-family="sans-serif" font-size="13">#%s</text>
</svg>`, safeSrc, safeID)
	return []byte(svg)
}

// ReadCachedImage reads a cached image from disk only if valid; deletes corrupt/0-byte cache files.
func ReadCachedImage(path string) ([]byte, string, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, "", false
	}
	if ok, ct := IsValidImage(raw); ok {
		return raw, ct, true
	}
	_ = os.Remove(path)
	return nil, "", false
}

// WriteCachedImage writes a validated image atomically to disk.
func WriteCachedImage(path string, data []byte) error {
	if ok, _ := IsValidImage(data); !ok {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
