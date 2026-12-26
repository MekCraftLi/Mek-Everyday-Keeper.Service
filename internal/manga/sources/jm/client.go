package jm

import (
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/clashproxy"
)

const (
	AppVersion          = "1.8.2"
	TokenSecret         = "185Hcomic3PAPP7R"
	TokenSecretFallback = "18comicAPPContent"
	UserAgent           = "Mozilla/5.0 (Linux; Android 10; SM-G975F Build/QP1A.190711.020; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/120.0.0.0 Mobile Safari/537.36"
)

var DefaultHosts = []string{
	"www.cdnutc.me",
	"www.cdnutc.club",
	"www.cdnutc.cc",
	"www.cdngwc.net",
	"www.cdngwc.club",
	"www.cdntwice.org",
	"www.cdnsha.org",
	"www.cdnaspa.cc",
	"www.cdnntr.cc",
}

var DefaultImgHosts = []string{
	"https://cdn-msp.jmapiproxy1.cc",
	"https://cdn-msp3.jmapiproxy1.cc",
	"https://cdn-msp2.jmapiproxy1.cc",
	"https://cdn-msp.jmdanjonproxy.vip",
	"https://cdn-msp2.jmdanjonproxy.vip",
	"https://cdn-msp3.jmdanjonproxy.vip",
	"https://tencent.jmdanjonproxy.xyz",
}

var (
	htmlTagRe = regexp.MustCompile(`<[^>]*>`)
	digitsRe  = regexp.MustCompile(`\D+`)
	jmCodeRe  = regexp.MustCompile(`(?i)^\s*(?:jm[\s_-]*)?(\d+)\s*$`)
)

type persistedConfig struct {
	Host    string `json:"host"`
	ImgHost string `json:"imgHost"`
}

type persistedSession struct {
	Host    string         `json:"host"`
	Cookie  string         `json:"cookie"`
	Profile map[string]any `json:"profile"`
	At      int64          `json:"at"`
}

type albumSnapshot struct {
	Tags       []string
	Likes      int
	Views      int
	TotalPages int
}

// Client implements manga.Source + Category/Search/Account/Social/Line interfaces for JMComic2.
type Client struct {
	dataDir     string
	sessionPath string
	configPath  string
	coverDir    string
	pageDir     string
	proxy       *clashproxy.Selector
	cache       *manga.TTLCache
	httpClient  *http.Client

	mu        sync.RWMutex
	host      string
	imgHost   string
	session   *persistedSession
	imgFails  map[string]int
	coverMiss map[string]time.Time
	albumMeta map[string]albumSnapshot
	coverSem  chan struct{}
}

func New(dataDir string, proxy *clashproxy.Selector) *Client {
	sessDir := filepath.Join(dataDir, "sessions")
	_ = os.MkdirAll(sessDir, 0o700)
	c := &Client{
		dataDir:     dataDir,
		sessionPath: filepath.Join(sessDir, "jm.json"),
		configPath:  filepath.Join(sessDir, "jm_config.json"),
		coverDir:    filepath.Join(dataDir, "cache", "covers", "jm"),
		pageDir:     filepath.Join(dataDir, "cache", "pages", "jm"),
		proxy:       proxy,
		cache:       manga.NewTTLCache(512),
		host:        DefaultHosts[0],
		imgHost:     DefaultImgHosts[0],
		imgFails:    make(map[string]int),
		coverMiss:   make(map[string]time.Time),
		albumMeta:   make(map[string]albumSnapshot),
		coverSem:    make(chan struct{}, 6),
	}
	c.loadDiskState()
	return c
}

func (c *Client) loadDiskState() {
	if raw, err := os.ReadFile(c.configPath); err == nil {
		var cfg persistedConfig
		if json.Unmarshal(raw, &cfg) == nil {
			if cfg.Host != "" {
				c.host = cfg.Host
			}
			if cfg.ImgHost != "" {
				c.imgHost = cfg.ImgHost
			}
		}
	}
	if raw, err := os.ReadFile(c.sessionPath); err == nil {
		var sess persistedSession
		if json.Unmarshal(raw, &sess) == nil && sess.Cookie != "" {
			c.session = &sess
		}
	}
}

func (c *Client) saveConfigLocked() {
	raw, _ := json.MarshalIndent(persistedConfig{Host: c.host, ImgHost: c.imgHost}, "", " ")
	_ = os.WriteFile(c.configPath, raw, 0o600)
}

func (c *Client) saveSessionLocked() {
	if c.session == nil {
		_ = os.Remove(c.sessionPath)
		return
	}
	raw, _ := json.MarshalIndent(c.session, "", " ")
	_ = os.WriteFile(c.sessionPath, raw, 0o600)
}

func (c *Client) ID() string   { return "jm" }
func (c *Client) Name() string { return "JMComic2" }
func (c *Client) Description() string {
	return "禁漫天堂 · 匿名浏览/登录收藏夹/多线路测速"
}

// FavoritesNewestFirst reports that JM favorites pages are ordered newest-first.
func (c *Client) FavoritesNewestFirst() bool { return true }

func (c *Client) Capabilities() manga.SourceCapabilities {
	return manga.SourceCapabilities{
		Discover:      true,
		Categories:    true,
		CategoryCover: false,
		Search:        true,
		Account:       true,
		Folders:       true,
		History:       true,
		Notifications: true,
		Comments:      true,
		Social:        true,
		Lines:         true,
		Download:      true,
		NeedsProxy:    true,
		IsLocal:       false,
	}
}

