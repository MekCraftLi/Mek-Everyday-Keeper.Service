package pica

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga/clashproxy"
)

const (
	APIKey       = "C69BAF41DA5ABD1FFEDC6D2FEA56B"
	AppVersion   = "2.2.1.3.3.4"
	BuildVersion = "44"
	BaseURL      = "https://picaapi.picacomic.com/"
	HMACKey      = `~d}$Q7$eIni=V)9\RK/P.RM4;9[7|@/CA}b~OW!3?EV` + "`" + `:<>M7pddUBL5n|0/*Cn`
)

// allowedImgHostRe gates which upstream hosts the media proxy will fetch. PicACG has
// rotated its image CDN several times (picacomic.com, diwodiwo/bidobido, wikawika and
// pica-web.* mirrors), so allow every observed family instead of poisoning covers.
var allowedImgHostRe = regexp.MustCompile(`(?i)(^|\.)picacomic\.com$|(^|\.)diwodiwo\.xyz$|(^|\.)bidobido\.xyz$|(^|\.)wikawika\.xyz$|(^|\.)pica-web\.[a-z0-9.-]+$`)

type persistedSession struct {
	Token   string         `json:"token"`
	Email   string         `json:"email"`
	Profile map[string]any `json:"profile"`
	At      int64          `json:"at"`
}

// Client implements manga.Source + Category/ExtendedFilter/Search/Keyword/Leaderboard/Random/Account/Social for PicACG.
type Client struct {
	dataDir     string
	sessionPath string
	imgCacheDir string
	proxy       *clashproxy.Selector
	cache       *manga.TTLCache
	imgGate     chan struct{}

	// baseURL and httpClient are test seams; production leaves them empty/nil so requests go
	// to BaseURL through the Clash proxy transport.
	baseURL    string
	httpClient *http.Client

	mu      sync.RWMutex
	session *persistedSession

	// retry429Wait is how long a single 429 retry backs off. PicACG used to be paced
	// proactively; now only an actual 429 slows a call down.
	retry429Wait time.Duration

	// imgRetryDelays is the retry schedule for ServePage. Nil means the production
	// default; tests shorten it to keep failure scenarios fast.
	imgRetryDelays []time.Duration

	// allowAnyImgHost is a test seam: when true ServePage skips the CDN hostname
	// allowlist so httptest loopback servers can exercise it.
	allowAnyImgHost bool
}

func New(dataDir string, proxy *clashproxy.Selector) *Client {
	sessDir := filepath.Join(dataDir, "sessions")
	_ = os.MkdirAll(sessDir, 0o700)
	c := &Client{
		dataDir:      dataDir,
		sessionPath:  filepath.Join(sessDir, "pica.json"),
		imgCacheDir:  filepath.Join(dataDir, "cache", "pages", "pica"),
		proxy:        proxy,
		cache:        manga.NewTTLCache(1024),
		imgGate:      make(chan struct{}, 6),
		retry429Wait: 5 * time.Second,
	}
	c.loadSession()
	return c
}

func (c *Client) loadSession() {
	raw, err := os.ReadFile(c.sessionPath)
	if err != nil {
		return
	}
	var s persistedSession
	if json.Unmarshal(raw, &s) == nil && s.Token != "" {
		c.session = &s
	}
}

func (c *Client) saveSessionLocked() {
	if c.session == nil {
		_ = os.Remove(c.sessionPath)
		return
	}
	raw, _ := json.MarshalIndent(c.session, "", " ")
	_ = os.WriteFile(c.sessionPath, raw, 0o600)
}

func (c *Client) ID() string   { return "pica" }
func (c *Client) Name() string { return "PicACG" }
func (c *Client) Description() string {
	return "哔咔漫画 · 分类图墙/高密度短篇/大收藏"
}

// FavoritesNewestFirst reports that PicACG favorites pages (requested with s=dd) are
// ordered newest-first.
func (c *Client) FavoritesNewestFirst() bool { return true }

func (c *Client) Capabilities() manga.SourceCapabilities {
	return manga.SourceCapabilities{
		Discover:      true,
		Categories:    true,
		CategoryCover: true,
		Search:        true,
		Keywords:      true,
		Leaderboard:   true,
		Random:        true,
		TagFilter:     true,
		Account:       true,
		Folders:       false,
		History:       false,
		Notifications: false,
		Comments:      true,
		Social:        true,
		Lines:         false,
		Download:      true,
		NeedsProxy:    true,
		IsLocal:       false,
	}
}

