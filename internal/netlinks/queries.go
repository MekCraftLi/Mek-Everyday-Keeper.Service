package netlinks

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func ParseSeriesRange(raw string) SeriesRange {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1h":
		return SeriesRange{Key: "1h", DurationSec: 3600, BucketSec: 60}
	case "6h":
		return SeriesRange{Key: "6h", DurationSec: 6 * 3600, BucketSec: 120}
	case "7d":
		return SeriesRange{Key: "7d", DurationSec: 7 * daySeconds, BucketSec: 1800}
	default:
		return SeriesRange{Key: "24h", DurationSec: daySeconds, BucketSec: 300}
	}
}

var defaultLinkVisuals = map[string]struct {
	Name      string
	ShortName string
	Color     string
}{
	"fastp2p":   {Name: "FastP2P IPv4 直连", ShortName: "FastP2P", Color: "#10b981"},
	"tailscale": {Name: "Tailscale IPv6 直连", ShortName: "Tailscale", Color: "#6366f1"},
	"sakurafrp": {Name: "SakuraFRP WireGuard", ShortName: "SakuraFRP", Color: "#f59e0b"},
	"relay":     {Name: "公网中继 WireGuard", ShortName: "Relay", Color: "#8b5cf6"},
}

func fallbackLinkVisual(id string) (string, string, string) {
	if v, ok := defaultLinkVisuals[id]; ok {
		return v.Name, v.ShortName, v.Color
	}
	return id, id, "#6366f1"
}

func baseTimestamp(snap *Snapshot, now time.Time) int64 {
	if snap != nil && snap.UpdatedTS > 0 {
		return snap.UpdatedTS
	}
	return now.Unix()
}

func nonNilFloatSlice(in []float64) []float64 {
	if in == nil {
		return []float64{}
	}
	return in
}

func mbpsOrNil(bps sql.NullFloat64) *float64 {
	if !bps.Valid {
		return nil
	}
	v := roundTo(bps.Float64/1e6, 3)
	return &v
}

func benchAttainment(bench *Bench, capMbps float64, tx bool) *float64 {
	if bench == nil || capMbps <= 0 {
		return nil
	}
	var measured *float64
	if tx {
		measured = bench.TxMbps
	} else {
		measured = bench.RxMbps
	}
	if measured == nil {
		return nil
	}
	pct := roundTo(*measured/capMbps*100, 1)
	return &pct
}

func scanBenchRow(scanner rowScanner) (*Bench, error) {
	var (
		b         Bench
		duration  int
		tx, rx    sql.NullFloat64
		retrans   sql.NullInt64
		jitter    sql.NullFloat64
		rtt       sql.NullFloat64
		okVal     int
		errorText string
	)
	if err := scanner.Scan(&b.TS, &duration, &tx, &rx, &retrans, &jitter, &rtt, &okVal, &errorText); err != nil {
		return nil, err
	}
	b.DurationSec = duration
	b.TxMbps = nullableFloat(tx, 2)
	b.RxMbps = nullableFloat(rx, 2)
	if retrans.Valid {
		v := retrans.Int64
		b.Retransmits = &v
	}
	b.JitterMs = nullableFloat(jitter, 2)
	b.RTTMs = nullableFloat(rtt, 2)
	b.OK = okVal != 0
	b.Error = errorText
	return &b, nil
}

func queryLatestBench(ctx context.Context, db *sql.DB, linkID string) *Bench {
	if db == nil {
		return nil
	}
	row := db.QueryRowContext(ctx, `
		SELECT ts, duration_sec, tx_mbps, rx_mbps, retransmits, jitter_ms, rtt_ms, ok, COALESCE(error, '')
		FROM bench_runs
		WHERE link_id = ?
		ORDER BY ok DESC, ts DESC, id DESC
		LIMIT 1`, linkID)
	bench, err := scanBenchRow(row)
	if err != nil {
		return nil
	}
	return bench
}

func querySparkline(ctx context.Context, db *sql.DB, linkID string, since int64, column string) []float64 {
	if column != "icmp_rtt_ms" && column != "tcp_rtt_ms" {
		return []float64{}
	}
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`
		SELECT %s FROM probe_samples
		WHERE link_id = ? AND ts >= ? AND %s IS NOT NULL
		ORDER BY ts DESC, id DESC LIMIT 40`, column, column), linkID, since)
	if err != nil {
		return []float64{}
	}
	defer rows.Close()
	vals := make([]float64, 0, 40)
	for rows.Next() {
		var v float64
		if err := rows.Scan(&v); err == nil {
			vals = append(vals, roundTo(v, 2))
		}
	}
	for i, j := 0, len(vals)-1; i < j; i, j = i+1, j-1 {
		vals[i], vals[j] = vals[j], vals[i]
	}
	return vals
}