func (c *Client) SortOptions() []manga.SortOption {
	return []manga.SortOption{
		{Value: "", Label: "默认排序"},
		{Value: "mr", Label: "最新"},
		{Value: "mv", Label: "最多观看"},
		{Value: "mp", Label: "最多图片"},
		{Value: "tf", Label: "最多收藏"},
		{Value: "md", Label: "最近更新"},
	}
}

func (c *Client) Info(_ context.Context) manga.SourceInfo {
	c.mu.RLock()
	loggedIn := c.session != nil && c.session.Cookie != ""
	var label string
	if loggedIn && c.session.Profile != nil {
		label = asString(c.session.Profile["username"])
	}
	host := c.activeHostLocked()
	c.mu.RUnlock()

	return manga.SourceInfo{
		ID:           c.ID(),
		Name:         c.Name(),
		Description:  c.Description(),
		Capabilities: c.Capabilities(),
		SortOptions:  c.SortOptions(),
		LoggedIn:     loggedIn,
		AccountLabel: label,
		ActiveHost:   host,
	}
}

func (c *Client) activeHostLocked() string {
	if c.session != nil && c.session.Host != "" {
		return c.session.Host
	}
	return c.host
}

/* ---------- Crypto & Signing ---------- */

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// DecryptData decrypts JM's AES-256-ECB PKCS7 Base64 response payload.
func DecryptData(b64 string, ts int64) (any, bool) {
	clean := strings.TrimSpace(b64)
	if clean == "" {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(clean)
	if err != nil || len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		return nil, false
	}
	tsStr := strconv.FormatInt(ts, 10)
	for _, secret := range []string{TokenSecret, TokenSecretFallback} {
		key := []byte(md5Hex(tsStr + secret)) // 32 ASCII bytes -> AES-256
		block, err := aes.NewCipher(key)
		if err != nil {
			continue
		}
		out := make([]byte, len(raw))
		for bs := 0; bs < len(raw); bs += aes.BlockSize {
			block.Decrypt(out[bs:bs+aes.BlockSize], raw[bs:bs+aes.BlockSize])
		}
		unpadded, ok := pkcs7Unpad(out, aes.BlockSize)
		if !ok {
			continue
		}
		var parsed any
		if json.Unmarshal(unpadded, &parsed) == nil {
			return parsed, true
		}
	}
	return nil, false
}

func pkcs7Unpad(data []byte, blockSize int) ([]byte, bool) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, false
	}
	pad := int(data[len(data)-1])
	if pad == 0 || pad > blockSize || pad > len(data) {
		return nil, false
	}
	for _, b := range data[len(data)-pad:] {
		if int(b) != pad {
			return nil, false
		}
	}
	return data[:len(data)-pad], true
}

// NeedScramble reports whether pages of album aid are scrambled.
func NeedScramble(aid string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(aid))
	return err == nil && n > 220980
}

// ScrambleNum computes the horizontal strip count for JM page image restoration.
func ScrambleNum(aid, pageStem string) int {
	h := md5Hex(aid + pageStem)
	if len(h) == 0 {
		return 1
	}
	key := int(h[len(h)-1])
	n, _ := strconv.Atoi(strings.TrimSpace(aid))
	if n >= 268850 && n <= 421925 {
		key %= 10
	} else if n >= 421926 {
		key %= 8
	}
	table := [10]int{2, 4, 6, 8, 10, 12, 14, 16, 18, 20}
	return table[key%10]
}

/* ---------- HTTP Transport ---------- */

type rawResp struct {
	Code     int
	Data     any
	ErrorMsg string
	Cookies  []*http.Cookie
}

func (c *Client) callOnce(ctx context.Context, host, method, pathname string, params map[string]string, form map[string]string, timeout time.Duration) (*rawResp, error) {
	ts := time.Now().Unix()
	tsStr := strconv.FormatInt(ts, 10)
	u := &url.URL{Scheme: "https", Host: host, Path: pathname}
	if len(params) > 0 {
		q := u.Query()
		for k, v := range params {
			q.Set(k, v)
		}
		u.RawQuery = q.Encode()
	}

	var bodyReader io.Reader
	if method == http.MethodPost {
		vals := url.Values{}
		for k, v := range form {
			vals.Set(k, v)
		}
		bodyReader = strings.NewReader(vals.Encode())
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), bodyReader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Tokenparam", tsStr+","+AppVersion)
	req.Header.Set("Token", md5Hex(tsStr+TokenSecret))
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "*/*")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	c.mu.RLock()
	if c.session != nil && c.session.Cookie != "" {
		req.Header.Set("Cookie", c.session.Cookie)
	}
	c.mu.RUnlock()

	httpClient := c.httpClient
	if httpClient == nil {
		httpClient = c.proxy.HTTPClient(timeout)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		c.proxy.ReportResult(false)
		return nil, err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		c.proxy.ReportResult(false)
		return nil, err
	}

	var envelope map[string]any
	if err := json.Unmarshal(bodyBytes, &envelope); err != nil {
		return &rawResp{Code: resp.StatusCode, ErrorMsg: "non-json response"}, nil
	}
	c.proxy.ReportResult(true)

	code := asInt(envelope["code"])
	errMsg := asString(envelope["errorMsg"])
	data := envelope["data"]
	if s, ok := data.(string); ok && s != "" {
		if dec, okDec := DecryptData(s, ts); okDec {
			data = dec
		}
	}
	return &rawResp{
		Code:     code,
		Data:     data,
		ErrorMsg: errMsg,
		Cookies:  resp.Cookies(),
	}, nil
}

