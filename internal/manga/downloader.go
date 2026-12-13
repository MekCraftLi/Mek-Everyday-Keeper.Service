package manga

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type downloadedMeta struct {
	Key          string      `json:"key"`
	SourceID     string      `json:"source_id"`
	ComicID      string      `json:"comic_id"`
	ComicTitle   string      `json:"comic_title"`
	ChapterID    string      `json:"chapter_id"`
	ChapterName  string      `json:"chapter_name"`
	ChapterIndex int         `json:"chapter_index"`
	CoverURL     string      `json:"cover_url"`
	Scramble     bool        `json:"scramble"`
	Images       []PageImage `json:"images"`
	Bytes        int64       `json:"bytes"`
	DownloadedAt int64       `json:"downloaded_at_ms"`
}

// DownloadManager manages server-side offline chapter downloads under <dataDir>/library/.
type DownloadManager struct {
	libDir   string
	registry *Registry

	mu   sync.RWMutex
	jobs map[string]*DownloadJob
}

func NewDownloadManager(libDir string, registry *Registry) *DownloadManager {
	_ = os.MkdirAll(libDir, 0o755)
	return &DownloadManager{
		libDir:   libDir,
		registry: registry,
		jobs:     make(map[string]*DownloadJob),
	}
}

func DownloadKey(sourceID, chapterID string) string {
	return sanitizeKey(sourceID) + "_" + sanitizeKey(chapterID)
}

func sanitizeKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

func (m *DownloadManager) IsDownloaded(sourceID, chapterID string) bool {
	_, err := os.Stat(filepath.Join(m.libDir, DownloadKey(sourceID, chapterID), "meta.json"))
	return err == nil
}

func (m *DownloadManager) List() ([]DownloadItem, error) {
	entries, err := os.ReadDir(m.libDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []DownloadItem{}, nil
		}
		return nil, err
	}
	out := make([]DownloadItem, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		meta, err := m.readMeta(e.Name())
		if err != nil {
			continue
		}
		out = append(out, DownloadItem{
			Key:          meta.Key,
			SourceID:     meta.SourceID,
			ComicID:      meta.ComicID,
			ComicTitle:   meta.ComicTitle,
			ChapterID:    meta.ChapterID,
			ChapterName:  meta.ChapterName,
			ChapterIndex: meta.ChapterIndex,
			CoverURL:     meta.CoverURL,
			PageCount:    len(meta.Images),
			Bytes:        meta.Bytes,
			Scramble:     meta.Scramble,
			DownloadedAt: meta.DownloadedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].DownloadedAt > out[j].DownloadedAt
	})
	return out, nil
}

func (m *DownloadManager) ActiveJobs() []DownloadJob {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]DownloadJob, 0, len(m.jobs))
	for _, j := range m.jobs {
		if j.Status == "running" {
			out = append(out, *j)
		}
	}
	return out
}

func (m *DownloadManager) GetJob(jobID string) (*DownloadJob, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return nil, false
	}
	cp := *j
	return &cp, true
}

func (m *DownloadManager) GetChapterPages(key string) (*ChapterPages, error) {
	meta, err := m.readMeta(key)
	if err != nil {
		return nil, err
	}
	imgs := make([]PageImage, len(meta.Images))
	for i, im := range meta.Images {
		imgs[i] = PageImage{
			Name:        im.Name,
			URL:         fmt.Sprintf("/api/v1/manga/downloads/%s/files/%s", meta.Key, im.Name),
			ScrambleNum: im.ScrambleNum,
		}
	}
	return &ChapterPages{
		SourceID: meta.SourceID,
		ID:       meta.ChapterID,
		Name:     meta.ChapterName,
		Scramble: meta.Scramble,
		Images:   imgs,
	}, nil
}

func (m *DownloadManager) ServeFile(key, fileName string) ([]byte, string, error) {
	safeKey := sanitizeKey(key)
	cleanName := filepath.Base(fileName)
	if cleanName == "." || cleanName == ".." || cleanName == "meta.json" {
		return nil, "", ErrNotFound
	}
	full := filepath.Join(m.libDir, safeKey, cleanName)
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, "", ErrNotFound
	}
	if ok, ct := IsValidImage(raw); ok {
		return raw, ct, nil
	}
	return raw, "application/octet-stream", nil
}

func (m *DownloadManager) Delete(key string) error {
	safeKey := sanitizeKey(key)
	return os.RemoveAll(filepath.Join(m.libDir, safeKey))
}

type StartDownloadRequest struct {
	SourceID     string
	ComicID      string
	ComicTitle   string
	ChapterID    string
	ChapterName  string
	ChapterIndex int
	CoverURL     string
}

