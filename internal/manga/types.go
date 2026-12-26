package manga

import (
	"errors"
	"fmt"
)

// ErrAuthRequired signals that a source requires fresh login credentials from the client.
// The API layer maps this to HTTP 401 with error.code = "source_auth_required".
type ErrAuthRequired struct {
	Source  string
	Message string
}

func (e *ErrAuthRequired) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("source %s requires login", e.Source)
}

var (
	ErrUnsupported  = errors.New("feature not supported by source")
	ErrNotFound     = errors.New("comic or chapter not found")
	ErrSourceExists = errors.New("source not found")
)

// SourceCapabilities declares which features a manga source supports so the UI adapts dynamically.
type SourceCapabilities struct {
	Discover      bool `json:"discover"`
	Categories    bool `json:"categories"`
	CategoryCover bool `json:"category_cover"`
	Search        bool `json:"search"`
	Keywords      bool `json:"keywords"`
	Leaderboard   bool `json:"leaderboard"`
	Random        bool `json:"random"`
	TagFilter     bool `json:"tag_filter"`
	Account       bool `json:"account"`
	Folders       bool `json:"folders"`
	History       bool `json:"history"`
	Notifications bool `json:"notifications"`
	Comments      bool `json:"comments"`
	Social        bool `json:"social"`
	Lines         bool `json:"lines"`
	Download      bool `json:"download"`
	NeedsProxy    bool `json:"needs_proxy"`
	IsLocal       bool `json:"is_local"`
}

type SortOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type SourceInfo struct {
	ID           string             `json:"id"`
	Name         string             `json:"name"`
	Description  string             `json:"description"`
	Capabilities SourceCapabilities `json:"capabilities"`
	SortOptions  []SortOption       `json:"sort_options"`
	LoggedIn     bool               `json:"logged_in"`
	AccountLabel string             `json:"account_label,omitempty"`
	ActiveHost   string             `json:"active_host,omitempty"`
}

type ComicSummary struct {
	ID               string   `json:"id"`
	SourceID         string   `json:"source_id"`
	Title            string   `json:"title"`
	Author           string   `json:"author,omitempty"`
	Category         string   `json:"category,omitempty"`
	Tags             []string `json:"tags,omitempty"`
	CoverURL         string   `json:"cover_url"`
	Pages            int      `json:"pages,omitempty"`
	Episodes         int      `json:"episodes,omitempty"`
	Likes            int      `json:"likes,omitempty"`
	Views            int      `json:"views,omitempty"`
	Rank             int      `json:"rank,omitempty"`
	LeaderboardCount int      `json:"leaderboard_count,omitempty"`
	Finished         bool     `json:"finished,omitempty"`
	UpdatedAt        string   `json:"updated_at,omitempty"`
	Downloaded       bool     `json:"downloaded,omitempty"`
}

// FilterParams carries general + source-extended listing filter parameters (category, tag, author, sort, etc.).
type FilterParams struct {
	Category    string
	SubCategory string
	Tag         string
	Author      string
	Uploader    string
	CT          string
	CA          string
	Order       string
	Page        int
}

type LeaderboardResponse struct {
	SourceID string         `json:"source_id"`
	Period   string         `json:"tt"`
	Items    []ComicSummary `json:"items"`
}

type HomeBlock struct {
	ID    string         `json:"id"`
	Title string         `json:"title"`
	Items []ComicSummary `json:"items"`
}

type HomeResponse struct {
	SourceID string         `json:"source_id"`
	Page     int            `json:"page"`
	HasMore  bool           `json:"has_more"`
	Blocks   []HomeBlock    `json:"blocks"`
	Latest   []ComicSummary `json:"latest"`
}

type SubCategory struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type CategoryItem struct {
	ID            string        `json:"id"`
	Slug          string        `json:"slug"`
	Name          string        `json:"name"`
	CoverURL      string        `json:"cover_url,omitempty"`
	SubCategories []SubCategory `json:"sub_categories,omitempty"`
}

type CategoriesResponse struct {
	SourceID    string         `json:"source_id"`
	Categories  []CategoryItem `json:"categories"`
	SortOptions []SortOption   `json:"sort_options"`
}