func (c *Client) apiCall(ctx context.Context, method, pathname string, params, form map[string]string) (*rawResp, error) {
	c.mu.RLock()
	pinned := c.session != nil && c.session.Cookie != ""
	c.mu.RUnlock()

	var lastResp *rawResp
	var lastErr error
	retries := 2
	if pinned {
		retries = 0
	}

	for attempt := 0; attempt <= retries; attempt++ {
		c.mu.RLock()
		host := c.activeHostLocked()
		c.mu.RUnlock()

		r, err := c.callOnce(ctx, host, method, pathname, params, form, 25*time.Second)
		if err == nil && r != nil {
			if r.Code == 200 || r.Code == 0 {
				return r, nil
			}
			if r.Code == 401 || r.Code == 403 {
				if pinned {
					c.mu.Lock()
					c.session = nil
					c.saveSessionLocked()
					c.mu.Unlock()
					return nil, &manga.ErrAuthRequired{Source: "jm", Message: "JMComic 登录状态已失效，请重新登录"}
				}
				return r, nil
			}
			lastResp = r
		} else {
			lastErr = err
		}

		if pinned {
			break
		}
		c.rotateHost()
	}

	if lastResp != nil {
		return lastResp, fmt.Errorf("jm api %s failed (code=%d %s)", pathname, lastResp.Code, lastResp.ErrorMsg)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("jm api %s failed", pathname)
}

func (c *Client) rotateHost() {
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := 0
	for i, h := range DefaultHosts {
		if h == c.host {
			idx = i
			break
		}
	}
	c.host = DefaultHosts[(idx+1)%len(DefaultHosts)]
	c.saveConfigLocked()
}

/* ---------- Normalization Helpers ---------- */

func coverPath(aid string) string {
	return "/api/v1/manga/sources/jm/media/cover/" + url.PathEscape(aid)
}

func (c *Client) normalizeItem(m map[string]any) manga.ComicSummary {
	id := asString(m["id"])
	author := asString(m["author"])
	if author == "" {
		if arr := asStringSlice(m["author"]); len(arr) > 0 {
			author = strings.Join(arr, ", ")
		}
	}
	var catTitle, subCatTitle string
	if catMap, ok := m["category"].(map[string]any); ok {
		catTitle = strings.TrimSpace(asString(catMap["title"]))
	}
	if catTitle == "" {
		catTitle = strings.TrimSpace(asString(m["category_title"]))
	}
	if subMap, ok := m["category_sub"].(map[string]any); ok {
		subCatTitle = strings.TrimSpace(asString(subMap["title"]))
	}

	tags := asStringSlice(m["tags"])
	likes := asInt(m["likes"])
	views := asInt(m["total_views"])
	pages := asInt(m["total_photos"])

	// Enrich from cached album metadata if previously fetched.
	c.mu.RLock()
	snap, hasSnap := c.albumMeta[id]
	c.mu.RUnlock()
	if hasSnap {
		if len(tags) == 0 && len(snap.Tags) > 0 {
			tags = snap.Tags
		}
		if likes == 0 {
			likes = snap.Likes
		}
		if views == 0 {
			views = snap.Views
		}
		if pages == 0 {
			pages = snap.TotalPages
		}
	}

	// Ensure category & sub-category appear as baseline tags when upstream list omits full tags.
	if len(tags) == 0 {
		seen := map[string]bool{}
		for _, t := range []string{catTitle, subCatTitle} {
			if t != "" && !seen[t] {
				seen[t] = true
				tags = append(tags, t)
			}
		}
	}

	return manga.ComicSummary{
		ID:        id,
		SourceID:  "jm",
		Title:     asString(m["name"]),
		Author:    author,
		Category:  catTitle,
		Tags:      tags,
		CoverURL:  coverPath(id),
		Pages:     pages,
		Likes:     likes,
		Views:     views,
		UpdatedAt: asString(m["update_at"]),
		Finished:  true,
	}
}

func (c *Client) normalizeItems(v any) []manga.ComicSummary {
	arr, ok := v.([]any)
	if !ok {
		return []manga.ComicSummary{}
	}
	out := make([]manga.ComicSummary, 0, len(arr))
	for _, raw := range arr {
		if m, ok := raw.(map[string]any); ok {
			item := c.normalizeItem(m)
			if item.ID != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

/* ---------- Core Source Interface ---------- */

func (c *Client) Home(ctx context.Context, page int) (*manga.HomeResponse, error) {
	if page <= 0 {
		page = 1
	}
	c.mu.RLock()
	host := c.activeHostLocked()
	c.mu.RUnlock()

	cacheKey := fmt.Sprintf("jm:home:%s:%d", host, page)
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.HomeResponse), nil
	}

	var (
		blocks    []manga.HomeBlock
		latest    []manga.ComicSummary
		latestErr error
		wg        sync.WaitGroup
	)

	if page == 1 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := c.apiCall(ctx, http.MethodGet, "/promote", map[string]string{"page": "1"}, nil)
			if err != nil || r == nil {
				return
			}
			if arr, ok := r.Data.([]any); ok {
				for idx, raw := range arr {
					bm, ok := raw.(map[string]any)
					if !ok {
						continue
					}
					items := c.normalizeItems(bm["content"])
					if len(items) == 0 {
						continue
					}
					bid := asString(bm["id"])
					if bid == "" {
						bid = fmt.Sprintf("promo_%d", idx)
					}
					blocks = append(blocks, manga.HomeBlock{
						ID:    bid,
						Title: asString(bm["title"]),
						Items: items,
					})
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		r, err := c.apiCall(ctx, http.MethodGet, "/latest", map[string]string{"page": strconv.Itoa(page)}, nil)
		if err != nil {
			latestErr = err
			return
		}
		latest = c.normalizeItems(r.Data)
	}()

	wg.Wait()
	if latestErr != nil && len(blocks) == 0 {
		return nil, latestErr
	}

	res := &manga.HomeResponse{
		SourceID: "jm",
		Page:     page,
		HasMore:  len(latest) >= 20,
		Blocks:   blocks,
		Latest:   latest,
	}
	c.cache.Set(cacheKey, res, 45*time.Second)
	return res, nil
}

func (c *Client) Categories(ctx context.Context) (*manga.CategoriesResponse, error) {
	c.mu.RLock()
	host := c.activeHostLocked()
	c.mu.RUnlock()

	cacheKey := "jm:cats:" + host
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.CategoriesResponse), nil
	}

	r, err := c.apiCall(ctx, http.MethodGet, "/categories", nil, nil)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	rawCats, _ := dm["categories"].([]any)
	cats := make([]manga.CategoryItem, 0, len(rawCats))
	for _, raw := range rawCats {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		var subs []manga.SubCategory
		if rawSubs, ok := cm["sub_categories"].([]any); ok {
			for _, rs := range rawSubs {
				sm, ok := rs.(map[string]any)
				if !ok {
					continue
				}
				subs = append(subs, manga.SubCategory{
					ID:   asString(sm["CID"]),
					Slug: asString(sm["slug"]),
					Name: asString(sm["name"]),
				})
			}
		}
		cats = append(cats, manga.CategoryItem{
			ID:            asString(cm["id"]),
			Slug:          asString(cm["slug"]),
			Name:          asString(cm["name"]),
			SubCategories: subs,
		})
	}
	res := &manga.CategoriesResponse{
		SourceID:    "jm",
		Categories:  cats,
		SortOptions: c.SortOptions(),
	}
	c.cache.Set(cacheKey, res, 120*time.Second)
	return res, nil
}

func (c *Client) Filter(ctx context.Context, category, subCategory, order string, page int) (*manga.ComicListPage, error) {
	if page <= 0 {
		page = 1
	}
	q := strings.TrimSpace(subCategory)
	if q == "" {
		q = strings.TrimSpace(category)
	}
	cacheKey := fmt.Sprintf("jm:filter:%s:%s:%d", q, order, page)
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.ComicListPage), nil
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/categories/filter", map[string]string{
		"c":    q,
		"page": strconv.Itoa(page),
		"o":    order,
	}, nil)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	items := c.normalizeItems(dm["content"])
	total := asInt(dm["total"])
	pages := 1
	if total > 0 {
		pages = (total + 79) / 80
	}
	res := &manga.ComicListPage{
		SourceID: "jm",
		Items:    items,
		Total:    total,
		Page:     page,
		Pages:    pages,
		HasMore:  len(items) >= 20,
	}
	c.cache.Set(cacheKey, res, 60*time.Second)
	return res, nil
}

