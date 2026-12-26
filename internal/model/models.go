package model

import "encoding/json"

type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	OS         string `json:"os"`
	LastSeenAt int64  `json:"last_seen_at"`
}

type WindowEvent struct {
	ID          string          `json:"id"`
	DeviceID    string          `json:"device_id"`
	StartAt     int64           `json:"start_at"`
	EndAt       int64           `json:"end_at"`
	DurationMs  int64           `json:"duration_ms"`
	ProcessName string          `json:"process_name"`
	ExePath     string          `json:"exe_path,omitempty"`
	WindowTitle string          `json:"window_title,omitempty"`
	Domain      string          `json:"domain,omitempty"`
	URL         string          `json:"url,omitempty"`
	Document    string          `json:"document,omitempty"`
	IsIdle      bool            `json:"is_idle"`
	InMeeting   bool            `json:"in_meeting"`
	ActivityPct *int            `json:"activity_pct,omitempty"`
	AutoTags    []string        `json:"auto_tags,omitempty"`
	Metadata    json.RawMessage `json:"metadata,omitempty"`
}

type Asset struct {
	ID               string          `json:"id"`
	Kind             string          `json:"kind"`
	DeviceID         string          `json:"device_id"`
	SHA256           string          `json:"sha256"`
	MimeType         string          `json:"mime_type"`
	SizeBytes        int64           `json:"size_bytes"`
	CompressedSize   *int64          `json:"compressed_size,omitempty"`
	Width            *int            `json:"width,omitempty"`
	Height           *int            `json:"height,omitempty"`
	DurationMs       *int64          `json:"duration_ms,omitempty"`
	FilePath         string          `json:"file_path"`
	Phash            string          `json:"phash,omitempty"`
	WindowEventID    string          `json:"window_event_id,omitempty"`
	StorageTier      string          `json:"storage_tier"`
	CompressionCodec string          `json:"compression_codec"`
	ShardID          string          `json:"shard_id,omitempty"`
	ArchiveURI       string          `json:"archive_uri,omitempty"`
	CapturedAt       int64           `json:"captured_at"`
	Metadata         json.RawMessage `json:"metadata,omitempty"`
}

type MetricSample struct {
	DeviceID string          `json:"device_id"`
	Metric   string          `json:"metric"`
	TS       int64           `json:"ts"`
	Value    float64         `json:"value"`
	Labels   json.RawMessage `json:"labels,omitempty"`
}

type Session struct {
	ID      string   `json:"id"`
	Project string   `json:"project,omitempty"`
	Title   string   `json:"title"`
	Tags    []string `json:"tags,omitempty"`
	StartAt int64    `json:"start_at"`
	EndAt   *int64   `json:"end_at,omitempty"`
	Note    string   `json:"note,omitempty"`
	Source  string   `json:"source"`
}

type JournalEntry struct {
	ID         string   `json:"id"`
	Title      string   `json:"title,omitempty"`
	BodyMD     string   `json:"body_md"`
	OccurredAt int64    `json:"occurred_at"`
	CreatedAt  int64    `json:"created_at"`
	UpdatedAt  int64    `json:"updated_at"`
	Tags       []string `json:"tags,omitempty"`
}

type EntityLink struct {
	SourceType string `json:"source_type"`
	SourceID   string `json:"source_id"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
}

type Entity struct {
	ID          string          `json:"id"`
	Kind        string          `json:"kind"`
	DeviceID    string          `json:"device_id"`
	ExternalKey string          `json:"external_key"`
	DataHash    string          `json:"data_hash"`
	DataJSON    json.RawMessage `json:"data_json"`
	UpdatedAt   int64           `json:"updated_at"`
}

type Annotation struct {
	ID         string `json:"id"`
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	Kind       string `json:"kind"`
	Content    string `json:"content"`
	CreatedBy  string `json:"created_by"`
	CreatedAt  int64  `json:"created_at"`
}

type ArchiveShard struct {
	ShardID          string `json:"shard_id"`
	MinTS            int64  `json:"min_ts"`
	MaxTS            int64  `json:"max_ts"`
	CompressionCodec string `json:"compression_codec"`
	ArchiveURI       string `json:"archive_uri"`
	SHA256           string `json:"sha256"`
}

type StatusCounts struct {
	Devices        int64 `json:"devices"`
	WindowEvents   int64 `json:"window_events"`
	Assets         int64 `json:"assets"`
	MetricSamples  int64 `json:"metric_samples"`
	Sessions       int64 `json:"sessions"`
	JournalEntries int64 `json:"journal_entries"`
	Entities       int64 `json:"entities"`
	Annotations    int64 `json:"annotations"`
	ArchiveShards  int64 `json:"archive_shards"`
}
