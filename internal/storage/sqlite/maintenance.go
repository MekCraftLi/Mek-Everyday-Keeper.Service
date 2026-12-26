package sqlite

import (
	"context"
	"fmt"
	"log"
	"time"
)

const (
	Bucket5mMs     int64 = 300_000
	Bucket1hMs     int64 = 3_600_000
	deleteBatchMax       = 50_000
	msPerDay       int64 = 86_400_000
	secPerDay      int64 = 86_400
)

// MaintenancePolicy controls tiered metric rollup, raw_json trimming, and incremental vacuum.
type MaintenancePolicy struct {
	RawMetricRetentionDays     int
	Rollup5mRetentionDays      int
	EnergyRawJSONRetentionDays int
	IncrementalVacuumPages     int
	Interval                   time.Duration
}

// DefaultMaintenancePolicy returns production-safe retention defaults.
func DefaultMaintenancePolicy() MaintenancePolicy {
	return MaintenancePolicy{
		RawMetricRetentionDays:     14,
		Rollup5mRetentionDays:      90,
		EnergyRawJSONRetentionDays: 7,
		IncrementalVacuumPages:     512,
		Interval:                   12 * time.Hour,
	}
}

func (p MaintenancePolicy) normalize() MaintenancePolicy {
	if p.RawMetricRetentionDays <= 0 {
		p.RawMetricRetentionDays = 14
	}
	if p.Rollup5mRetentionDays <= 0 {
		p.Rollup5mRetentionDays = 90
	}
	if p.EnergyRawJSONRetentionDays <= 0 {
		p.EnergyRawJSONRetentionDays = 7
	}
	if p.IncrementalVacuumPages <= 0 {
		p.IncrementalVacuumPages = 512
	}
	if p.Interval <= 0 {
		p.Interval = 12 * time.Hour
	}
	return p
}

// MaintenanceReport summarizes rows affected by a single maintenance pass.
type MaintenanceReport struct {
	Rollup5mInserted int64 `json:"rollup_5m_inserted"`
	RawMetricsPruned int64 `json:"raw_metrics_pruned"`
	Rollup1hInserted int64 `json:"rollup_1h_inserted"`
	Rollup5mPruned   int64 `json:"rollup_5m_pruned"`
	AcRawTrimmed     int64 `json:"ac_raw_trimmed"`
	MeterRawTrimmed  int64 `json:"meter_raw_trimmed"`
	WeatherRawTrim   int64 `json:"weather_raw_trimmed"`
}

// RunMaintenance executes idempotent rollup, batched pruning, raw_json trimming, and incremental vacuum.
func (db *DB) RunMaintenance(ctx context.Context, policy MaintenancePolicy) (MaintenanceReport, error) {
	return db.RunMaintenanceAt(ctx, policy, time.Now().UTC())
}