func (c *Client) Search(ctx context.Context, query, order string, page int) (*manga.ComicListPage, error) {
	if page <= 0 {
		page = 1
	}
	trimmed := strings.TrimSpace(query)
	if m := jmCodeRe.FindStringSubmatch(trimmed); m != nil {
		digits := m[1]
		detail, err := c.Detail(ctx, digits)
		if err == nil && detail != nil {
			id := detail.ID
			if id == "" {
				id = digits
			}
			return &manga.ComicListPage{
				SourceID: "jm",
				Items: []manga.ComicSummary{{
					ID:       id,
					SourceID: "jm",
					Title:    detail.Title,
					Author:   detail.Author,
					Tags:     detail.Tags,
					CoverURL: detail.CoverURL,
					Pages:    detail.TotalPages,
					Likes:    detail.Likes,
					Views:    detail.Views,
					Finished: detail.Finished,
				}},
				Total:   1,
				Page:    1,
				Pages:   1,
				HasMore: false,
			}, nil
		}
		if err != nil && !errors.Is(err, manga.ErrNotFound) {
			return nil, err
		}
	}
	params := map[string]string{
		"search_query": trimmed,
		"page":         strconv.Itoa(page),
	}
	if order != "" {
		params["o"] = order
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/search", params, nil)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	items := c.normalizeItems(dm["content"])
	total := asInt(dm["total"])
	pages := 1
	if total > 0 {
		pages = (total + 79) / 80
	}
	return &manga.ComicListPage{
		SourceID: "jm",
		Items:    items,
		Total:    total,
		Page:     page,
		Pages:    pages,
		HasMore:  len(items) >= 20,
	}, nil
}

func (c *Client) Detail(ctx context.Context, comicID string) (*manga.ComicDetail, error) {
	cacheKey := "jm:detail:" + comicID
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.ComicDetail), nil
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/album", map[string]string{"id": comicID}, nil)
	if err != nil {
		return nil, err
	}
	dm, ok := r.Data.(map[string]any)
	if !ok || asString(dm["id"]) == "" || asString(dm["name"]) == "" {
		return nil, manga.ErrNotFound
	}

	authors := asStringSlice(dm["author"])
	authorJoined := strings.Join(authors, ", ")
	if authorJoined == "" {
		authorJoined = asString(dm["author"])
	}

	var chapters []manga.ChapterItem
	if series, ok := dm["series"].([]any); ok && len(series) > 0 {
		for idx, raw := range series {
			sm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			ord := asInt(sm["sort"])
			if ord == 0 {
				ord = asInt(sm["order"])
			}
			if ord == 0 {
				ord = idx + 1
			}
			name := asString(sm["name"])
			if name == "" {
				name = fmt.Sprintf("第 %d 话", ord)
			}
			chapters = append(chapters, manga.ChapterItem{
				ID:    asString(sm["id"]),
				Name:  name,
				Index: ord,
			})
		}
	}
	if len(chapters) == 0 {
		chapters = []manga.ChapterItem{{
			ID:    asString(dm["id"]),
			Name:  "全一话",
			Index: 1,
		}}
	}

	detail := &manga.ComicDetail{
		ID:          asString(dm["id"]),
		SourceID:    "jm",
		Title:       asString(dm["name"]),
		Author:      authorJoined,
		Authors:     authors,
		Tags:        asStringSlice(dm["tags"]),
		Description: strings.TrimSpace(asString(dm["description"])),
		CoverURL:    coverPath(asString(dm["id"])),
		Views:       asInt(dm["total_views"]),
		Likes:       asInt(dm["likes"]),
		TotalPages:  asInt(dm["total_photos"]),
		Finished:    true,
		IsFavorite:  asBool(dm["is_favorite"]),
		Liked:       asBool(dm["liked"]),
		IsOneshot:   len(chapters) <= 1,
		Chapters:    chapters,
		Related:     c.normalizeItems(dm["related_list"]),
	}
	c.mu.Lock()
	if len(c.albumMeta) > 2000 {
		c.albumMeta = make(map[string]albumSnapshot, 256)
	}
	c.albumMeta[detail.ID] = albumSnapshot{
		Tags:       detail.Tags,
		Likes:      detail.Likes,
		Views:      detail.Views,
		TotalPages: detail.TotalPages,
	}
	c.mu.Unlock()
	c.cache.Set(cacheKey, detail, 90*time.Second)
	return detail, nil
}