func queryLinkStats(ctx context.Context, db *sql.DB, linkID string, baseTS int64) LinkStats {
	stats := LinkStats{SparklineRTT: []float64{}}
	if db == nil {
		return stats
	}
	since := baseTS - daySeconds
	var (
		count  int
		upPct  sql.NullFloat64
		avgRTT sql.NullFloat64
		p95    sql.NullFloat64
		loss   sql.NullFloat64
	)
	err := db.QueryRowContext(ctx, `
		SELECT COUNT(*), AVG(up) * 100, AVG(icmp_rtt_ms), AVG(icmp_p95_ms), AVG(loss_pct)
		FROM probe_samples
		WHERE link_id = ? AND ts >= ?`, linkID, since).Scan(&count, &upPct, &avgRTT, &p95, &loss)
	if err == nil {
		stats.SampleCount24h = count
		stats.Uptime24hPct = nullableFloat(upPct, 2)
		stats.AvgRTT24hMs = nullableFloat(avgRTT, 2)
		stats.P95RTT24hMs = nullableFloat(p95, 2)
		stats.AvgLoss24hPct = nullableFloat(loss, 2)
		stats.SparklineRTT = querySparkline(ctx, db, linkID, since, "icmp_rtt_ms")
		if len(stats.SparklineRTT) == 0 {
			stats.SparklineRTT = querySparkline(ctx, db, linkID, since, "tcp_rtt_ms")
		}
	}
	stats.LatestBench = queryLatestBench(ctx, db, linkID)
	return stats
}

