package manga

import (
	"context"
	"sync"
)

// Source is the core plugin interface every manga provider (JM, PicACG, Local, future sites) implements.
type Source interface {
	ID() string
	Name() string
	Description() string
	Capabilities() SourceCapabilities
	SortOptions() []SortOption
	Info(ctx context.Context) SourceInfo

	Home(ctx context.Context, page int) (*HomeResponse, error)
	Detail(ctx context.Context, comicID string) (*ComicDetail, error)
	Chapter(ctx context.Context, chapterID string) (*ChapterPages, error)
	ServeCover(ctx context.Context, comicID string) ([]byte, string, error)
	ServePage(ctx context.Context, chapterID, pageName, rawURL string) ([]byte, string, error)
}

// CategorySource is an optional extension interface for sources supporting categorized browsing.
type CategorySource interface {
	Categories(ctx context.Context) (*CategoriesResponse, error)
	Filter(ctx context.Context, category, subCategory, order string, page int) (*ComicListPage, error)
}

// ExtendedFilterSource is an optional extension interface for sources supporting tag/author/uploader/latest filtering.
type ExtendedFilterSource interface {
	FilterExtended(ctx context.Context, params FilterParams) (*ComicListPage, error)
}

// SearchSource is an optional extension interface for sources supporting keyword/tag/author search.
type SearchSource interface {
	Search(ctx context.Context, query, order string, page int) (*ComicListPage, error)
}

// KeywordSource is an optional extension interface for sources exposing hot search keywords.
type KeywordSource interface {
	Keywords(ctx context.Context) ([]string, error)
}

// LeaderboardSource is an optional extension interface for sources exposing ranked leaderboards (e.g. H24/D7/D30).
type LeaderboardSource interface {
	Leaderboard(ctx context.Context, period string) (*LeaderboardResponse, error)
}

// RandomSource is an optional extension interface for sources exposing random comic discovery.
type RandomSource interface {
	Random(ctx context.Context) (*ComicListPage, error)
}

// AccountSource is an optional extension interface for sources with server-persisted user sessions.
type AccountSource interface {
	Account(ctx context.Context) (*AccountStatus, error)
	Login(ctx context.Context, username, password string) (*AccountStatus, error)
	Logout(ctx context.Context) error
	Favorites(ctx context.Context, page int, folder string) (*FavoritesPage, error)
	History(ctx context.Context, page int) (*ComicListPage, error)
	Notifications(ctx context.Context, page int) ([]NotificationItem, error)
	ServeAvatar(ctx context.Context, file string) ([]byte, string, error)
}

// SocialSource is an optional extension interface for comments, likes, and remote favorites.
type SocialSource interface {
	Comments(ctx context.Context, comicID string, page int) (*CommentPage, error)
	PostComment(ctx context.Context, comicID, content string) (string, error)
	ToggleFavorite(ctx context.Context, comicID string) (*SocialActionResult, error)
	ToggleLike(ctx context.Context, comicID string) (*SocialActionResult, error)
}

// LineSource is an optional extension interface for sources with selectable upstream API mirrors.
type LineSource interface {
	ProbeLines(ctx context.Context) (*LinesStatus, error)
	SetHost(ctx context.Context, host string) (*LinesStatus, error)
}

// Registry holds all registered manga sources in registration order.
type Registry struct {
	mu      sync.RWMutex
	order   []string
	sources map[string]Source
}

func NewRegistry() *Registry {
	return &Registry{
		sources: make(map[string]Source),
	}
}

func (r *Registry) Register(s Source) {
	if s == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id := s.ID()
	if _, exists := r.sources[id]; !exists {
		r.order = append(r.order, id)
	}
	r.sources[id] = s
}

func (r *Registry) Get(id string) (Source, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	s, ok := r.sources[id]
	return s, ok
}

func (r *Registry) List(ctx context.Context) []SourceInfo {
	r.mu.RLock()
	ordered := make([]Source, 0, len(r.order))
	for _, id := range r.order {
		if s, ok := r.sources[id]; ok {
			ordered = append(ordered, s)
		}
	}
	r.mu.RUnlock()

	infos := make([]SourceInfo, 0, len(ordered))
	for _, s := range ordered {
		infos = append(infos, s.Info(ctx))
	}
	return infos
}