func (c *Client) Chapter(ctx context.Context, chapterID string) (*manga.ChapterPages, error) {
	cacheKey := "jm:chapter:" + chapterID
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.ChapterPages), nil
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/chapter", map[string]string{"id": chapterID}, nil)
	if err != nil {
		return nil, err
	}
	dm, ok := r.Data.(map[string]any)
	if !ok {
		return nil, manga.ErrNotFound
	}
	aid := asString(dm["id"])
	if aid == "" {
		aid = chapterID
	}
	names := asStringSlice(dm["images"])
	scramble := NeedScramble(aid)
	images := make([]manga.PageImage, 0, len(names))
	for _, name := range names {
		num := 1
		if scramble {
			stem := strings.TrimSuffix(name, filepath.Ext(name))
			num = ScrambleNum(aid, stem)
		}
		images = append(images, manga.PageImage{
			Name:        name,
			URL:         fmt.Sprintf("/api/v1/manga/sources/jm/media/page/%s/%s", url.PathEscape(aid), url.PathEscape(name)),
			ScrambleNum: num,
		})
	}
	res := &manga.ChapterPages{
		SourceID: "jm",
		ID:       aid,
		Name:     asString(dm["name"]),
		Scramble: scramble,
		Images:   images,
	}
	c.cache.Set(cacheKey, res, 120*time.Second)
	return res, nil
}

/* ---------- Media Proxy & Cache ---------- */

func (c *Client) orderedImgHosts() []string {
	c.mu.RLock()
	cur := c.imgHost
	fails := make(map[string]int, len(c.imgFails))
	for k, v := range c.imgFails {
		fails[k] = v
	}
	c.mu.RUnlock()

	list := make([]string, 0, len(DefaultImgHosts)+1)
	seen := map[string]bool{}
	if cur != "" {
		list = append(list, cur)
		seen[cur] = true
	}
	for _, h := range DefaultImgHosts {
		if !seen[h] {
			list = append(list, h)
			seen[h] = true
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		return fails[list[i]] < fails[list[j]]
	})
	return list
}

func (c *Client) ServeCover(ctx context.Context, comicID string) ([]byte, string, error) {
	aid := digitsRe.ReplaceAllString(comicID, "")
	if aid == "" {
		return manga.PlaceholderCoverSVG("JM", comicID), "image/svg+xml", nil
	}
	cacheFile := filepath.Join(c.coverDir, aid+".jpg")
	if raw, ct, ok := manga.ReadCachedImage(cacheFile); ok {
		return raw, ct, nil
	}

	c.mu.RLock()
	if missedAt, ok := c.coverMiss[aid]; ok && time.Since(missedAt) < 10*time.Minute {
		c.mu.RUnlock()
		return manga.PlaceholderCoverSVG("JM", aid), "image/svg+xml", nil
	}
	c.mu.RUnlock()

	select {
	case c.coverSem <- struct{}{}:
		defer func() { <-c.coverSem }()
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}

	hosts := c.orderedImgHosts()
	if len(hosts) > 2 {
		hosts = hosts[:2]
	}
	paths := []string{
		fmt.Sprintf("/media/albums/%s_3x4.jpg?v=1", aid),
		fmt.Sprintf("/media/albums/%s_3x4.jpg", aid),
		fmt.Sprintf("/media/albums/%s.jpg", aid),
	}
	httpClient := c.proxy.HTTPClient(10 * time.Second)
	for _, h := range hosts {
		for _, p := range paths {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, h+p, nil)
			if err != nil {
				continue
			}
			req.Header.Set("User-Agent", UserAgent)
			req.Header.Set("Accept", "image/*")
			resp, err := httpClient.Do(req)
			if err != nil {
				continue
			}
			buf, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if valid, ct := manga.IsValidImage(buf); valid {
					_ = manga.WriteCachedImage(cacheFile, buf)
					c.mu.Lock()
					delete(c.coverMiss, aid)
					c.mu.Unlock()
					return buf, ct, nil
				}
			}
		}
	}

	c.mu.Lock()
	c.coverMiss[aid] = time.Now()
	c.mu.Unlock()
	return manga.PlaceholderCoverSVG("JM", aid), "image/svg+xml", nil
}