func querySeriesPoints(ctx context.Context, db *sql.DB, linkID string, fromTS, toTS, bucketSec int64) ([]SeriesPoint, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT (ts / ?) * ? AS bucket,
		       AVG(icmp_rtt_ms), AVG(tcp_rtt_ms), AVG(icmp_p95_ms), AVG(icmp_jitter_ms),
		       AVG(loss_pct), AVG(rx_bps), AVG(tx_bps), AVG(up)
		FROM probe_samples
		WHERE link_id = ? AND ts >= ? AND ts <= ?
		GROUP BY bucket
		ORDER BY bucket ASC`, bucketSec, bucketSec, linkID, fromTS, toTS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	points := make([]SeriesPoint, 0)
	for rows.Next() {
		var (
			bucket                    int64
			icmp, tcp, p95, jitter    sql.NullFloat64
			loss, rxBps, txBps, upAvg sql.NullFloat64
		)
		if err := rows.Scan(&bucket, &icmp, &tcp, &p95, &jitter, &loss, &rxBps, &txBps, &upAvg); err != nil {
			return nil, err
		}
		pt := SeriesPoint{
			TS:         bucket,
			ICMPRTTMs:  nullableFloat(icmp, 2),
			TCPRTTMs:   nullableFloat(tcp, 2),
			ICMPP95Ms:  nullableFloat(p95, 2),
			ICMPJitter: nullableFloat(jitter, 2),
			LossPct:    nullableFloat(loss, 2),
			RxMbps:     mbpsOrNil(rxBps),
			TxMbps:     mbpsOrNil(txBps),
		}
		if upAvg.Valid {
			pt.Up = roundTo(upAvg.Float64, 3)
		}
		points = append(points, pt)
	}
	return points, rows.Err()
}

// GetOverview returns combined live snapshot + 24h SQLite link statistics.
func (st *Store) GetOverview(ctx context.Context, dir string, now time.Time) OverviewResponse {
	snap, snapErr := ReadSnapshot(dir)
	db, dbErr := st.OpenReadOnly(dir)

	resp := OverviewResponse{
		Available:         snap != nil || db != nil,
		DataDir:           dir,
		SnapshotAvailable: snap != nil,
		DBAvailable:       db != nil,
		Meta:              map[string]any{},
		IPv6Route:         map[string]any{},
		Audit:             []AuditCheck{},
		Links:             []LinkOverview{},
		Summary:           Summary{},
	}
	if snap == nil && db == nil {
		switch {
		case snapErr != nil && !os.IsNotExist(snapErr):
			resp.Error = snapErr.Error()
		case dbErr != nil && !os.IsNotExist(dbErr):
			resp.Error = dbErr.Error()
		}
	}

	baseTS := baseTimestamp(snap, now)
	if snap != nil {
		resp.UpdatedAt = snap.UpdatedAt
		resp.UpdatedTS = snap.UpdatedTS
		resp.Meta = snap.Meta
		resp.ActiveDefaultLink = snap.ActiveDefaultLink
		resp.IPv6Route = snap.IPv6Route
		resp.Audit = snap.Audit

		online := 0
		capSum := 0.0
		var best *float64
		updateBest := func(v *float64) {
			if v == nil {
				return
			}
			if best == nil || *v < *best {
				rv := roundTo(*v, 2)
				best = &rv
			}
		}

		for _, link := range snap.Links {
			if link.StationService == nil {
				link.StationService = []string{}
			}
			ov := LinkOverview{
				Link:      link,
				LinkStats: queryLinkStats(ctx, db, link.ID, baseTS),
			}
			ov.SparklineRTT = nonNilFloatSlice(ov.SparklineRTT)
			if ov.Live.Up == 1 {
				online++
				updateBest(ov.Live.ICMPRTTMs)
			}
			capSum += link.BandwidthMbps
			resp.Links = append(resp.Links, ov)
		}
		if best == nil {
			for i := range resp.Links {
				updateBest(resp.Links[i].Live.ICMPRTTMs)
			}
		}
		if best == nil {
			for i := range resp.Links {
				if resp.Links[i].Live.Up == 1 {
					updateBest(resp.Links[i].Live.TCPRTTMs)
				}
			}
		}
		resp.Summary = Summary{
			OnlineCount:       online,
			TotalCount:        len(resp.Links),
			BestRTTMs:         best,
			AggregateCapMbps:  roundTo(capSum, 2),
			ActiveDefaultLink: snap.ActiveDefaultLink,
		}
	}
	return resp
}

// GetSeries returns bucketed time series for all known links across rawRange.
func (st *Store) GetSeries(ctx context.Context, dir, rawRange string, now time.Time) SeriesResponse {
	rng := ParseSeriesRange(rawRange)
	snap, _ := ReadSnapshot(dir)
	baseTS := baseTimestamp(snap, now)
	fromTS := baseTS - rng.DurationSec
	db, _ := st.OpenReadOnly(dir)

	metas := make([]SeriesLink, 0)
	seen := map[string]bool{}
	if snap != nil {
		for _, link := range snap.Links {
			seen[link.ID] = true
			metas = append(metas, SeriesLink{
				LinkID:    link.ID,
				Name:      link.Name,
				ShortName: link.ShortName,
				Color:     link.Color,
				Priority:  link.Priority,
			})
		}
	}
	if db != nil {
		rows, err := db.QueryContext(ctx, `
			SELECT DISTINCT link_id FROM probe_samples
			WHERE ts >= ? AND ts <= ?
			ORDER BY link_id`, fromTS, baseTS)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil || id == "" || seen[id] {
					continue
				}
				seen[id] = true
				name, short, color := fallbackLinkVisual(id)
				metas = append(metas, SeriesLink{
					LinkID:    id,
					Name:      name,
					ShortName: short,
					Color:     color,
				})
			}
		}
	}

	links := make([]SeriesLink, 0, len(metas))
	for _, meta := range metas {
		points := []SeriesPoint{}
		if db != nil {
			if pts, err := querySeriesPoints(ctx, db, meta.LinkID, fromTS, baseTS, rng.BucketSec); err == nil {
				points = pts
			}
		}
		meta.Points = points
		links = append(links, meta)
	}
	return SeriesResponse{
		Available: db != nil || snap != nil,
		Range:     rng.Key,
		BucketSec: rng.BucketSec,
		FromTS:    fromTS,
		ToTS:      baseTS,
		Links:     links,
	}
}

// GetBenchmarks returns latest per-link iperf3 benchmarks and recent history runs.
func (st *Store) GetBenchmarks(ctx context.Context, dir string, limit int) BenchmarksResponse {
	if limit > 500 {
		limit = 500
	}
	snap, _ := ReadSnapshot(dir)
	db, _ := st.OpenReadOnly(dir)

	nameByID := map[string]string{}
	links := make([]BenchLink, 0)
	if snap != nil {
		for _, link := range snap.Links {
			nameByID[link.ID] = link.ShortName
			if nameByID[link.ID] == "" {
				nameByID[link.ID] = link.Name
			}
			latest := queryLatestBench(ctx, db, link.ID)
			links = append(links, BenchLink{
				LinkID:        link.ID,
				Name:          link.Name,
				ShortName:     link.ShortName,
				Priority:      link.Priority,
				Color:         link.Color,
				BandwidthMbps: link.BandwidthMbps,
				Latest:        latest,
				TxPct:         benchAttainment(latest, link.BandwidthMbps, true),
				RxPct:         benchAttainment(latest, link.BandwidthMbps, false),
			})
		}
	} else if db != nil {
		rows, err := db.QueryContext(ctx, `SELECT DISTINCT link_id FROM bench_runs ORDER BY link_id`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil || id == "" {
					continue
				}
				name, short, color := fallbackLinkVisual(id)
				nameByID[id] = short
				latest := queryLatestBench(ctx, db, id)
				links = append(links, BenchLink{
					LinkID:    id,
					Name:      name,
					ShortName: short,
					Color:     color,
					Latest:    latest,
				})
			}
		}
	}

	runs := make([]BenchRun, 0)
	if db != nil {
		rows, err := db.QueryContext(ctx, `
			SELECT id, ts, link_id, duration_sec, tx_mbps, rx_mbps, retransmits, jitter_ms, rtt_ms, ok, COALESCE(error, '')
			FROM bench_runs
			ORDER BY ts DESC, id DESC
			LIMIT ?`, limit)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var (
					run       BenchRun
					duration  int
					tx, rx    sql.NullFloat64
					retrans   sql.NullInt64
					jitter    sql.NullFloat64
					rtt       sql.NullFloat64
					okVal     int
					errorText string
				)
				if err := rows.Scan(&run.ID, &run.TS, &run.LinkID, &duration, &tx, &rx, &retrans, &jitter, &rtt, &okVal, &errorText); err != nil {
					continue
				}
				run.DurationSec = duration
				run.TxMbps = nullableFloat(tx, 2)
				run.RxMbps = nullableFloat(rx, 2)
				if retrans.Valid {
					v := retrans.Int64
					run.Retransmits = &v
				}
				run.JitterMs = nullableFloat(jitter, 2)
				run.RTTMs = nullableFloat(rtt, 2)
				run.OK = okVal != 0
				run.Error = errorText
				run.LinkName = nameByID[run.LinkID]
				runs = append(runs, run)
			}
		}
	}
	return BenchmarksResponse{
		Available: db != nil || snap != nil,
		Links:     links,
		Runs:      runs,
		Limit:     limit,
	}
}

// GetEvents returns recent mek-net state-change and anomaly events.
func (st *Store) GetEvents(ctx context.Context, dir string, limit int) EventsResponse {
	if limit > 500 {
		limit = 500
	}
	snap, _ := ReadSnapshot(dir)
	db, _ := st.OpenReadOnly(dir)

	linkNames := map[string]string{}
	if snap != nil {
		for _, link := range snap.Links {
			name := link.ShortName
			if name == "" {
				name = link.Name
			}
			linkNames[link.ID] = name
		}
	}

	events := make([]Event, 0)
	if db != nil {
		rows, err := db.QueryContext(ctx, `
			SELECT id, ts, level, link_id, category, message, COALESCE(detail_json, '{}')
			FROM events
			ORDER BY ts DESC, id DESC
			LIMIT ?`, limit)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var (
					ev     Event
					detail string
				)
				if err := rows.Scan(&ev.ID, &ev.TS, &ev.Level, &ev.LinkID, &ev.Category, &ev.Message, &detail); err != nil {
					continue
				}
				ev.Detail = map[string]any{}
				if strings.TrimSpace(detail) != "" {
					var parsed map[string]any
					if err := json.Unmarshal([]byte(detail), &parsed); err == nil && parsed != nil {
						ev.Detail = parsed
					}
				}
				ev.LinkName = linkNames[ev.LinkID]
				events = append(events, ev)
			}
		}
	}
	return EventsResponse{
		Available: db != nil,
		Events:    events,
		Limit:     limit,
	}
}

// GetDiagnostics lists diagnostic JSON reports under dir/diag and loads the newest valid one.
func GetDiagnostics(dir string) DiagResponse {
	diagDir := filepath.Join(dir, "diag")
	resp := DiagResponse{
		Available: false,
		Latest:    nil,
		Files:     []DiagFile{},
	}

	entries, err := os.ReadDir(diagDir)
	if err != nil {
		return resp
	}
	files := make([]DiagFile, 0)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "diag-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, DiagFile{
			Name:       name,
			SizeBytes:  info.Size(),
			ModifiedTS: info.ModTime().Unix(),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name > files[j].Name })
	resp.Files = files

	for _, f := range files {
		fullPath := filepath.Join(diagDir, f.Name)
		info, err := os.Stat(fullPath)
		if err != nil || info.Size() > 8*1024*1024 {
			continue
		}
		b, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(b, &doc); err != nil || doc == nil {
			continue
		}
		resp.Available = true
		resp.LatestFile = f.Name
		resp.Latest = doc
		break
	}
	return resp
}
