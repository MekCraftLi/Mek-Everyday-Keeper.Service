package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/client"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/manga"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const mangaUsage = `usage: keeper manga <command> [flags]

Commands:
  schema      [--json]                                   Live sources, local categories and endpoint docs
  sources     [--json]                                   Configured manga sources
  categories  [--json]                                   Local library categories
  search      --source <src> [--mode keyword|tag|author|filter|leaderboard|random]
              [--query ...] [--category ...] [--sort ...] [--period H24|D7|D30]
              [--page 1] [--json]                        Search or browse a source
  detail      --source <src> --id <comic_id> [--json]    Comic detail with chapter list
  favorites   [--source ...] [--category ...] [--query ...] [--page 1] [--limit 40] [--json]
                                                         List local library favorites
  categorize  --source <src> --id <comic_id> --categories id1,id2 [--json]
                                                         Rewrite a favorite's local categories
  sync        --source <src> [--mode incremental|full] [--start-page 1] [--max-pages 0]
              [--stop-after-known 10] [--json]           Sync remote favorites into the library
  download    --source <src> --comic-id <id> --chapter-id <cid> [--json]
                                                         Queue a chapter download
  downloads   [--job-id <id>] [--json]                   List downloads or poll one job
`

func cmdManga(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New(mangaUsage)
	}
	switch args[0] {
	case "schema":
		return cmdMangaSchema(ctx, cli, args[1:], stdout)
	case "sources":
		return cmdMangaSources(ctx, cli, args[1:], stdout)
	case "categories":
		return cmdMangaCategories(ctx, cli, args[1:], stdout)
	case "search":
		return cmdMangaSearch(ctx, cli, args[1:], stdout)
	case "detail":
		return cmdMangaDetail(ctx, cli, args[1:], stdout)
	case "favorites":
		return cmdMangaFavorites(ctx, cli, args[1:], stdout)
	case "categorize":
		return cmdMangaCategorize(ctx, cli, args[1:], stdout)
	case "sync":
		return cmdMangaSync(ctx, cli, args[1:], stdout)
	case "download":
		return cmdMangaDownload(ctx, cli, args[1:], stdout)
	case "downloads":
		return cmdMangaDownloads(ctx, cli, args[1:], stdout)
	default:
		return fmt.Errorf("unknown manga subcommand %q\n\n%s", args[0], mangaUsage)
	}
}

func cmdMangaSchema(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga schema", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/manga/schema", nil, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		Service    string                       `json:"service"`
		Sources    []manga.SourceInfo           `json:"sources"`
		Categories []sqlite.MangaCategoryRecord `json:"categories"`
		TotalLocal int                          `json:"total_local"`
		Endpoints  []struct {
			Name   string `json:"name"`
			Method string `json:"method"`
			Path   string `json:"path"`
		} `json:"endpoints"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	fmt.Fprintf(stdout, "manga (%d sources, %d local items)\n", len(resp.Sources), resp.TotalLocal)
	for _, s := range resp.Sources {
		fmt.Fprintf(stdout, "  source %-8s %s\n", s.ID, s.Name)
	}
	for _, c := range resp.Categories {
		fmt.Fprintf(stdout, "  category %-20s %s (%d)\n", c.ID, c.Name, c.ItemCount)
	}
	fmt.Fprintf(stdout, "endpoints (%d):\n", len(resp.Endpoints))
	for _, e := range resp.Endpoints {
		fmt.Fprintf(stdout, "  %-6s %s\n", e.Method, e.Path)
	}
	return nil
}

func cmdMangaSources(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga sources", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/manga/sources", nil, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		Sources []manga.SourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	for _, s := range resp.Sources {
		state := "logged out"
		if s.LoggedIn {
			state = "logged in"
		}
		fmt.Fprintf(stdout, "%-8s %-16s %s", s.ID, s.Name, state)
		if s.ActiveHost != "" {
			fmt.Fprintf(stdout, " host=%s", s.ActiveHost)
		}
		fmt.Fprintln(stdout)
	}
	return nil
}

func cmdMangaCategories(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga categories", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/manga/library/categories", nil, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		Categories []sqlite.MangaCategoryRecord `json:"categories"`
		TotalAll   int                          `json:"total_all"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	for _, c := range resp.Categories {
		fmt.Fprintf(stdout, "%-20s %-24s %d\n", c.ID, c.Name, c.ItemCount)
	}
	fmt.Fprintf(stdout, "total %d\n", resp.TotalAll)
	return nil
}