func (c *Client) SortOptions() []manga.SortOption {
	return []manga.SortOption{
		{Value: "dd", Label: "新到旧"},
		{Value: "da", Label: "旧到新"},
		{Value: "ld", Label: "最多爱心"},
		{Value: "vd", Label: "最多观看"},
	}
}

func (c *Client) Info(_ context.Context) manga.SourceInfo {
	c.mu.RLock()
	loggedIn := c.session != nil && c.session.Token != ""
	var label string
	if loggedIn {
		if c.session.Profile != nil {
			label = asString(c.session.Profile["name"])
		}
		if label == "" {
			label = c.session.Email
		}
	}
	c.mu.RUnlock()
	return manga.SourceInfo{
		ID:           c.ID(),
		Name:         c.Name(),
		Description:  c.Description(),
		Capabilities: c.Capabilities(),
		SortOptions:  c.SortOptions(),
		LoggedIn:     loggedIn,
		AccountLabel: label,
		ActiveHost:   "picaapi.picacomic.com",
	}
}

/* ---------- Signing & HTTP ---------- */

// Sign computes PicACG's HMAC-SHA256 request signature.
func Sign(pathAndQuery, method, ts, nonce string) string {
	raw := strings.ToLower(pathAndQuery + ts + nonce + method + APIKey)
	mac := hmac.New(sha256.New, []byte(HMACKey))
	mac.Write([]byte(raw))
	return hex.EncodeToString(mac.Sum(nil))
}

func randomNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (c *Client) call(ctx context.Context, method, pathAndQuery string, body any, retry429 bool) (int, map[string]any, error) {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	nonce := randomNonce()
	sig := Sign(pathAndQuery, method, ts, nonce)

	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	endpoint := c.baseURL
	if endpoint == "" {
		endpoint = BaseURL
	}
	if !strings.HasSuffix(endpoint, "/") {
		endpoint += "/"
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint+pathAndQuery, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("accept", "application/vnd.picacomic.com.v1+json")
	req.Header.Set("api-key", APIKey)
	req.Header.Set("app-version", AppVersion)
	req.Header.Set("app-build-version", BuildVersion)
	req.Header.Set("app-platform", "android")
	req.Header.Set("app-channel", "1")
	req.Header.Set("app-uuid", "defaultUuid")
	req.Header.Set("image-quality", "2")
	req.Header.Set("time", ts)
	req.Header.Set("nonce", nonce)
	req.Header.Set("signature", sig)
	req.Header.Set("user-agent", "okhttp/3.8.1")
	if body != nil {
		// PicACG requires charset=UTF-8 on POST JSON bodies; omitting it triggers 429 (error 1023).
		req.Header.Set("content-type", "application/json; charset=UTF-8")
	}

	c.mu.RLock()
	if c.session != nil && c.session.Token != "" {
		req.Header.Set("authorization", c.session.Token)
	}
	c.mu.RUnlock()

	httpClient := c.httpClient
	if httpClient == nil {
		httpClient = c.proxy.HTTPClient(25 * time.Second)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if c.proxy != nil {
			c.proxy.ReportResult(false)
		}
		return 0, nil, err
	}
	defer resp.Body.Close()

	rawBytes, err := io.ReadAll(io.LimitReader(resp.Body, 8*1024*1024))
	if err != nil {
		if c.proxy != nil {
			c.proxy.ReportResult(false)
		}
		return 0, nil, err
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		wait := c.retry429Wait
		if wait <= 0 {
			wait = 5 * time.Second
		}
		if retry429 {
			log.Printf("[pica] HTTP 429 rate limited on %s %s; waiting %s before retry", method, pathAndQuery, wait)
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return 429, nil, ctx.Err()
			case <-timer.C:
			}
			return c.call(ctx, method, pathAndQuery, body, false)
		}
		log.Printf("[pica] HTTP 429 rate limited on %s %s; retry after %s also rate limited", method, pathAndQuery, wait)
		return 429, nil, fmt.Errorf("PicACG 触发频率限制 (HTTP 429)，已等待 %s 重试仍受限，请稍后再试", wait)
	}

	if c.proxy != nil {
		c.proxy.ReportResult(true)
	}
	var js map[string]any
	_ = json.Unmarshal(rawBytes, &js)

	if resp.StatusCode == http.StatusUnauthorized {
		c.mu.Lock()
		c.session = nil
		c.saveSessionLocked()
		c.mu.Unlock()
		return 401, js, &manga.ErrAuthRequired{Source: "pica", Message: "PicACG 登录凭据已失效，请重新登录"}
	}
	return resp.StatusCode, js, nil
}

