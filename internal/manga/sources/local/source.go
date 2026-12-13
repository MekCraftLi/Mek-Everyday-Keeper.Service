package local

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
)

// Source scans a server directory (<dataDir>/local/) for image folders and .cbz/.zip archives.
// It serves both as a ready-to-use local manga library and as the reference template for adding new sources.
type Source struct {
	rootDir string
}

type localEntry struct {
	ID       string
	Title    string
	Path     string
	IsZip    bool
	Pages    []string
	ModTime  int64
	Category string
}

func New(rootDir string) *Source {
	_ = os.MkdirAll(rootDir, 0o755)
	return &Source{rootDir: rootDir}
}

func (s *Source) ID() string          { return "local" }
func (s *Source) Name() string        { return "本地漫画" }
func (s *Source) Description() string { return "服务端本地目录 / CBZ 压缩包扩展源" }

func (s *Source) Capabilities() manga.SourceCapabilities {
	return manga.SourceCapabilities{
		Discover:      true,
		Categories:    false,
		CategoryCover: false,
		Search:        true,
		Account:       false,
		Folders:       false,
		History:       false,
		Notifications: false,
		Comments:      false,
		Social:        false,
		Lines:         false,
		Download:      false,
		NeedsProxy:    false,
		IsLocal:       true,
	}
}

func (s *Source) SortOptions() []manga.SortOption {
	return []manga.SortOption{
		{Value: "", Label: "最近添加"},
		{Value: "title", Label: "按书名"},
	}
}

func (s *Source) Info(_ context.Context) manga.SourceInfo {
	return manga.SourceInfo{
		ID:           s.ID(),
		Name:         s.Name(),
		Description:  s.Description(),
		Capabilities: s.Capabilities(),
		SortOptions:  s.SortOptions(),
		LoggedIn:     true,
		AccountLabel: s.rootDir,
	}
}

func isImageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	default:
		return false
	}
}

func hashID(name string) string {
	sum := sha1.Sum([]byte(name))
	return hex.EncodeToString(sum[:8])
}

