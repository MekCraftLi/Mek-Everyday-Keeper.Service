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
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/client"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/energy"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/mcp"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/rules"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/version"
	"gopkg.in/yaml.v3"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	baseURL := envOr("KEEPER_URL", "http://127.0.0.1:8780")
	token := os.Getenv("KEEPER_AUTH_TOKEN")
	if token == "" {
		token = loadDefaultTokenFromEnvFile()
	}

	// Extract global --url / --token flags appearing before subcommand.
	for len(args) > 0 {
		if args[0] == "--url" && len(args) > 1 {
			baseURL = args[1]
			args = args[2:]
			continue
		}
		if strings.HasPrefix(args[0], "--url=") {
			baseURL = strings.TrimPrefix(args[0], "--url=")
			args = args[1:]
			continue
		}
		if args[0] == "--token" && len(args) > 1 {
			token = args[1]
			args = args[2:]
			continue
		}
		if strings.HasPrefix(args[0], "--token=") {
			token = strings.TrimPrefix(args[0], "--token=")
			args = args[1:]
			continue
		}
		break
	}

	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printUsage(stdout)
		return 0
	}

	cli := client.New(baseURL, token)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var err error
	switch args[0] {
	case "version":
		err = cmdVersion(args[1:], stdout)
	case "status":
		err = cmdStatus(ctx, cli, args[1:], stdout)
	case "session":
		err = cmdSession(ctx, cli, args[1:], stdout)
	case "query":
		err = cmdQuery(ctx, cli, args[1:], stdout)
	case "journal":
		err = cmdJournal(ctx, cli, args[1:], stdout)
	case "annotate":
		err = cmdAnnotate(ctx, cli, args[1:], stdout)
	case "rules":
		err = cmdRules(ctx, cli, args[1:], stdout)
	case "asset":
		err = cmdAsset(ctx, cli, args[1:], stdout)
	case "archive":
		err = cmdArchive(ctx, cli, args[1:], stdout)
	case "manga":
		// Manga sync/download walk rate-limited upstreams, so give the whole family a
		// longer deadline than the shared 30s context above.
		mctx, mcancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer mcancel()
		err = cmdManga(mctx, cli, args[1:], stdout)
	case "watch":
		err = cmdWatch(cli, args[1:], stdout)
	case "migrate-power-meter":
		err = cmdMigratePowerMeter(ctx, args[1:], stdout)
	case "fleet":
		fctx, fcancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer fcancel()
		err = cmdFleet(fctx, cli, args[1:], stdout)
	case "storage":
		sctx, scancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer scancel()
		err = cmdStorage(sctx, cli, args[1:], stdout)
	case "env":
		ectx, ecancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer ecancel()
		err = cmdEnv(ectx, cli, args[1:], stdout)
	case "mcp":
		err = mcp.ServeStdio(context.Background(), cli, os.Stdin, stdout)
	default:
		err = fmt.Errorf("unknown subcommand %q", args[0])
	}

	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	return 0
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `keeper v%s — Everyday Keeper CLI

Usage:
  keeper [--url URL] [--token TOKEN] <command> [args]

Commands:
  version
  status [--json]
  session start|stop|backfill ...
  query summary|timeline|metrics|assets|links|entities ...
  journal add|list ...
  annotate <target_type> <target_id> --kind <kind> --content <text> [--by agent] [--json]
  rules apply [--from ...] [--to ...] [--rules-file path] [--dry-run] [--json]
  asset get|restore ...
  archive status|run ...
  manga schema|sources|categories|search|detail|favorites|categorize|sync|download|downloads ...
  fleet overview|nodes|services|domains|projects|toolchains|discovery|manifest|audit|watchdog|probe|sync-node|sync-domains|service|logs|net ...
  storage overview|list|put|get|backup|hygiene ...
  env list|show|use|run ...
  watch [--events window,idle,session,journal,asset] [--jsonl]
  migrate-power-meter --from <meter.db> --db <keeper.db> [--json]
  mcp
`, version.Version)
}

func cmdVersion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(stdout, map[string]string{
			"service": version.ServiceName,
			"version": version.Version,
		})
	}
	fmt.Fprintf(stdout, "keeper v%s\n", version.Version)
	return nil
}

func cmdStatus(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/status", nil, nil)
	if err != nil {
		return err
	}
	return printResponse(stdout, data, *asJSON)
}