func cmdMangaSearch(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga search", flag.ContinueOnError)
	source := fs.String("source", "", "source id (pica, jm, ...)")
	mode := fs.String("mode", "keyword", "keyword|tag|author|filter|leaderboard|random")
	query := fs.String("query", "", "search text (tag/author for those modes)")
	category := fs.String("category", "", "category id for mode=filter")
	sortOrder := fs.String("sort", "", "source-specific sort order")
	period := fs.String("period", "", "leaderboard period: H24, D7, D30")
	page := fs.Int("page", 1, "1-based page number")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	src := strings.TrimSpace(*source)
	if src == "" {
		return errors.New("--source is required")
	}
	srcPath := "/api/v1/manga/sources/" + url.PathEscape(src)
	m := strings.ToLower(strings.TrimSpace(*mode))
	if m == "" {
		m = "keyword"
	}
	q := url.Values{}
	var path string
	switch m {
	case "keyword":
		kw := strings.TrimSpace(*query)
		if kw == "" {
			return errors.New("--query is required when --mode keyword")
		}
		path = srcPath + "/search"
		q.Set("q", kw)
		if o := strings.TrimSpace(*sortOrder); o != "" {
			q.Set("o", o)
		}
	case "tag", "author", "filter":
		path = srcPath + "/filter"
		key, label := "t", "--query (tag)"
		value := strings.TrimSpace(*query)
		switch m {
		case "author":
			key, label = "a", "--query (author)"
		case "filter":
			key, label = "c", "--category"
			if c := strings.TrimSpace(*category); c != "" {
				value = c
			}
		default:
			if value == "" {
				value = strings.TrimSpace(*category)
			}
		}
		if value == "" {
			return fmt.Errorf("%s is required when --mode %s", label, m)
		}
		q.Set(key, value)
		if o := strings.TrimSpace(*sortOrder); o != "" {
			q.Set("o", o)
		}
	case "leaderboard":
		path = srcPath + "/leaderboard"
		tt := strings.TrimSpace(*period)
		if tt == "" {
			tt = strings.TrimSpace(*sortOrder)
		}
		if tt != "" {
			q.Set("tt", tt)
		}
	case "random":
		path = srcPath + "/random"
	default:
		return errors.New(`--mode must be one of "keyword", "tag", "author", "filter", "leaderboard", "random"`)
	}
	if *page > 0 && m != "leaderboard" && m != "random" {
		q.Set("page", strconv.Itoa(*page))
	}
	data, _, err := cli.DoJSON(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		Items []manga.ComicSummary `json:"items"`
		Total int                  `json:"total"`
		Page  int                  `json:"page"`
		Pages int                  `json:"pages"`
		TT    string               `json:"tt"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	printComicList(stdout, resp.Items)
	if m == "leaderboard" && resp.TT != "" {
		fmt.Fprintf(stdout, "period %s, %d items\n", resp.TT, len(resp.Items))
	} else if resp.Total > 0 || resp.Pages > 0 {
		fmt.Fprintf(stdout, "page %d/%d, total %d\n", resp.Page, resp.Pages, resp.Total)
	}
	return nil
}

func cmdMangaDetail(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga detail", flag.ContinueOnError)
	source := fs.String("source", "", "source id")
	id := fs.String("id", "", "comic id")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	src := strings.TrimSpace(*source)
	comicID := strings.TrimSpace(*id)
	if src == "" || comicID == "" {
		return errors.New("--source and --id are required")
	}
	path := "/api/v1/manga/sources/" + url.PathEscape(src) + "/comics/" + url.PathEscape(comicID)
	data, _, err := cli.DoJSON(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var det manga.ComicDetail
	if err := json.Unmarshal(data, &det); err != nil {
		return printResponse(stdout, data, false)
	}
	author := det.Author
	if author == "" && len(det.Authors) > 0 {
		author = strings.Join(det.Authors, ", ")
	}
	fmt.Fprintf(stdout, "%s\n", det.Title)
	fmt.Fprintf(stdout, "  id=%s source=%s author=%s\n", det.ID, det.SourceID, author)
	if len(det.Tags) > 0 {
		fmt.Fprintf(stdout, "  tags: %s\n", strings.Join(det.Tags, ", "))
	}
	if det.LocalFavorite {
		fmt.Fprintf(stdout, "  local favorite: %s\n", strings.Join(det.LocalCategoryNames, ", "))
	}
	fmt.Fprintf(stdout, "chapters (%d):\n", len(det.Chapters))
	for _, ch := range det.Chapters {
		mark := ""
		if ch.Downloaded {
			mark = " [downloaded]"
		}
		fmt.Fprintf(stdout, "  [%d] %s  id=%s%s\n", ch.Index, ch.Name, ch.ID, mark)
	}
	return nil
}

func cmdMangaFavorites(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga favorites", flag.ContinueOnError)
	source := fs.String("source", "", "filter by source id")
	category := fs.String("category", "", "filter by category id")
	query := fs.String("query", "", "title/author text filter")
	page := fs.Int("page", 1, "1-based page number")
	limit := fs.Int("limit", 40, "page size")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	q := url.Values{}
	if v := strings.TrimSpace(*source); v != "" {
		q.Set("source", v)
	}
	if v := strings.TrimSpace(*category); v != "" {
		q.Set("category", v)
	}
	if v := strings.TrimSpace(*query); v != "" {
		q.Set("q", v)
	}
	q.Set("page", strconv.Itoa(*page))
	q.Set("limit", strconv.Itoa(*limit))
	data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/manga/library/favorites", q, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp sqlite.ListLocalMangaFavoritesResult
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	for _, it := range resp.Items {
		fmt.Fprintf(stdout, "%-10s %-8s %s", it.ComicID, it.SourceID, it.Title)
		if len(it.CategoryNames) > 0 {
			fmt.Fprintf(stdout, "  [%s]", strings.Join(it.CategoryNames, ", "))
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stdout, "page %d/%d, showing %d of %d (library total %d)\n",
		resp.Page, resp.Pages, len(resp.Items), resp.Total, resp.TotalAll)
	return nil
}

func cmdMangaCategorize(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga categorize", flag.ContinueOnError)
	source := fs.String("source", "", "source id")
	id := fs.String("id", "", "comic id")
	categories := fs.String("categories", "", "comma-separated category ids")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	src := strings.TrimSpace(*source)
	comicID := strings.TrimSpace(*id)
	if src == "" || comicID == "" {
		return errors.New("--source and --id are required")
	}
	ids := splitCSV(*categories)
	if len(ids) == 0 {
		return errors.New("--categories is required (comma-separated category ids)")
	}
	path := "/api/v1/manga/library/favorites/" + url.PathEscape(src) + "/" + url.PathEscape(comicID) + "/categories"
	data, _, err := cli.DoJSON(ctx, http.MethodPut, path, nil, map[string]any{"category_ids": ids})
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		Item sqlite.LocalMangaFavorite `json:"item"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	fmt.Fprintf(stdout, "%s now in %s\n", resp.Item.Title, strings.Join(resp.Item.CategoryNames, ", "))
	return nil
}

func cmdMangaSync(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga sync", flag.ContinueOnError)
	source := fs.String("source", "", "source id")
	mode := fs.String("mode", "incremental", "incremental|full")
	startPage := fs.Int("start-page", 1, "1-based start page")
	maxPages := fs.Int("max-pages", 0, "max pages to walk (0 = source default)")
	stopAfterKnown := fs.Int("stop-after-known", 10, "incremental watermark: stop after N already-known comics")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	src := strings.TrimSpace(*source)
	if src == "" {
		return errors.New("--source is required")
	}
	payload := map[string]any{
		"mode":             strings.ToLower(strings.TrimSpace(*mode)),
		"start_page":       *startPage,
		"max_pages":        *maxPages,
		"stop_after_known": *stopAfterKnown,
	}
	path := "/api/v1/manga/library/sync/" + url.PathEscape(src)
	data, _, err := cli.DoJSON(ctx, http.MethodPost, path, nil, payload)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		SourceID        string `json:"source_id"`
		Mode            string `json:"mode"`
		Imported        int    `json:"imported"`
		NewImported     int    `json:"new_imported"`
		SkippedExisting int    `json:"skipped_existing"`
		Failed          int    `json:"failed"`
		PagesFetched    int    `json:"pages_fetched"`
		TotalRemote     int    `json:"total_remote"`
		TotalLocal      int    `json:"total_local"`
		NextPage        int    `json:"next_page"`
		HasMore         bool   `json:"has_more"`
		StoppedReason   string `json:"stopped_reason"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	fmt.Fprintf(stdout, "synced %s (%s): imported %d new, %d total, skipped %d, failed %d\n",
		resp.SourceID, resp.Mode, resp.NewImported, resp.Imported, resp.SkippedExisting, resp.Failed)
	fmt.Fprintf(stdout, "  pages fetched %d, stopped=%s, next_page=%d, has_more=%t, local total %d\n",
		resp.PagesFetched, resp.StoppedReason, resp.NextPage, resp.HasMore, resp.TotalLocal)
	return nil
}

func cmdMangaDownload(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga download", flag.ContinueOnError)
	source := fs.String("source", "", "source id")
	comicID := fs.String("comic-id", "", "comic id")
	chapterID := fs.String("chapter-id", "", "chapter id")
	title := fs.String("title", "", "comic title (optional)")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	src := strings.TrimSpace(*source)
	cid := strings.TrimSpace(*comicID)
	chID := strings.TrimSpace(*chapterID)
	if src == "" || cid == "" || chID == "" {
		return errors.New("--source, --comic-id and --chapter-id are required")
	}
	payload := map[string]any{"comic_id": cid}
	if t := strings.TrimSpace(*title); t != "" {
		payload["comic_title"] = t
	}
	path := "/api/v1/manga/downloads/" + url.PathEscape(src) + "/" + url.PathEscape(chID)
	data, _, err := cli.DoJSON(ctx, http.MethodPost, path, nil, payload)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var job manga.DownloadJob
	if err := json.Unmarshal(data, &job); err != nil {
		return printResponse(stdout, data, false)
	}
	fmt.Fprintf(stdout, "job %s (%s): %d/%d failed=%d\n", job.JobID, job.Status, job.Done, job.Total, job.Failed)
	return nil
}

func cmdMangaDownloads(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("manga downloads", flag.ContinueOnError)
	jobID := fs.String("job-id", "", "poll a single download job")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	if id := strings.TrimSpace(*jobID); id != "" {
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/manga/download-jobs/"+url.PathEscape(id), nil, nil)
		if err != nil {
			return err
		}
		if *asJSON {
			return printResponse(stdout, data, true)
		}
		var job manga.DownloadJob
		if err := json.Unmarshal(data, &job); err != nil {
			return printResponse(stdout, data, false)
		}
		fmt.Fprintf(stdout, "job %s (%s): %d/%d failed=%d\n", job.JobID, job.Status, job.Done, job.Total, job.Failed)
		if job.Error != "" {
			fmt.Fprintf(stdout, "  error: %s\n", job.Error)
		}
		return nil
	}
	data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/manga/downloads", nil, nil)
	if err != nil {
		return err
	}
	if *asJSON {
		return printResponse(stdout, data, true)
	}
	var resp struct {
		Items      []manga.DownloadItem `json:"items"`
		ActiveJobs []manga.DownloadJob  `json:"active_jobs"`
		TotalBytes int64                `json:"total_bytes"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return printResponse(stdout, data, false)
	}
	for _, it := range resp.Items {
		fmt.Fprintf(stdout, "%-8s %-10s %-28s ch=%-10s %4d pages  %8d B\n",
			it.SourceID, it.ComicID, truncate(it.ComicTitle, 28), it.ChapterID, it.PageCount, it.Bytes)
	}
	for _, j := range resp.ActiveJobs {
		fmt.Fprintf(stdout, "job %s %s (%s) %d/%d\n", j.JobID, j.Status, j.ComicTitle, j.Done, j.Total)
	}
	fmt.Fprintf(stdout, "%d items, %d active jobs, %s total\n", len(resp.Items), len(resp.ActiveJobs), humanBytes(resp.TotalBytes))
	return nil
}

func printComicList(w io.Writer, items []manga.ComicSummary) {
	for _, it := range items {
		fmt.Fprintf(w, "%-10s %-8s %s", it.ID, it.SourceID, it.Title)
		if it.Author != "" {
			fmt.Fprintf(w, " — %s", it.Author)
		}
		if it.Rank > 0 {
			fmt.Fprintf(w, "  #%d", it.Rank)
		}
		fmt.Fprintln(w)
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + "B"
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%cB", float64(n)/float64(div), "KMGTPE"[exp])
}