type ComicListPage struct {
	SourceID string         `json:"source_id"`
	Items    []ComicSummary `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	Pages    int            `json:"pages"`
	HasMore  bool           `json:"has_more"`
}

type ChapterItem struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Index      int    `json:"index"`
	Downloaded bool   `json:"downloaded,omitempty"`
}

type ComicDetail struct {
	ID                 string         `json:"id"`
	SourceID           string         `json:"source_id"`
	Title              string         `json:"title"`
	Author             string         `json:"author,omitempty"`
	Authors            []string       `json:"authors,omitempty"`
	Tags               []string       `json:"tags,omitempty"`
	Description        string         `json:"description,omitempty"`
	CoverURL           string         `json:"cover_url"`
	Views              int            `json:"views,omitempty"`
	Likes              int            `json:"likes,omitempty"`
	TotalPages         int            `json:"total_pages,omitempty"`
	Finished           bool           `json:"finished,omitempty"`
	IsFavorite         bool           `json:"is_favorite"`
	LocalFavorite      bool           `json:"local_favorite"`
	LocalCategoryIDs   []string       `json:"local_category_ids,omitempty"`
	LocalCategoryNames []string       `json:"local_category_names,omitempty"`
	Liked              bool           `json:"liked"`
	IsOneshot          bool           `json:"is_oneshot"`
	Chapters           []ChapterItem  `json:"chapters"`
	Related            []ComicSummary `json:"related,omitempty"`
}

type PageImage struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	ScrambleNum int    `json:"scramble_num"`
	RawURL      string `json:"-"`
}

type ChapterPages struct {
	SourceID string      `json:"source_id"`
	ID       string      `json:"id"`
	Name     string      `json:"name"`
	Scramble bool        `json:"scramble"`
	Images   []PageImage `json:"images"`
}

type CommentItem struct {
	ID      string `json:"id"`
	User    string `json:"user"`
	Level   int    `json:"level,omitempty"`
	Content string `json:"content"`
	Likes   int    `json:"likes"`
	At      string `json:"at,omitempty"`
	Replies int    `json:"replies,omitempty"`
}

type CommentPage struct {
	Items []CommentItem `json:"items"`
	Total int           `json:"total"`
	Page  int           `json:"page"`
	Pages int           `json:"pages"`
}

type SocialActionResult struct {
	IsFavorite *bool  `json:"is_favorite,omitempty"`
	Liked      *bool  `json:"liked,omitempty"`
	Likes      *int   `json:"likes,omitempty"`
	Message    string `json:"message,omitempty"`
}

type FavoriteFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AccountProfile struct {
	UID        string  `json:"uid,omitempty"`
	Username   string  `json:"username"`
	Email      string  `json:"email,omitempty"`
	Level      int     `json:"level,omitempty"`
	LevelName  string  `json:"level_name,omitempty"`
	Coin       int     `json:"coin,omitempty"`
	Exp        string  `json:"exp,omitempty"`
	ExpPercent float64 `json:"exp_percent,omitempty"`
	Favorites  int     `json:"favorites,omitempty"`
	AvatarURL  string  `json:"avatar_url,omitempty"`
	Slogan     string  `json:"slogan,omitempty"`
}

type AccountStatus struct {
	SourceID     string          `json:"source_id"`
	LoggedIn     bool            `json:"logged_in"`
	AccountHint  string          `json:"account_hint,omitempty"`
	AccountLabel string          `json:"account_label,omitempty"`
	Profile      *AccountProfile `json:"profile,omitempty"`
}

type FavoritesPage struct {
	SourceID string           `json:"source_id"`
	Items    []ComicSummary   `json:"items"`
	Folders  []FavoriteFolder `json:"folders,omitempty"`
	Total    int              `json:"total"`
	Page     int              `json:"page"`
	Pages    int              `json:"pages"`
	HasMore  bool             `json:"has_more"`
}

type NotificationItem struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Content string `json:"content,omitempty"`
	At      string `json:"at,omitempty"`
}

type LineProbeResult struct {
	Host string `json:"host"`
	Ms   int    `json:"ms"`
	OK   bool   `json:"ok"`
}

type LinesStatus struct {
	SourceID string            `json:"source_id"`
	Current  string            `json:"current"`
	Pinned   bool              `json:"pinned"`
	Hosts    []LineProbeResult `json:"hosts"`
}

type DownloadItem struct {
	Key          string `json:"key"`
	SourceID     string `json:"source_id"`
	ComicID      string `json:"comic_id"`
	ComicTitle   string `json:"comic_title"`
	ChapterID    string `json:"chapter_id"`
	ChapterName  string `json:"chapter_name"`
	ChapterIndex int    `json:"chapter_index"`
	CoverURL     string `json:"cover_url"`
	PageCount    int    `json:"page_count"`
	Bytes        int64  `json:"bytes"`
	Scramble     bool   `json:"scramble"`
	DownloadedAt int64  `json:"downloaded_at_ms"`
}

type DownloadJob struct {
	JobID        string `json:"job_id"`
	Key          string `json:"key"`
	SourceID     string `json:"source_id"`
	ComicID      string `json:"comic_id"`
	ComicTitle   string `json:"comic_title"`
	ChapterID    string `json:"chapter_id"`
	ChapterName  string `json:"chapter_name"`
	Done         int    `json:"done"`
	Total        int    `json:"total"`
	Failed       int    `json:"failed"`
	Status       string `json:"status"` // "running" | "done" | "error"
	Error        string `json:"error,omitempty"`
	Existing     bool   `json:"existing,omitempty"`
	DownloadedAt int64  `json:"downloaded_at_ms,omitempty"`
}