func cmdSession(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper session start|stop|backfill")
	}
	switch args[0] {
	case "start":
		fs := flag.NewFlagSet("session start", flag.ContinueOnError)
		project := fs.String("project", "", "project name")
		tags := fs.String("tags", "", "comma-separated tags")
		note := fs.String("note", "", "optional note")
		asJSON := fs.Bool("json", false, "output JSON")
		rest := reorderFlags(args[1:])
		if err := fs.Parse(rest); err != nil {
			return err
		}
		title := strings.Join(fs.Args(), " ")
		if title == "" {
			return errors.New("session title is required")
		}
		payload := map[string]any{
			"title":   title,
			"project": *project,
			"tags":    splitCSV(*tags),
			"note":    *note,
			"source":  "cli",
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/sessions/start", nil, payload)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	case "stop":
		fs := flag.NewFlagSet("session stop", flag.ContinueOnError)
		note := fs.String("note", "", "closing note")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/sessions/stop", nil, map[string]any{"note": *note})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	case "backfill":
		fs := flag.NewFlagSet("session backfill", flag.ContinueOnError)
		startStr := fs.String("start", "", "start timestamp (ms or RFC3339)")
		endStr := fs.String("end", "", "end timestamp (ms or RFC3339)")
		title := fs.String("title", "", "session title")
		project := fs.String("project", "", "project name")
		tags := fs.String("tags", "", "comma-separated tags")
		note := fs.String("note", "", "note")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		startMs, err := parseCLITime(*startStr)
		if err != nil {
			return fmt.Errorf("invalid --start: %w", err)
		}
		endMs, err := parseCLITime(*endStr)
		if err != nil {
			return fmt.Errorf("invalid --end: %w", err)
		}
		payload := map[string]any{
			"title":    *title,
			"project":  *project,
			"tags":     splitCSV(*tags),
			"start_at": startMs,
			"end_at":   endMs,
			"note":     *note,
			"source":   "away_prompt",
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/sessions/backfill", nil, payload)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	default:
		return fmt.Errorf("unknown session subcommand %q", args[0])
	}
}

func cmdQuery(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper query summary|timeline|metrics|assets|links|entities")
	}
	switch args[0] {
	case "summary":
		fs := flag.NewFlagSet("query summary", flag.ContinueOnError)
		today := fs.Bool("today", false, "query today UTC")
		from := fs.String("from", "", "start time")
		to := fs.String("to", "", "end time")
		groupBy := fs.String("group-by", "process", "process|domain|project|hour")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := url.Values{}
		if *today {
			q.Set("from", "today")
			q.Set("to", "now")
		}
		if *from != "" {
			q.Set("from", *from)
		}
		if *to != "" {
			q.Set("to", *to)
		}
		q.Set("group_by", *groupBy)
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/query/summary", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "timeline":
		fs := flag.NewFlagSet("query timeline", flag.ContinueOnError)
		today := fs.Bool("today", false, "query today UTC")
		from := fs.String("from", "", "start time")
		to := fs.String("to", "", "end time")
		device := fs.String("device", "", "device id")
		mergeGap := fs.String("merge-gap", "60s", "merge gap duration")
		minDur := fs.String("min-duration", "5s", "minimum block duration")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := url.Values{}
		if *today {
			q.Set("from", "today")
			q.Set("to", "now")
		}
		if *from != "" {
			q.Set("from", *from)
		}
		if *to != "" {
			q.Set("to", *to)
		}
		if *device != "" {
			q.Set("device_id", *device)
		}
		q.Set("merge_gap_sec", *mergeGap)
		q.Set("min_duration_sec", *minDur)
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/query/timeline", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "metrics":
		fs := flag.NewFlagSet("query metrics", flag.ContinueOnError)
		device := fs.String("device", "", "device id")
		last := fs.String("last", "", "relative lookback e.g. 2h")
		from := fs.String("from", "", "start time")
		to := fs.String("to", "", "end time")
		step := fs.String("step", "60s", "aggregation bucket step")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(reorderFlags(args[1:])); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("metric name is required")
		}
		q := url.Values{}
		q.Set("metric", fs.Arg(0))
		if *device != "" {
			q.Set("device_id", *device)
		}
		if err := applyRangeOrLast(q, *from, *to, *last); err != nil {
			return err
		}
		q.Set("step", *step)
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/query/metrics", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "assets":
		fs := flag.NewFlagSet("query assets", flag.ContinueOnError)
		kind := fs.String("kind", "", "asset kind")
		tier := fs.String("tier", "", "storage tier")
		last := fs.String("last", "", "relative lookback e.g. 2h")
		from := fs.String("from", "", "start time")
		to := fs.String("to", "", "end time")
		limit := fs.Int("limit", 20, "max items")
		withAnn := fs.Bool("with-annotations", false, "include annotations")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := url.Values{}
		if *kind != "" {
			q.Set("kind", *kind)
		}
		if *tier != "" {
			q.Set("tier", *tier)
		}
		if err := applyRangeOrLast(q, *from, *to, *last); err != nil {
			return err
		}
		q.Set("limit", strconv.Itoa(*limit))
		if *withAnn {
			q.Set("with_annotations", "true")
		}
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/query/assets", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "links":
		fs := flag.NewFlagSet("query links", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(reorderFlags(args[1:])); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return errors.New("usage: keeper query links <target_type> <target_id> [--json]")
		}
		q := url.Values{}
		q.Set("target_type", fs.Arg(0))
		q.Set("target_id", fs.Arg(1))
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/query/links", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)

	case "entities":
		fs := flag.NewFlagSet("query entities", flag.ContinueOnError)
		kind := fs.String("kind", "", "entity kind")
		qStr := fs.String("q", "", "substring search")
		limit := fs.Int("limit", 50, "max items")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := url.Values{}
		if *kind != "" {
			q.Set("kind", *kind)
		}
		if *qStr != "" {
			q.Set("q", *qStr)
		}
		q.Set("limit", strconv.Itoa(*limit))
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/query/entities", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	default:
		return fmt.Errorf("unknown query subcommand %q", args[0])
	}
}