func (c *Client) ServePage(ctx context.Context, chapterID, pageName, _ string) ([]byte, string, error) {
	cid := digitsRe.ReplaceAllString(chapterID, "")
	cleanName := filepath.Base(pageName)
	if cid == "" || cleanName == "" || cleanName == "." || cleanName == ".." {
		return nil, "", manga.ErrNotFound
	}
	cacheFile := filepath.Join(c.pageDir, cid, cleanName)
	if raw, ct, ok := manga.ReadCachedImage(cacheFile); ok {
		return raw, ct, nil
	}

	hosts := c.orderedImgHosts()
	if len(hosts) > 3 {
		hosts = hosts[:3]
	}
	httpClient := c.proxy.HTTPClient(15 * time.Second)
	var lastErr error
	for _, h := range hosts {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/media/photos/%s/%s", h, cid, cleanName), nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Accept", "image/*")
		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			c.recordImgFail(h)
			continue
		}
		buf, _ := io.ReadAll(io.LimitReader(resp.Body, 12*1024*1024))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			if valid, ct := manga.IsValidImage(buf); valid {
				c.recordImgSuccess(h)
				_ = manga.WriteCachedImage(cacheFile, buf)
				return buf, ct, nil
			}
		}
		lastErr = fmt.Errorf("jm img %s HTTP %d", h, resp.StatusCode)
		c.recordImgFail(h)
	}
	if lastErr == nil {
		lastErr = manga.ErrNotFound
	}
	return nil, "", lastErr
}

func (c *Client) recordImgFail(host string) {
	c.mu.Lock()
	c.imgFails[host]++
	c.mu.Unlock()
}

func (c *Client) recordImgSuccess(host string) {
	c.mu.Lock()
	delete(c.imgFails, host)
	if c.imgHost != host {
		c.imgHost = host
		c.saveConfigLocked()
	}
	c.mu.Unlock()
}

/* ---------- Social: Comments / Favorite / Like ---------- */

func (c *Client) Comments(ctx context.Context, comicID string, page int) (*manga.CommentPage, error) {
	if page <= 0 {
		page = 1
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/forum", map[string]string{
		"aid":  comicID,
		"page": strconv.Itoa(page),
	}, nil)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	rawList, _ := dm["list"].([]any)
	items := make([]manga.CommentItem, 0, len(rawList))
	for _, raw := range rawList {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		user := asString(cm["nickname"])
		if user == "" {
			user = asString(cm["username"])
		}
		var lv int
		if expInfo, ok := cm["expinfo"].(map[string]any); ok {
			lv = asInt(expInfo["level"])
		}
		items = append(items, manga.CommentItem{
			ID:      asString(cm["CID"]),
			User:    user,
			Level:   lv,
			Content: stripHTML(asString(cm["content"])),
			Likes:   asInt(cm["likes"]),
			At:      asString(cm["addtime"]),
		})
	}
	total := asInt(dm["total"])
	pages := asInt(dm["pages"])
	if pages <= 0 {
		pages = 1
	}
	return &manga.CommentPage{
		Items: items,
		Total: total,
		Page:  page,
		Pages: pages,
	}, nil
}

func (c *Client) PostComment(ctx context.Context, comicID, content string) (string, error) {
	if !c.isLoggedIn() {
		return "", &manga.ErrAuthRequired{Source: "jm", Message: "发表评论需先登录 JMComic"}
	}
	r, err := c.apiCall(ctx, http.MethodPost, "/comment", nil, map[string]string{
		"aid":     comicID,
		"content": strings.TrimSpace(content),
	})
	if err != nil {
		return "", err
	}
	if dm, ok := r.Data.(map[string]any); ok {
		if msg := asString(dm["msg"]); msg != "" {
			return msg, nil
		}
	}
	return "已发送", nil
}

func (c *Client) ToggleFavorite(ctx context.Context, comicID string) (*manga.SocialActionResult, error) {
	if !c.isLoggedIn() {
		return nil, &manga.ErrAuthRequired{Source: "jm", Message: "收藏作品需先登录 JMComic"}
	}
	r, err := c.apiCall(ctx, http.MethodPost, "/favorite", nil, map[string]string{"aid": comicID})
	if err != nil {
		return nil, err
	}
	c.cache.DeletePrefix("jm:detail:" + comicID)
	msg := ""
	if dm, ok := r.Data.(map[string]any); ok {
		msg = asString(dm["msg"])
	}
	det, _ := c.Detail(ctx, comicID)
	var fav bool
	var likes int
	if det != nil {
		fav = det.IsFavorite
		likes = det.Likes
	}
	return &manga.SocialActionResult{
		IsFavorite: &fav,
		Likes:      &likes,
		Message:    msg,
	}, nil
}

