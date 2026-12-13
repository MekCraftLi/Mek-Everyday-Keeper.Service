-- 004_perf_indexes.sql: Composite indexes eliminating full-history scans on sessions, window_events & metric_samples.

CREATE INDEX IF NOT EXISTS idx_sessions_end_start          ON sessions(end_at, start_at);
CREATE INDEX IF NOT EXISTS idx_window_events_end_start     ON window_events(end_at, start_at);
CREATE INDEX IF NOT EXISTS idx_window_events_dev_end_start ON window_events(device_id, end_at, start_at);
CREATE INDEX IF NOT EXISTS idx_metric_samples_metric_ts    ON metric_samples(metric, ts);