func cmdJournal(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper journal add|list")
	}
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("journal add", flag.ContinueOnError)
		title := fs.String("title", "", "entry title")
		filePath := fs.String("file", "", "markdown file path")
		body := fs.String("body", "", "inline markdown body")
		tags := fs.String("tags", "", "comma-separated tags")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		content := *body
		if *filePath != "" {
			raw, err := os.ReadFile(*filePath)
			if err != nil {
				return err
			}
			content = string(raw)
		}
		if strings.TrimSpace(content) == "" {
			return errors.New("--file or --body is required")
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/journal", nil, map[string]any{
			"title":   *title,
			"body_md": content,
			"tags":    splitCSV(*tags),
		})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	case "list":
		fs := flag.NewFlagSet("journal list", flag.ContinueOnError)
		from := fs.String("from", "", "start time")
		to := fs.String("to", "", "end time")
		limit := fs.Int("limit", 20, "limit")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		q := url.Values{}
		if *from != "" {
			q.Set("from", *from)
		}
		if *to != "" {
			q.Set("to", *to)
		}
		q.Set("limit", strconv.Itoa(*limit))
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/journal", q, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	default:
		return fmt.Errorf("unknown journal subcommand %q", args[0])
	}
}

func cmdAnnotate(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("annotate", flag.ContinueOnError)
	kind := fs.String("kind", "", "annotation kind")
	content := fs.String("content", "", "annotation content")
	by := fs.String("by", "agent", "creator")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(reorderFlags(args)); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return errors.New("usage: keeper annotate <target_type> <target_id> --kind <kind> --content <text>")
	}
	data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/annotations", nil, map[string]any{
		"target_type": fs.Arg(0),
		"target_id":   fs.Arg(1),
		"kind":        *kind,
		"content":     *content,
		"created_by":  *by,
	})
	if err != nil {
		return err
	}
	return printResponse(stdout, data, *asJSON)
}

func cmdRules(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "apply" {
		return errors.New("usage: keeper rules apply [--from ...] [--to ...] [--rules-file path] [--dry-run] [--json]")
	}
	fs := flag.NewFlagSet("rules apply", flag.ContinueOnError)
	from := fs.String("from", "today", "start time")
	to := fs.String("to", "now", "end time")
	rulesFile := fs.String("rules-file", "", "optional YAML rules file")
	dryRun := fs.Bool("dry-run", false, "preview only")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	fromMs, err := parseCLITime(*from)
	if err != nil {
		return err
	}
	toMs, err := parseCLITime(*to)
	if err != nil {
		return err
	}
	payload := map[string]any{
		"from":    fromMs,
		"to":      toMs,
		"dry_run": *dryRun,
	}
	if *rulesFile != "" {
		raw, err := os.ReadFile(*rulesFile)
		if err != nil {
			return err
		}
		var rs rules.RuleSet
		if err := yaml.Unmarshal(raw, &rs); err != nil {
			return err
		}
		payload["rules"] = rs.Rules
	}
	data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/rules/apply", nil, payload)
	if err != nil {
		return err
	}
	return printResponse(stdout, data, *asJSON)
}

func cmdAsset(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper asset get|restore ...")
	}
	switch args[0] {
	case "get":
		fs := flag.NewFlagSet("asset get", flag.ContinueOnError)
		outPath := fs.String("out", "", "output file path")
		thumb := fs.Bool("thumb", false, "request thumbnail")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(reorderFlags(args[1:])); err != nil {
			return err
		}
		if fs.NArg() < 1 || *outPath == "" {
			return errors.New("asset id and --out path are required")
		}
		q := url.Values{}
		if *thumb {
			q.Set("thumb", "1")
		}
		n, sha, err := cli.DownloadToFile(ctx, "/api/v1/assets/"+fs.Arg(0), q, *outPath)
		if err != nil {
			return err
		}
		if *asJSON {
			return writePrettyJSON(stdout, map[string]any{
				"id":         fs.Arg(0),
				"out":        *outPath,
				"size_bytes": n,
				"sha256":     sha,
			})
		}
		fmt.Fprintf(stdout, "saved %s (%d bytes)\n", *outPath, n)
		return nil
	case "restore":
		fs := flag.NewFlagSet("asset restore", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(reorderFlags(args[1:])); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: keeper asset restore <id> [--json]")
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/assets/"+fs.Arg(0)+"/restore", nil, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	default:
		return fmt.Errorf("unknown asset subcommand %q", args[0])
	}
}