func (c *Client) ensureLoggedIn() error {
	c.mu.RLock()
	ok := c.session != nil && c.session.Token != ""
	c.mu.RUnlock()
	if !ok {
		return &manga.ErrAuthRequired{Source: "pica", Message: "PicACG 需要先登录才能浏览"}
	}
	return nil
}

/* ---------- Normalization ---------- */

func staticURL(media map[string]any) string {
	if media == nil {
		return ""
	}
	fs := strings.TrimRight(asString(media["fileServer"]), "/")
	p := strings.TrimLeft(asString(media["path"]), "/")
	if fs == "" || p == "" {
		return ""
	}
	// Avoid double /static (e.g. https://diwodiwo.xyz/static + every-see.jpg).
	if strings.HasSuffix(strings.ToLower(fs), "/static") {
		return fs + "/" + p
	}
	return fs + "/static/" + p
}

func proxyImgURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	return "/api/v1/manga/sources/pica/media/proxy?u=" + url.QueryEscape(rawURL)
}

func normalizeComic(d map[string]any) manga.ComicSummary {
	thumb, _ := d["thumb"].(map[string]any)
	tags := asStringSlice(d["categories"])
	cat := ""
	if len(tags) > 0 {
		cat = tags[0]
	}
	likes := asInt(d["likesCount"])
	if likes == 0 {
		likes = asInt(d["totalLikes"])
	}
	return manga.ComicSummary{
		ID:       asString(d["_id"]),
		SourceID: "pica",
		Title:    asString(d["title"]),
		Author:   asString(d["author"]),
		Category: cat,
		Tags:     tags,
		CoverURL: proxyImgURL(staticURL(thumb)),
		Pages:    asInt(d["pagesCount"]),
		Episodes: asInt(d["epsCount"]),
		Likes:    likes,
		Views:    asInt(d["totalViews"]),
		Finished: asBool(d["finished"]),
	}
}

func normalizeList(js map[string]any) *manga.ComicListPage {
	data, _ := js["data"].(map[string]any)
	comics, _ := data["comics"].(map[string]any)
	docs, _ := comics["docs"].([]any)
	items := make([]manga.ComicSummary, 0, len(docs))
	for _, raw := range docs {
		if m, ok := raw.(map[string]any); ok {
			items = append(items, normalizeComic(m))
		}
	}
	page := asInt(comics["page"])
	if page <= 0 {
		page = 1
	}
	pages := asInt(comics["pages"])
	if pages <= 0 {
		pages = 1
	}
	return &manga.ComicListPage{
		SourceID: "pica",
		Items:    items,
		Total:    asInt(comics["total"]),
		Page:     page,
		Pages:    pages,
		HasMore:  page < pages,
	}
}

/* ---------- Core Source Methods ---------- */

func (c *Client) Home(ctx context.Context, page int) (*manga.HomeResponse, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if page <= 0 {
		page = 1
	}
	cacheKey := fmt.Sprintf("pica:home:%d", page)
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.HomeResponse), nil
	}

	status, js, err := c.call(ctx, http.MethodGet, fmt.Sprintf("comics?page=%d&s=dd", page), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica latest HTTP %d", status)
	}
	latestPage := normalizeList(js)

	var blocks []manga.HomeBlock
	if page == 1 {
		for _, spec := range []struct {
			id, title string
		}{
			{id: "hot", title: "大家都在看"},
			{id: "pick", title: "大濕推薦"},
		} {
			fl, err := c.Filter(ctx, spec.title, "", "", 1)
			if err == nil && len(fl.Items) > 0 {
				items := fl.Items
				if len(items) > 12 {
					items = items[:12]
				}
				blocks = append(blocks, manga.HomeBlock{
					ID:    spec.id,
					Title: spec.title,
					Items: items,
				})
			}
		}
	}

	res := &manga.HomeResponse{
		SourceID: "pica",
		Page:     latestPage.Page,
		HasMore:  latestPage.HasMore,
		Blocks:   blocks,
		Latest:   latestPage.Items,
	}
	c.cache.Set(cacheKey, res, 60*time.Second)
	return res, nil
}