func (c *Client) ToggleLike(ctx context.Context, comicID string) (*manga.SocialActionResult, error) {
	if !c.isLoggedIn() {
		return nil, &manga.ErrAuthRequired{Source: "jm", Message: "点赞作品需先登录 JMComic"}
	}
	r, err := c.apiCall(ctx, http.MethodPost, "/like", nil, map[string]string{"id": comicID})
	if err != nil {
		return nil, err
	}
	c.cache.DeletePrefix("jm:detail:" + comicID)
	msg := ""
	if dm, ok := r.Data.(map[string]any); ok {
		msg = asString(dm["msg"])
	}
	liked := true
	det, _ := c.Detail(ctx, comicID)
	var likes int
	if det != nil {
		likes = det.Likes
	}
	return &manga.SocialActionResult{
		Liked:   &liked,
		Likes:   &likes,
		Message: msg,
	}, nil
}

/* ---------- Account: Login / Logout / Favorites / History / Notices ---------- */

func (c *Client) isLoggedIn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session != nil && c.session.Cookie != ""
}

func (c *Client) Account(_ context.Context) (*manga.AccountStatus, error) {
	c.mu.RLock()
	sess := c.session
	c.mu.RUnlock()
	if sess == nil || sess.Cookie == "" {
		return &manga.AccountStatus{
			SourceID:    "jm",
			LoggedIn:    false,
			AccountHint: "用户名",
		}, nil
	}
	p := sess.Profile
	var prof *manga.AccountProfile
	if p != nil {
		photo := asString(p["photo"])
		avatarURL := ""
		if photo != "" {
			cleanPhoto := strings.SplitN(photo, "?", 2)[0]
			avatarURL = "/api/v1/manga/sources/jm/media/avatar/" + url.PathEscape(cleanPhoto)
		}
		prof = &manga.AccountProfile{
			UID:        asString(p["uid"]),
			Username:   asString(p["username"]),
			Email:      asString(p["email"]),
			Level:      asInt(p["level"]),
			LevelName:  asString(p["level_name"]),
			Coin:       asInt(p["coin"]),
			Exp:        asString(p["exp"]),
			ExpPercent: asFloat(p["expPercent"]),
			Favorites:  asInt(p["album_favorites"]),
			AvatarURL:  avatarURL,
		}
	}
	label := ""
	if prof != nil {
		label = prof.Username
	}
	return &manga.AccountStatus{
		SourceID:     "jm",
		LoggedIn:     true,
		AccountHint:  "用户名",
		AccountLabel: label,
		Profile:      prof,
	}, nil
}

func (c *Client) Login(ctx context.Context, username, password string) (*manga.AccountStatus, error) {
	c.mu.RLock()
	host := c.host
	c.mu.RUnlock()

	r, err := c.callOnce(ctx, host, http.MethodPost, "/login", nil, map[string]string{
		"username": strings.TrimSpace(username),
		"password": password,
	}, 30*time.Second)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	if r.Code != 200 || dm == nil || asString(dm["uid"]) == "" {
		msg := r.ErrorMsg
		if msg == "" && dm != nil {
			msg = asString(dm["msg"])
		}
		if msg == "" {
			msg = "用户名或密码错误"
		}
		return nil, &manga.ErrAuthRequired{Source: "jm", Message: msg}
	}

	var jar []string
	for _, ck := range r.Cookies {
		if ck.MaxAge < 0 || strings.EqualFold(ck.Value, "deleted") {
			continue
		}
		switch ck.Name {
		case "AVS", "ipm5", "theme":
			jar = append(jar, ck.Name+"="+ck.Value)
		}
	}
	if len(jar) == 0 {
		return nil, fmt.Errorf("jm login succeeded but no session cookies returned")
	}

	c.mu.Lock()
	c.session = &persistedSession{
		Host:    host,
		Cookie:  strings.Join(jar, "; "),
		Profile: dm,
		At:      time.Now().UnixMilli(),
	}
	c.saveSessionLocked()
	c.mu.Unlock()
	c.cache.DeletePrefix("jm:")
	return c.Account(ctx)
}

func (c *Client) Logout(_ context.Context) error {
	c.mu.Lock()
	c.session = nil
	c.saveSessionLocked()
	c.mu.Unlock()
	c.cache.DeletePrefix("jm:")
	return nil
}

func (c *Client) Favorites(ctx context.Context, page int, folder string) (*manga.FavoritesPage, error) {
	if !c.isLoggedIn() {
		return nil, &manga.ErrAuthRequired{Source: "jm", Message: "请先登录 JMComic 以查看收藏"}
	}
	if page <= 0 {
		page = 1
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/favorite", map[string]string{
		"page":      strconv.Itoa(page),
		"folder_id": folder,
	}, nil)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	items := c.normalizeItems(dm["list"])
	total := asInt(dm["total"])
	pages := 1
	if total > 0 {
		pages = (total + 19) / 20
	}
	var folders []manga.FavoriteFolder
	if rawFolders, ok := dm["folder_list"].([]any); ok {
		for _, rf := range rawFolders {
			fm, ok := rf.(map[string]any)
			if !ok {
				continue
			}
			folders = append(folders, manga.FavoriteFolder{
				ID:   asString(fm["FID"]),
				Name: asString(fm["name"]),
			})
		}
	}
	return &manga.FavoritesPage{
		SourceID: "jm",
		Items:    items,
		Folders:  folders,
		Total:    total,
		Page:     page,
		Pages:    pages,
		HasMore:  len(items) >= 20,
	}, nil
}