func (s *Source) scan() ([]localEntry, error) {
	entries, err := os.ReadDir(s.rootDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []localEntry
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(s.rootDir, name)
		info, err := de.Info()
		if err != nil {
			continue
		}
		if de.IsDir() {
			files, err := os.ReadDir(full)
			if err != nil {
				continue
			}
			var pages []string
			for _, f := range files {
				if !f.IsDir() && isImageFile(f.Name()) {
					pages = append(pages, f.Name())
				}
			}
			sort.Strings(pages)
			if len(pages) == 0 {
				continue
			}
			out = append(out, localEntry{
				ID:       hashID(name),
				Title:    name,
				Path:     full,
				IsZip:    false,
				Pages:    pages,
				ModTime:  info.ModTime().UnixMilli(),
				Category: "文件夹",
			})
		} else if ext := strings.ToLower(filepath.Ext(name)); ext == ".cbz" || ext == ".zip" {
			pages, err := listZipImages(full)
			if err != nil || len(pages) == 0 {
				continue
			}
			out = append(out, localEntry{
				ID:       hashID(name),
				Title:    strings.TrimSuffix(name, filepath.Ext(name)),
				Path:     full,
				IsZip:    true,
				Pages:    pages,
				ModTime:  info.ModTime().UnixMilli(),
				Category: strings.ToUpper(strings.TrimPrefix(ext, ".")),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ModTime > out[j].ModTime
	})
	return out, nil
}

func listZipImages(zipPath string) ([]string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var pages []string
	for _, f := range r.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(filepath.Base(f.Name), ".") {
			continue
		}
		if isImageFile(f.Name) {
			pages = append(pages, f.Name)
		}
	}
	sort.Strings(pages)
	return pages, nil
}

func (s *Source) findByID(id string) (*localEntry, error) {
	list, err := s.scan()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, manga.ErrNotFound
}

func toSummary(e localEntry) manga.ComicSummary {
	return manga.ComicSummary{
		ID:       e.ID,
		SourceID: "local",
		Title:    e.Title,
		Category: e.Category,
		CoverURL: "/api/v1/manga/sources/local/media/cover/" + url.PathEscape(e.ID),
		Pages:    len(e.Pages),
		Episodes: 1,
		Finished: true,
	}
}

func (s *Source) Home(_ context.Context, page int) (*manga.HomeResponse, error) {
	list, err := s.scan()
	if err != nil {
		return nil, err
	}
	if page <= 0 {
		page = 1
	}
	items := make([]manga.ComicSummary, 0, len(list))
	if page == 1 {
		for _, e := range list {
			items = append(items, toSummary(e))
		}
	}
	return &manga.HomeResponse{
		SourceID: "local",
		Page:     page,
		HasMore:  false,
		Blocks:   nil,
		Latest:   items,
	}, nil
}

func (s *Source) Search(_ context.Context, query, _ string, page int) (*manga.ComicListPage, error) {
	list, err := s.scan()
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var items []manga.ComicSummary
	for _, e := range list {
		if q == "" || strings.Contains(strings.ToLower(e.Title), q) {
			items = append(items, toSummary(e))
		}
	}
	return &manga.ComicListPage{
		SourceID: "local",
		Items:    items,
		Total:    len(items),
		Page:     1,
		Pages:    1,
		HasMore:  false,
	}, nil
}

func (s *Source) Detail(_ context.Context, comicID string) (*manga.ComicDetail, error) {
	e, err := s.findByID(comicID)
	if err != nil {
		return nil, err
	}
	return &manga.ComicDetail{
		ID:          e.ID,
		SourceID:    "local",
		Title:       e.Title,
		Description: fmt.Sprintf("本地漫画（%s · 共 %d 页），位于服务端目录 %s", e.Category, len(e.Pages), s.rootDir),
		CoverURL:    "/api/v1/manga/sources/local/media/cover/" + url.PathEscape(e.ID),
		TotalPages:  len(e.Pages),
		Finished:    true,
		IsOneshot:   true,
		Chapters: []manga.ChapterItem{{
			ID:         e.ID,
			Name:       "全一话",
			Index:      1,
			Downloaded: true,
		}},
	}, nil
}

func (s *Source) Chapter(_ context.Context, chapterID string) (*manga.ChapterPages, error) {
	e, err := s.findByID(chapterID)
	if err != nil {
		return nil, err
	}
	imgs := make([]manga.PageImage, 0, len(e.Pages))
	for _, p := range e.Pages {
		imgs = append(imgs, manga.PageImage{
			Name:        p,
			URL:         fmt.Sprintf("/api/v1/manga/sources/local/media/page/%s/%s", url.PathEscape(e.ID), url.PathEscape(p)),
			ScrambleNum: 1,
		})
	}
	return &manga.ChapterPages{
		SourceID: "local",
		ID:       e.ID,
		Name:     e.Title,
		Scramble: false,
		Images:   imgs,
	}, nil
}

func (s *Source) ServeCover(_ context.Context, comicID string) ([]byte, string, error) {
	e, err := s.findByID(comicID)
	if err != nil || len(e.Pages) == 0 {
		return manga.PlaceholderCoverSVG("LOCAL", comicID), "image/svg+xml", nil
	}
	return s.readEntryPage(e, e.Pages[0])
}

func (s *Source) ServePage(_ context.Context, chapterID, pageName, _ string) ([]byte, string, error) {
	e, err := s.findByID(chapterID)
	if err != nil {
		return nil, "", err
	}
	return s.readEntryPage(e, pageName)
}

func (s *Source) readEntryPage(e *localEntry, pageName string) ([]byte, string, error) {
	if !e.IsZip {
		clean := filepath.Base(pageName)
		raw, err := os.ReadFile(filepath.Join(e.Path, clean))
		if err != nil {
			return nil, "", manga.ErrNotFound
		}
		if ok, ct := manga.IsValidImage(raw); ok {
			return raw, ct, nil
		}
		return raw, "application/octet-stream", nil
	}
	r, err := zip.OpenReader(e.Path)
	if err != nil {
		return nil, "", err
	}
	defer r.Close()
	for _, f := range r.File {
		if f.Name == pageName {
			rc, err := f.Open()
			if err != nil {
				return nil, "", err
			}
			defer rc.Close()
			raw, err := io.ReadAll(io.LimitReader(rc, 20*1024*1024))
			if err != nil {
				return nil, "", err
			}
			if ok, ct := manga.IsValidImage(raw); ok {
				return raw, ct, nil
			}
			return raw, "application/octet-stream", nil
		}
	}
	return nil, "", manga.ErrNotFound
}