// RunMaintenanceAt executes maintenance relative to now (deterministic for testing).
func (db *DB) RunMaintenanceAt(ctx context.Context, policy MaintenancePolicy, now time.Time) (MaintenanceReport, error) {
	p := policy.normalize()
	var rep MaintenanceReport

	rawCutoffMs := now.UnixMilli() - int64(p.RawMetricRetentionDays)*msPerDay
	// Align cutoff down to full 5-minute bucket so partial buckets are never prematurely deleted.
	rawCutoffMs = (rawCutoffMs / Bucket5mMs) * Bucket5mMs

	// 1) Roll up raw metric_samples older than rawCutoffMs into 5-minute buckets.
	res, err := db.writeDB.ExecContext(ctx, `
		INSERT INTO metric_samples_rollup (
			device_id, metric, bucket_ts, bucket_ms, min_val, max_val, avg_val, sample_cnt
		)
		SELECT
			device_id,
			metric,
			(ts / ?) * ? AS bucket_ts,
			?,
			MIN(value),
			MAX(value),
			AVG(value),
			COUNT(1)
		FROM metric_samples
		WHERE ts < ?
		GROUP BY device_id, metric, bucket_ts
		ON CONFLICT(device_id, metric, bucket_ms, bucket_ts) DO UPDATE SET
			min_val    = MIN(metric_samples_rollup.min_val, excluded.min_val),
			max_val    = MAX(metric_samples_rollup.max_val, excluded.max_val),
			avg_val    = ((metric_samples_rollup.avg_val * metric_samples_rollup.sample_cnt) + (excluded.avg_val * excluded.sample_cnt)) / (metric_samples_rollup.sample_cnt + excluded.sample_cnt),
			sample_cnt = metric_samples_rollup.sample_cnt + excluded.sample_cnt
	`, Bucket5mMs, Bucket5mMs, Bucket5mMs, rawCutoffMs)
	if err != nil {
		return rep, fmt.Errorf("rollup 5m metrics: %w", err)
	}
	rep.Rollup5mInserted, _ = res.RowsAffected()

	// 2) Delete raw metric_samples older than rawCutoffMs in bounded batches to avoid blocking writers.
	for {
		delRes, err := db.writeDB.ExecContext(ctx, `
			DELETE FROM metric_samples
			WHERE (device_id, metric, ts) IN (
				SELECT device_id, metric, ts FROM metric_samples
				WHERE ts < ?
				LIMIT ?
			)
		`, rawCutoffMs, deleteBatchMax)
		if err != nil {
			return rep, fmt.Errorf("prune raw metrics: %w", err)
		}
		n, _ := delRes.RowsAffected()
		rep.RawMetricsPruned += n
		if n < deleteBatchMax || ctx.Err() != nil {
			break
		}
	}

	// 3) Roll up 5-minute buckets older than Rollup5mRetentionDays into 1-hour buckets.
	rollup5mCutoffMs := now.UnixMilli() - int64(p.Rollup5mRetentionDays)*msPerDay
	rollup5mCutoffMs = (rollup5mCutoffMs / Bucket1hMs) * Bucket1hMs

	res, err = db.writeDB.ExecContext(ctx, `
		INSERT INTO metric_samples_rollup (
			device_id, metric, bucket_ts, bucket_ms, min_val, max_val, avg_val, sample_cnt
		)
		SELECT
			device_id,
			metric,
			(bucket_ts / ?) * ? AS h_ts,
			?,
			MIN(min_val),
			MAX(max_val),
			SUM(avg_val * sample_cnt) / SUM(sample_cnt),
			SUM(sample_cnt)
		FROM metric_samples_rollup
		WHERE bucket_ms = ? AND bucket_ts < ?
		GROUP BY device_id, metric, h_ts
		ON CONFLICT(device_id, metric, bucket_ms, bucket_ts) DO UPDATE SET
			min_val    = MIN(metric_samples_rollup.min_val, excluded.min_val),
			max_val    = MAX(metric_samples_rollup.max_val, excluded.max_val),
			avg_val    = ((metric_samples_rollup.avg_val * metric_samples_rollup.sample_cnt) + (excluded.avg_val * excluded.sample_cnt)) / (metric_samples_rollup.sample_cnt + excluded.sample_cnt),
			sample_cnt = metric_samples_rollup.sample_cnt + excluded.sample_cnt
	`, Bucket1hMs, Bucket1hMs, Bucket1hMs, Bucket5mMs, rollup5mCutoffMs)
	if err != nil {
		return rep, fmt.Errorf("rollup 1h metrics: %w", err)
	}
	rep.Rollup1hInserted, _ = res.RowsAffected()

	del5mRes, err := db.writeDB.ExecContext(ctx, `
		DELETE FROM metric_samples_rollup
		WHERE bucket_ms = ? AND bucket_ts < ?
	`, Bucket5mMs, rollup5mCutoffMs)
	if err != nil {
		return rep, fmt.Errorf("prune 5m rollup: %w", err)
	}
	rep.Rollup5mPruned, _ = del5mRes.RowsAffected()

	// 4) Trim energy raw_json older than EnergyRawJSONRetentionDays, always keeping the latest row per table.
	energyCutoffSec := now.Unix() - int64(p.EnergyRawJSONRetentionDays)*secPerDay
	for _, item := range []struct {
		table string
		dst   *int64
	}{
		{"energy_ac_samples", &rep.AcRawTrimmed},
		{"energy_meter_samples", &rep.MeterRawTrimmed},
		{"energy_weather_samples", &rep.WeatherRawTrim},
	} {
		q := fmt.Sprintf(`
			UPDATE %s
			SET raw_json = NULL
			WHERE raw_json IS NOT NULL
			  AND ts < ?
			  AND id < (SELECT COALESCE(MAX(id), 0) FROM %s)
		`, item.table, item.table)
		uRes, err := db.writeDB.ExecContext(ctx, q, energyCutoffSec)
		if err != nil {
			return rep, fmt.Errorf("trim %s raw_json: %w", item.table, err)
		}
		*item.dst, _ = uRes.RowsAffected()
	}

	// 5) Reclaim freed pages incrementally and refresh planner stats.
	_, _ = db.writeDB.ExecContext(ctx, fmt.Sprintf(`PRAGMA incremental_vacuum(%d);`, p.IncrementalVacuumPages))
	_, _ = db.writeDB.ExecContext(ctx, `PRAGMA optimize;`)

	return rep, nil
}

// StartMaintenanceLoop runs periodic DB retention & compaction in the background.
func (db *DB) StartMaintenanceLoop(ctx context.Context, policy MaintenancePolicy) {
	p := policy.normalize()
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Minute):
		}
		if rep, err := db.RunMaintenance(ctx, p); err != nil {
			log.Printf("[sqlite-maint] initial run failed: %v", err)
		} else {
			log.Printf("[sqlite-maint] initial run ok: %+v", rep)
		}
		ticker := time.NewTicker(p.Interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if rep, err := db.RunMaintenance(ctx, p); err != nil {
					log.Printf("[sqlite-maint] scheduled run failed: %v", err)
				} else {
					log.Printf("[sqlite-maint] scheduled run ok: %+v", rep)
				}
			}
		}
	}()
}