func (c *Client) History(ctx context.Context, page int) (*manga.ComicListPage, error) {
	if !c.isLoggedIn() {
		return nil, &manga.ErrAuthRequired{Source: "jm", Message: "请先登录 JMComic 以查看浏览历史"}
	}
	if page <= 0 {
		page = 1
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/watch_list", map[string]string{
		"page": strconv.Itoa(page),
	}, nil)
	if err != nil {
		return nil, err
	}
	dm, _ := r.Data.(map[string]any)
	items := c.normalizeItems(dm["list"])
	total := asInt(dm["total"])
	pages := 1
	if total > 0 {
		pages = (total + 19) / 20
	}
	return &manga.ComicListPage{
		SourceID: "jm",
		Items:    items,
		Total:    total,
		Page:     page,
		Pages:    pages,
		HasMore:  len(items) >= 20,
	}, nil
}

func (c *Client) Notifications(ctx context.Context, page int) ([]manga.NotificationItem, error) {
	if !c.isLoggedIn() {
		return nil, &manga.ErrAuthRequired{Source: "jm", Message: "请先登录 JMComic 以查看通知"}
	}
	if page <= 0 {
		page = 1
	}
	r, err := c.apiCall(ctx, http.MethodGet, "/notifications", map[string]string{
		"page": strconv.Itoa(page),
	}, nil)
	if err != nil {
		return nil, err
	}
	var rawList []any
	if arr, ok := r.Data.([]any); ok {
		rawList = arr
	} else if dm, ok := r.Data.(map[string]any); ok {
		rawList, _ = dm["list"].([]any)
	}
	out := make([]manga.NotificationItem, 0, len(rawList))
	for i, raw := range rawList {
		nm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		title := asString(nm["title"])
		content := stripHTML(asString(nm["content"]))
		if content == "" {
			content = stripHTML(asString(nm["message"]))
		}
		if title == "" {
			title = content
			content = ""
		}
		out = append(out, manga.NotificationItem{
			ID:      fmt.Sprintf("%d", i+1),
			Title:   title,
			Content: content,
			At:      asString(nm["addtime"]),
		})
	}
	return out, nil
}

func (c *Client) ServeAvatar(ctx context.Context, file string) ([]byte, string, error) {
	clean := filepath.Base(file)
	if clean == "" || clean == "." || clean == ".." {
		return nil, "", manga.ErrNotFound
	}
	hosts := c.orderedImgHosts()
	if len(hosts) > 3 {
		hosts = hosts[:3]
	}
	httpClient := c.proxy.HTTPClient(10 * time.Second)
	for _, h := range hosts {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, h+"/media/users/"+url.PathEscape(clean), nil)
		if err != nil {
			continue
		}
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Accept", "image/*")
		resp, err := httpClient.Do(req)
		if err != nil {
			continue
		}
		buf, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			if valid, ct := manga.IsValidImage(buf); valid {
				return buf, ct, nil
			}
		}
	}
	return nil, "", manga.ErrNotFound
}

/* ---------- Line Benchmarking ---------- */

func (c *Client) ProbeLines(ctx context.Context) (*manga.LinesStatus, error) {
	results := make([]manga.LineProbeResult, len(DefaultHosts))
	httpClient := c.proxy.HTTPClient(6 * time.Second)
	var wg sync.WaitGroup
	for i, h := range DefaultHosts {
		wg.Add(1)
		go func(idx int, host string) {
			defer wg.Done()
			t0 := time.Now()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+"/setting?v="+AppVersion, nil)
			if err != nil {
				results[idx] = manga.LineProbeResult{Host: host, OK: false}
				return
			}
			req.Header.Set("User-Agent", UserAgent)
			resp, err := httpClient.Do(req)
			if err != nil {
				results[idx] = manga.LineProbeResult{Host: host, OK: false}
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 256*1024))
			resp.Body.Close()
			ms := int(time.Since(t0).Milliseconds())
			results[idx] = manga.LineProbeResult{
				Host: host,
				Ms:   ms,
				OK:   resp.StatusCode >= 200 && resp.StatusCode < 400,
			}
		}(i, h)
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		if results[i].OK != results[j].OK {
			return results[i].OK
		}
		return results[i].Ms < results[j].Ms
	})

	c.mu.RLock()
	cur := c.activeHostLocked()
	pinned := c.session != nil && c.session.Cookie != ""
	c.mu.RUnlock()

	return &manga.LinesStatus{
		SourceID: "jm",
		Current:  cur,
		Pinned:   pinned,
		Hosts:    results,
	}, nil
}

func (c *Client) SetHost(_ context.Context, host string) (*manga.LinesStatus, error) {
	host = strings.TrimSpace(host)
	valid := false
	for _, h := range DefaultHosts {
		if h == host {
			valid = true
			break
		}
	}
	if !valid {
		return nil, fmt.Errorf("unknown JM host: %s", host)
	}
	c.mu.Lock()
	c.host = host
	c.saveConfigLocked()
	cur := c.activeHostLocked()
	pinned := c.session != nil && c.session.Cookie != ""
	c.mu.Unlock()
	c.cache.DeletePrefix("jm:")

	return &manga.LinesStatus{
		SourceID: "jm",
		Current:  cur,
		Pinned:   pinned,
	}, nil
}

/* ---------- Generic Helpers ---------- */

func stripHTML(s string) string {
	s = htmlTagRe.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	return strings.TrimSpace(strings.ReplaceAll(s, "\u00a0", " "))
}

func asString(v any) string        { return conv.AsString(v) }
func asInt(v any) int              { return conv.AsInt(v) }
func asFloat(v any) float64        { return conv.AsFloat(v) }
func asBool(v any) bool            { return conv.AsBool(v) }
func asStringSlice(v any) []string { return conv.AsStringSlice(v) }