func (m *DownloadManager) Start(ctx context.Context, req StartDownloadRequest) (*DownloadJob, error) {
	src, ok := m.registry.Get(req.SourceID)
	if !ok {
		return nil, ErrSourceExists
	}
	key := DownloadKey(req.SourceID, req.ChapterID)
	if meta, err := m.readMeta(key); err == nil {
		return &DownloadJob{
			JobID:        "existing_" + key,
			Key:          key,
			SourceID:     meta.SourceID,
			ComicID:      meta.ComicID,
			ComicTitle:   meta.ComicTitle,
			ChapterID:    meta.ChapterID,
			ChapterName:  meta.ChapterName,
			Done:         len(meta.Images),
			Total:        len(meta.Images),
			Status:       "done",
			Existing:     true,
			DownloadedAt: meta.DownloadedAt,
		}, nil
	}

	chapter, err := src.Chapter(ctx, req.ChapterID)
	if err != nil {
		return nil, err
	}
	if len(chapter.Images) == 0 {
		return nil, fmt.Errorf("chapter has no pages")
	}

	jobID := fmt.Sprintf("dl_%s_%d", key, time.Now().UnixMilli())
	job := &DownloadJob{
		JobID:       jobID,
		Key:         key,
		SourceID:    req.SourceID,
		ComicID:     req.ComicID,
		ComicTitle:  req.ComicTitle,
		ChapterID:   req.ChapterID,
		ChapterName: req.ChapterName,
		Total:       len(chapter.Images),
		Status:      "running",
	}
	if job.ChapterName == "" {
		job.ChapterName = chapter.Name
	}

	m.mu.Lock()
	m.jobs[jobID] = job
	m.mu.Unlock()

	go m.runDownload(src, req, chapter, job)

	cp := *job
	return &cp, nil
}

func (m *DownloadManager) runDownload(src Source, req StartDownloadRequest, ch *ChapterPages, job *DownloadJob) {
	dir := filepath.Join(m.libDir, job.Key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.finishJobError(job, err)
		return
	}

	// Respect rate limits: PicACG uses 2 concurrent workers; others use 5.
	concurrency := 5
	if src.ID() == "pica" {
		concurrency = 2
	}

	savedImages := make([]PageImage, len(ch.Images))
	var totalBytes int64
	var mu sync.Mutex
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	for i, img := range ch.Images {
		wg.Add(1)
		go func(idx int, page PageImage) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			dlCtx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			data, ct, err := src.ServePage(dlCtx, req.ChapterID, page.Name, page.RawURL)
			if err != nil || len(data) == 0 {
				m.mu.Lock()
				job.Failed++
				m.mu.Unlock()
				return
			}
			ext := extFromContentType(ct, page.Name)
			localName := fmt.Sprintf("p%04d%s", idx+1, ext)
			if err := os.WriteFile(filepath.Join(dir, localName), data, 0o644); err != nil {
				m.mu.Lock()
				job.Failed++
				m.mu.Unlock()
				return
			}

			mu.Lock()
			savedImages[idx] = PageImage{
				Name:        localName,
				ScrambleNum: page.ScrambleNum,
			}
			totalBytes += int64(len(data))
			mu.Unlock()

			m.mu.Lock()
			job.Done++
			m.mu.Unlock()
		}(i, img)
	}
	wg.Wait()

	finalImages := make([]PageImage, 0, len(savedImages))
	for _, im := range savedImages {
		if im.Name != "" {
			finalImages = append(finalImages, im)
		}
	}
	if len(finalImages) == 0 {
		_ = os.RemoveAll(dir)
		m.finishJobError(job, fmt.Errorf("all %d pages failed to download", len(ch.Images)))
		return
	}

	nowMs := time.Now().UnixMilli()
	meta := downloadedMeta{
		Key:          job.Key,
		SourceID:     req.SourceID,
		ComicID:      req.ComicID,
		ComicTitle:   req.ComicTitle,
		ChapterID:    req.ChapterID,
		ChapterName:  job.ChapterName,
		ChapterIndex: req.ChapterIndex,
		CoverURL:     req.CoverURL,
		Scramble:     ch.Scramble,
		Images:       finalImages,
		Bytes:        totalBytes,
		DownloadedAt: nowMs,
	}
	raw, _ := json.MarshalIndent(meta, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), raw, 0o644); err != nil {
		m.finishJobError(job, err)
		return
	}

	m.mu.Lock()
	job.Status = "done"
	job.DownloadedAt = nowMs
	m.mu.Unlock()
}

func (m *DownloadManager) finishJobError(job *DownloadJob, err error) {
	m.mu.Lock()
	job.Status = "error"
	job.Error = err.Error()
	m.mu.Unlock()
}

func (m *DownloadManager) readMeta(key string) (*downloadedMeta, error) {
	raw, err := os.ReadFile(filepath.Join(m.libDir, sanitizeKey(key), "meta.json"))
	if err != nil {
		return nil, err
	}
	var meta downloadedMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func extFromContentType(ct, origName string) string {
	switch ct {
	case "image/webp":
		return ".webp"
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/jpeg":
		return ".jpg"
	}
	ext := strings.ToLower(filepath.Ext(origName))
	if ext != "" && len(ext) <= 6 {
		return ext
	}
	return ".jpg"
}