func (c *Client) Categories(ctx context.Context) (*manga.CategoriesResponse, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if hit, ok := c.cache.Get("pica:cats"); ok {
		return hit.(*manga.CategoriesResponse), nil
	}
	status, js, err := c.call(ctx, http.MethodGet, "categories", nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica categories HTTP %d", status)
	}
	data, _ := js["data"].(map[string]any)
	rawCats, _ := data["categories"].([]any)
	cats := make([]manga.CategoryItem, 0, len(rawCats))
	for _, raw := range rawCats {
		cm, ok := raw.(map[string]any)
		if !ok || asBool(cm["isWeb"]) {
			continue
		}
		title := asString(cm["title"])
		if title == "" {
			continue
		}
		thumb, _ := cm["thumb"].(map[string]any)
		cats = append(cats, manga.CategoryItem{
			ID:       title,
			Slug:     title,
			Name:     title,
			CoverURL: proxyImgURL(staticURL(thumb)),
		})
	}
	res := &manga.CategoriesResponse{
		SourceID:    "pica",
		Categories:  cats,
		SortOptions: c.SortOptions(),
	}
	c.cache.Set("pica:cats", res, 5*time.Minute)
	return res, nil
}

func buildListPath(params manga.FilterParams) string {
	page := params.Page
	if page <= 0 {
		page = 1
	}
	qs := []string{fmt.Sprintf("page=%d", page)}
	add := func(k, v string) {
		v = strings.TrimSpace(v)
		if v != "" {
			qs = append(qs, k+"="+url.QueryEscape(v))
		}
	}
	add("c", params.Category)
	add("t", params.Tag)
	add("a", params.Author)
	add("f", params.Uploader)
	add("ct", params.CT)
	add("ca", params.CA)
	switch strings.TrimSpace(params.Order) {
	case "dd", "da", "ld", "vd":
		qs = append(qs, "s="+strings.TrimSpace(params.Order))
	default:
		// If listing latest without category/tag/author, default to dd.
		if strings.TrimSpace(params.Category) == "" && strings.TrimSpace(params.Tag) == "" && strings.TrimSpace(params.Author) == "" && strings.TrimSpace(params.Uploader) == "" {
			qs = append(qs, "s=dd")
		}
	}
	return "comics?" + strings.Join(qs, "&")
}

func (c *Client) FilterExtended(ctx context.Context, params manga.FilterParams) (*manga.ComicListPage, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if params.Page <= 0 {
		params.Page = 1
	}
	pathQ := buildListPath(params)
	cacheKey := "pica:list:" + pathQ
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.ComicListPage), nil
	}
	status, js, err := c.call(ctx, http.MethodGet, pathQ, nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica list HTTP %d", status)
	}
	res := normalizeList(js)
	c.cache.Set(cacheKey, res, 60*time.Second)
	return res, nil
}

func (c *Client) Filter(ctx context.Context, category, _, order string, page int) (*manga.ComicListPage, error) {
	return c.FilterExtended(ctx, manga.FilterParams{
		Category: category,
		Order:    order,
		Page:     page,
	})
}

func (c *Client) Keywords(ctx context.Context) ([]string, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if hit, ok := c.cache.Get("pica:keywords"); ok {
		return hit.([]string), nil
	}
	status, js, err := c.call(ctx, http.MethodGet, "keywords", nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica keywords HTTP %d", status)
	}
	data, _ := js["data"].(map[string]any)
	kws := asStringSlice(data["keywords"])
	c.cache.Set("pica:keywords", kws, 10*time.Minute)
	return kws, nil
}

func (c *Client) Leaderboard(ctx context.Context, period string) (*manga.LeaderboardResponse, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	tt := strings.ToUpper(strings.TrimSpace(period))
	if tt != "H24" && tt != "D7" && tt != "D30" {
		tt = "H24"
	}
	cacheKey := "pica:lb:" + tt
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.LeaderboardResponse), nil
	}
	status, js, err := c.call(ctx, http.MethodGet, fmt.Sprintf("comics/leaderboard?tt=%s&ct=VC", tt), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica leaderboard HTTP %d", status)
	}
	data, _ := js["data"].(map[string]any)
	rawComics, _ := data["comics"].([]any)
	items := make([]manga.ComicSummary, 0, len(rawComics))
	for i, raw := range rawComics {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		item := normalizeComic(cm)
		item.Rank = i + 1
		cnt := asInt(cm["leaderboardCount"])
		if cnt == 0 {
			cnt = asInt(cm["count"])
		}
		item.LeaderboardCount = cnt
		items = append(items, item)
	}
	res := &manga.LeaderboardResponse{
		SourceID: "pica",
		Period:   tt,
		Items:    items,
	}
	c.cache.Set(cacheKey, res, 2*time.Minute)
	return res, nil
}