func cmdArchive(ctx context.Context, cli *client.Client, args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: keeper archive status|run ...")
	}
	switch args[0] {
	case "status":
		fs := flag.NewFlagSet("archive status", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodGet, "/api/v1/archive/status", nil, nil)
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	case "run":
		fs := flag.NewFlagSet("archive run", flag.ContinueOnError)
		tier := fs.String("tier", "cold", "warm|cold")
		olderDays := fs.Int("older-than-days", 90, "archive assets older than N days (0 = all)")
		limit := fs.Int("limit", 100, "max assets per run")
		dryRun := fs.Bool("dry-run", false, "preview only")
		asJSON := fs.Bool("json", false, "output JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		data, _, err := cli.DoJSON(ctx, http.MethodPost, "/api/v1/archive/run", nil, map[string]any{
			"tier":            *tier,
			"older_than_days": *olderDays,
			"limit":           *limit,
			"dry_run":         *dryRun,
		})
		if err != nil {
			return err
		}
		return printResponse(stdout, data, *asJSON)
	default:
		return fmt.Errorf("unknown archive subcommand %q", args[0])
	}
}

func cmdWatch(cli *client.Client, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	evFilter := fs.String("events", "", "comma-separated event types")
	_ = fs.Bool("jsonl", true, "stream NDJSON lines")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return cli.StreamWatch(context.Background(), *evFilter, stdout)
}

func cmdMigratePowerMeter(ctx context.Context, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("migrate-power-meter", flag.ContinueOnError)
	fromDB := fs.String("from", "", "source power-meter meter.db path")
	targetDB := fs.String("db", "./data/keeper.db", "target keeper.db path")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*fromDB) == "" {
		return errors.New("usage: keeper migrate-power-meter --from <meter.db> --db <keeper.db>")
	}
	db, err := sqlite.Open(*targetDB)
	if err != nil {
		return err
	}
	defer db.Close()
	rep, err := energy.MigrateFromPowerMeterDB(ctx, *fromDB, db.Write())
	if err != nil {
		return err
	}
	if *asJSON {
		return writePrettyJSON(stdout, rep)
	}
	fmt.Fprintf(stdout, "migrated meter=%d ac=%d alerts=%d\n", rep.MeterSamplesImported, rep.AcSamplesImported, rep.AlertsImported)
	return nil
}

func applyRangeOrLast(q url.Values, from, to, last string) error {
	if last != "" {
		d, err := time.ParseDuration(last)
		if err != nil {
			return fmt.Errorf("invalid --last duration %q: %w", last, err)
		}
		now := time.Now().UTC()
		q.Set("from", strconv.FormatInt(now.Add(-d).UnixMilli(), 10))
		q.Set("to", strconv.FormatInt(now.UnixMilli(), 10))
		return nil
	}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	return nil
}

func parseCLITime(raw string) (int64, error) {
	now := time.Now().UTC()
	if strings.EqualFold(raw, "now") {
		return now.UnixMilli(), nil
	}
	if strings.EqualFold(raw, "today") {
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).UnixMilli(), nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		if n > 0 && n < 10_000_000_000 {
			return n * 1000, nil
		}
		return n, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().UnixMilli(), nil
		}
	}
	return 0, fmt.Errorf("unrecognized time %q", raw)
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// reorderFlags moves --flag args before positional args so Go's stdlib flag.FlagSet parses mixed orders cleanly.
func reorderFlags(args []string) []string {
	var flags, pos []string
	boolFlags := map[string]bool{
		"--json": true, "-json": true, "--jsonl": true, "--today": true,
		"--dry-run": true, "--with-annotations": true, "--thumb": true,
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && !boolFlags[a] && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			pos = append(pos, a)
		}
	}
	return append(flags, pos...)
}

func printResponse(w io.Writer, raw []byte, asJSON bool) error {
	if asJSON {
		var parsed any
		if err := json.Unmarshal(raw, &parsed); err == nil {
			return writePrettyJSON(w, parsed)
		}
	}
	_, err := fmt.Fprintln(w, strings.TrimSpace(string(raw)))
	return err
}

func writePrettyJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