func (c *Client) Random(ctx context.Context) (*manga.ComicListPage, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	status, js, err := c.call(ctx, http.MethodGet, "comics/random", nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica random HTTP %d", status)
	}
	data, _ := js["data"].(map[string]any)
	rawComics, _ := data["comics"].([]any)
	items := make([]manga.ComicSummary, 0, len(rawComics))
	for _, raw := range rawComics {
		if cm, ok := raw.(map[string]any); ok {
			items = append(items, normalizeComic(cm))
		}
	}
	return &manga.ComicListPage{
		SourceID: "pica",
		Items:    items,
		Total:    len(items),
		Page:     1,
		Pages:    1,
		HasMore:  false,
	}, nil
}

func (c *Client) Search(ctx context.Context, query, order string, page int) (*manga.ComicListPage, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if page <= 0 {
		page = 1
	}
	body := map[string]any{"keyword": strings.TrimSpace(query)}
	switch order {
	case "dd", "da", "ld", "vd":
		body["sort"] = order
	}
	status, js, err := c.call(ctx, http.MethodPost, fmt.Sprintf("comics/advanced-search?page=%d", page), body, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica search HTTP %d", status)
	}
	return normalizeList(js), nil
}

func (c *Client) Detail(ctx context.Context, comicID string) (*manga.ComicDetail, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	cacheKey := "pica:detail:" + comicID
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.ComicDetail), nil
	}
	status, js, err := c.call(ctx, http.MethodGet, "comics/"+url.PathEscape(comicID), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica album HTTP %d", status)
	}
	data, _ := js["data"].(map[string]any)
	cm, _ := data["comic"].(map[string]any)
	if cm == nil || asString(cm["_id"]) == "" {
		return nil, manga.ErrNotFound
	}

	var chapters []manga.ChapterItem
	for epPage := 1; epPage <= 25; epPage++ {
		st, ejs, err := c.call(ctx, http.MethodGet, fmt.Sprintf("comics/%s/eps?page=%d", url.PathEscape(comicID), epPage), nil, true)
		if err != nil || st != http.StatusOK {
			break
		}
		ed, _ := ejs["data"].(map[string]any)
		eps, _ := ed["eps"].(map[string]any)
		docs, _ := eps["docs"].([]any)
		for _, raw := range docs {
			em, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			ord := asInt(em["order"])
			title := asString(em["title"])
			if title == "" {
				title = fmt.Sprintf("第 %d 话", ord)
			}
			chapters = append(chapters, manga.ChapterItem{
				ID:    asString(em["_id"]),
				Name:  title,
				Index: ord,
			})
		}
		totalPages := asInt(eps["pages"])
		if totalPages <= 0 || epPage >= totalPages {
			break
		}
	}

	thumb, _ := cm["thumb"].(map[string]any)
	author := asString(cm["author"])
	var authors []string
	if author != "" {
		authors = []string{author}
	}
	tags := mergeUniqueStrings(asStringSlice(cm["categories"]), asStringSlice(cm["tags"]))
	detail := &manga.ComicDetail{
		ID:          asString(cm["_id"]),
		SourceID:    "pica",
		Title:       asString(cm["title"]),
		Author:      author,
		Authors:     authors,
		Tags:        tags,
		Description: strings.TrimSpace(asString(cm["description"])),
		CoverURL:    proxyImgURL(staticURL(thumb)),
		Views:       asInt(cm["totalViews"]),
		Likes:       asInt(cm["likesCount"]),
		TotalPages:  asInt(cm["pagesCount"]),
		Finished:    asBool(cm["finished"]),
		IsFavorite:  asBool(cm["isFavourite"]),
		Liked:       asBool(cm["isLiked"]) || asBool(cm["liked"]),
		IsOneshot:   len(chapters) <= 1,
		Chapters:    chapters,
	}
	c.cache.Set(cacheKey, detail, 120*time.Second)
	return detail, nil
}

func (c *Client) Chapter(ctx context.Context, chapterID string) (*manga.ChapterPages, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	cacheKey := "pica:chapter:" + chapterID
	if hit, ok := c.cache.Get(cacheKey); ok {
		return hit.(*manga.ChapterPages), nil
	}
	var images []manga.PageImage
	for page := 1; page <= 50; page++ {
		st, js, err := c.call(ctx, http.MethodGet, fmt.Sprintf("eps/%s/pages?page=%d", url.PathEscape(chapterID), page), nil, true)
		if err != nil {
			return nil, err
		}
		if st != http.StatusOK {
			break
		}
		data, _ := js["data"].(map[string]any)
		pgs, _ := data["pages"].(map[string]any)
		docs, _ := pgs["docs"].([]any)
		for idx, raw := range docs {
			pm, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			media, _ := pm["media"].(map[string]any)
			rawU := staticURL(media)
			if rawU == "" {
				continue
			}
			name := asString(media["originalName"])
			if name == "" {
				name = fmt.Sprintf("%04d.jpg", len(images)+idx+1)
			}
			images = append(images, manga.PageImage{
				Name:        name,
				URL:         proxyImgURL(rawU),
				ScrambleNum: 1,
				RawURL:      rawU,
			})
		}
		totalPages := asInt(pgs["pages"])
		if totalPages <= 0 || page >= totalPages {
			break
		}
	}
	if len(images) == 0 {
		return nil, manga.ErrNotFound
	}
	res := &manga.ChapterPages{
		SourceID: "pica",
		ID:       chapterID,
		Scramble: false,
		Images:   images,
	}
	c.cache.Set(cacheKey, res, 5*time.Minute)
	return res, nil
}

/* ---------- Media Proxy & Cache ---------- */

func (c *Client) ServeCover(_ context.Context, comicID string) ([]byte, string, error) {
	return manga.PlaceholderCoverSVG("PICA", comicID), "image/svg+xml", nil
}

func (c *Client) ServePage(ctx context.Context, _, _, rawURL string) ([]byte, string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || (!c.allowAnyImgHost && !allowedImgHostRe.MatchString(u.Hostname())) {
		return nil, "", fmt.Errorf("invalid pica media url")
	}
	h := sha256.Sum256([]byte(rawURL))
	hashKey := hex.EncodeToString(h[:16])
	ext := strings.ToLower(filepath.Ext(u.Path))
	if ext == "" || len(ext) > 5 {
		ext = ".jpg"
	}
	cacheFile := filepath.Join(c.imgCacheDir, hashKey+ext)
	if raw, ct, ok := manga.ReadCachedImage(cacheFile); ok {
		return raw, ct, nil
	}

	// Concurrency gate (max 6 concurrent upstream fetches).
	if c.imgGate != nil {
		select {
		case c.imgGate <- struct{}{}:
			defer func() { <-c.imgGate }()
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
	}

	// Re-check disk cache after acquiring gate in case another goroutine finished it.
	if raw, ct, ok := manga.ReadCachedImage(cacheFile); ok {
		return raw, ct, nil
	}

	httpClient := c.httpClient
	if httpClient == nil {
		httpClient = c.proxy.HTTPClient(20 * time.Second)
	}
	delays := c.imgRetryDelays
	if delays == nil {
		delays = []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, 750 * time.Millisecond}
	}
	var lastErr error
	for attempt := 0; attempt < len(delays); attempt++ {
		if delays[attempt] > 0 {
			timer := time.NewTimer(delays[attempt])
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, "", ctx.Err()
			case <-timer.C:
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("User-Agent", "okhttp/3.8.1")
		req.Header.Set("Accept", "image/*")

		resp, err := httpClient.Do(req)
		if err != nil {
			lastErr = err
			c.reportProxyFailure()
			log.Printf("[pica] ServePage retryable failure host=%s status=%d err=%v", u.Hostname(), 0, err)
			continue
		}
		status := resp.StatusCode
		buf, readErr := io.ReadAll(io.LimitReader(resp.Body, 12*1024*1024))
		resp.Body.Close()

		// A genuine 404/410 means the upstream object is gone: retrying, switching
		// nodes or negative-caching cannot help, and an error lets Coil fail fast
		// instead of trying to decode a placeholder SVG.
		if status == http.StatusNotFound || status == http.StatusGone {
			return nil, "", manga.ErrNotFound
		}
		if readErr != nil {
			lastErr = readErr
			c.reportProxyFailure()
			log.Printf("[pica] ServePage retryable failure host=%s status=%d err=%v", u.Hostname(), status, readErr)
			continue
		}
		if status != http.StatusOK {
			// 403/429/5xx (and any other non-200) are transient: the CDN may be
			// edge-blocking this Clash node or serving a Cloudflare challenge page.
			lastErr = fmt.Errorf("upstream HTTP %d", status)
			c.reportProxyFailure()
			log.Printf("[pica] ServePage retryable failure host=%s status=%d err=%v", u.Hostname(), status, lastErr)
			continue
		}
		valid, ct := manga.IsValidImage(buf)
		if !valid {
			lastErr = fmt.Errorf("response is not a decodable image (%d bytes)", len(buf))
			c.reportProxyFailure()
			log.Printf("[pica] ServePage retryable failure host=%s status=%d err=%v", u.Hostname(), status, lastErr)
			continue
		}
		if c.proxy != nil {
			c.proxy.ReportResult(true)
		}
		_ = manga.WriteCachedImage(cacheFile, buf)
		return buf, ct, nil
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("upstream fetch was cancelled")
	}
	return nil, "", fmt.Errorf("pica media fetch failed for host %s: %w", u.Hostname(), lastErr)
}

func (c *Client) reportProxyFailure() {
	if c.proxy != nil {
		c.proxy.ReportResult(false)
	}
}

/* ---------- Social: Comments / Favorite / Like ---------- */

func (c *Client) Comments(ctx context.Context, comicID string, page int) (*manga.CommentPage, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if page <= 0 {
		page = 1
	}
	status, js, err := c.call(ctx, http.MethodGet, fmt.Sprintf("comics/%s/comments?page=%d", url.PathEscape(comicID), page), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica comments HTTP %d", status)
	}
	data, _ := js["data"].(map[string]any)
	cmts, _ := data["comments"].(map[string]any)
	docs, _ := cmts["docs"].([]any)
	items := make([]manga.CommentItem, 0, len(docs))
	for _, raw := range docs {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		u, _ := cm["_user"].(map[string]any)
		name := asString(u["name"])
		if name == "" {
			name = "匿名"
		}
		items = append(items, manga.CommentItem{
			ID:      asString(cm["_id"]),
			User:    name,
			Level:   asInt(u["level"]),
			Content: asString(cm["content"]),
			Likes:   asInt(cm["likesCount"]),
			At:      asString(cm["created_at"]),
			Replies: asInt(cm["commentsCount"]),
		})
	}
	pages := asInt(cmts["pages"])
	if pages <= 0 {
		pages = 1
	}
	return &manga.CommentPage{
		Items: items,
		Total: asInt(cmts["total"]),
		Page:  asInt(cmts["page"]),
		Pages: pages,
	}, nil
}

func (c *Client) PostComment(ctx context.Context, comicID, content string) (string, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return "", err
	}
	status, js, err := c.call(ctx, http.MethodPost, fmt.Sprintf("comics/%s/comments", url.PathEscape(comicID)), map[string]string{
		"content": strings.TrimSpace(content),
	}, true)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("pica comment HTTP %d: %s", status, asString(js["message"]))
	}
	return "已发送", nil
}

func (c *Client) ToggleFavorite(ctx context.Context, comicID string) (*manga.SocialActionResult, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	status, js, err := c.call(ctx, http.MethodPost, fmt.Sprintf("comics/%s/favourite", url.PathEscape(comicID)), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica favorite HTTP %d", status)
	}
	c.cache.DeletePrefix("pica:detail:" + comicID)
	data, _ := js["data"].(map[string]any)
	action := asString(data["action"])
	fav := action == "favourite"
	msg := "已取消收藏"
	if fav {
		msg = "已收藏"
	}
	return &manga.SocialActionResult{
		IsFavorite: &fav,
		Message:    msg,
	}, nil
}

func (c *Client) ToggleLike(ctx context.Context, comicID string) (*manga.SocialActionResult, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	status, js, err := c.call(ctx, http.MethodPost, fmt.Sprintf("comics/%s/like", url.PathEscape(comicID)), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica like HTTP %d", status)
	}
	c.cache.DeletePrefix("pica:detail:" + comicID)
	data, _ := js["data"].(map[string]any)
	action := asString(data["action"])
	liked := action == "like"
	msg := "已取消点赞"
	if liked {
		msg = "已点赞"
	}
	return &manga.SocialActionResult{
		Liked:   &liked,
		Message: msg,
	}, nil
}

/* ---------- Account ---------- */

func (c *Client) Account(ctx context.Context) (*manga.AccountStatus, error) {
	c.mu.RLock()
	sess := c.session
	c.mu.RUnlock()
	if sess == nil || sess.Token == "" {
		return &manga.AccountStatus{
			SourceID:    "pica",
			LoggedIn:    false,
			AccountHint: "邮箱 / 登录名",
		}, nil
	}
	u := sess.Profile
	if u == nil {
		if st, js, err := c.call(ctx, http.MethodGet, "users/profile", nil, true); err == nil && st == http.StatusOK {
			if data, ok := js["data"].(map[string]any); ok {
				if user, ok := data["user"].(map[string]any); ok {
					u = user
					c.mu.Lock()
					if c.session != nil {
						c.session.Profile = user
						c.saveSessionLocked()
					}
					c.mu.Unlock()
				}
			}
		} else if err != nil {
			if _, ok := err.(*manga.ErrAuthRequired); ok {
				return &manga.AccountStatus{
					SourceID:    "pica",
					LoggedIn:    false,
					AccountHint: "邮箱 / 登录名",
				}, nil
			}
		}
	}
	var prof *manga.AccountProfile
	if u != nil {
		avatar, _ := u["avatar"].(map[string]any)
		prof = &manga.AccountProfile{
			UID:       asString(u["_id"]),
			Username:  asString(u["name"]),
			Email:     asString(u["email"]),
			Level:     asInt(u["level"]),
			LevelName: asString(u["title"]),
			Exp:       asString(u["exp"]),
			AvatarURL: proxyImgURL(staticURL(avatar)),
			Slogan:    asString(u["slogan"]),
		}
	}
	if prof != nil {
		// Best-effort: the profile endpoint does not include a favorites count, so
		// reuse the lightweight favorites page total without ever failing Account().
		if fp, err := c.Favorites(ctx, 1, ""); err == nil && fp != nil {
			prof.Favorites = fp.Total
		}
	}
	label := sess.Email
	if prof != nil && prof.Username != "" {
		label = prof.Username
	}
	return &manga.AccountStatus{
		SourceID:     "pica",
		LoggedIn:     true,
		AccountHint:  "邮箱 / 登录名",
		AccountLabel: label,
		Profile:      prof,
	}, nil
}

func (c *Client) Login(ctx context.Context, email, password string) (*manga.AccountStatus, error) {
	status, js, err := c.call(ctx, http.MethodPost, "auth/sign-in", map[string]string{
		"email":    strings.TrimSpace(email),
		"password": password,
	}, false)
	if err != nil {
		return nil, err
	}
	data, _ := js["data"].(map[string]any)
	token := asString(data["token"])
	if status != http.StatusOK || token == "" {
		msg := asString(js["message"])
		if msg == "" {
			msg = asString(js["error"])
		}
		if msg == "" {
			msg = fmt.Sprintf("PicACG 登录失败 (HTTP %d)", status)
		}
		return nil, &manga.ErrAuthRequired{Source: "pica", Message: msg}
	}

	c.mu.Lock()
	c.session = &persistedSession{
		Token: token,
		Email: strings.TrimSpace(email),
		At:    time.Now().UnixMilli(),
	}
	c.saveSessionLocked()
	c.mu.Unlock()
	c.cache.DeletePrefix("pica:")
	return c.Account(ctx)
}

func (c *Client) Logout(_ context.Context) error {
	c.mu.Lock()
	c.session = nil
	c.saveSessionLocked()
	c.mu.Unlock()
	c.cache.DeletePrefix("pica:")
	return nil
}

func (c *Client) Favorites(ctx context.Context, page int, _ string) (*manga.FavoritesPage, error) {
	if err := c.ensureLoggedIn(); err != nil {
		return nil, err
	}
	if page <= 0 {
		page = 1
	}
	// `s=dd` reverses PicACG's default (oldest-favorited-first) ordering, so page 1 holds the
	// most recently favorited comics — verified against the live API: page=1&s=dd returns the
	// exact reverse of page=1, and page=95&s=dd ends with the oldest favorite. Incremental
	// sync relies on that head-first ordering to find a watermark early.
	status, js, err := c.call(ctx, http.MethodGet, fmt.Sprintf("users/favourite?page=%d&s=dd", page), nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("pica favorites HTTP %d", status)
	}
	lp := normalizeList(js)
	return &manga.FavoritesPage{
		SourceID: "pica",
		Items:    lp.Items,
		Total:    lp.Total,
		Page:     lp.Page,
		Pages:    lp.Pages,
		HasMore:  lp.HasMore,
	}, nil
}

func (c *Client) History(_ context.Context, _ int) (*manga.ComicListPage, error) {
	return nil, manga.ErrUnsupported
}

func (c *Client) Notifications(_ context.Context, _ int) ([]manga.NotificationItem, error) {
	return nil, manga.ErrUnsupported
}

func (c *Client) ServeAvatar(_ context.Context, _ string) ([]byte, string, error) {
	return nil, "", manga.ErrNotFound
}

/* ---------- Generic Helpers ---------- */

func asString(v any) string                         { return conv.AsString(v) }
func asInt(v any) int                               { return conv.AsInt(v) }
func asBool(v any) bool                             { return conv.AsBool(v) }
func asStringSlice(v any) []string                  { return conv.AsStringSlice(v) }
func mergeUniqueStrings(groups ...[]string) []string { return conv.UniqueNonEmpty(groups...) }
