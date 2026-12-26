package netlinks

import "database/sql"

type Snapshot struct {
	UpdatedAt         string         `json:"updated_at"`
	UpdatedTS         int64          `json:"updated_ts"`
	Meta              map[string]any `json:"meta"`
	ActiveDefaultLink string         `json:"active_default_link"`
	IPv6Route         map[string]any `json:"ipv6_route"`
	Links             []Link         `json:"links"`
	Audit             []AuditCheck   `json:"audit"`
}

type Link struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	ShortName         string   `json:"short_name"`
	Priority          int      `json:"priority"`
	Transport         string   `json:"transport"`
	Protocol          string   `json:"protocol"`
	BandwidthMbps     float64  `json:"bandwidth_mbps"`
	MTU               int      `json:"mtu"`
	Color             string   `json:"color"`
	StationIface      string   `json:"station_iface"`
	StationIP         string   `json:"station_ip"`
	StationSubnet     string   `json:"station_subnet"`
	StationPort       string   `json:"station_port"`
	StationService    []string `json:"station_service"`
	StationConfig     string   `json:"station_config"`
	PeerIface         string   `json:"peer_iface"`
	PeerIP            string   `json:"peer_ip"`
	PeerPort          string   `json:"peer_port"`
	PeerService       string   `json:"peer_service"`
	PeerConfig        string   `json:"peer_config"`
	SSHAliasToPeer    string   `json:"ssh_alias_to_peer"`
	SSHAliasToStation string   `json:"ssh_alias_to_station"`
	WarnRTTMs         float64  `json:"warn_rtt_ms"`
	WarnLossPct       float64  `json:"warn_loss_pct"`
	Live              LinkLive `json:"live"`
}

type LinkLive struct {
	TS              int64          `json:"ts"`
	LinkID          string         `json:"link_id"`
	Up              int            `json:"up"`
	IfaceUp         int            `json:"iface_up"`
	ServiceActive   int            `json:"service_active"`
	ICMPRTTMs       *float64       `json:"icmp_rtt_ms"`
	ICMPP95Ms       *float64       `json:"icmp_p95_ms"`
	ICMPJitterMs    *float64       `json:"icmp_jitter_ms"`
	LossPct         *float64       `json:"loss_pct"`
	TCPRTTMs        *float64       `json:"tcp_rtt_ms"`
	RxBytes         int64          `json:"rx_bytes"`
	TxBytes         int64          `json:"tx_bytes"`
	RxBps           float64        `json:"rx_bps"`
	TxBps           float64        `json:"tx_bps"`
	RxErrors        int64          `json:"rx_errors"`
	TxErrors        int64          `json:"tx_errors"`
	ProtoState      string         `json:"proto_state"`
	Endpoint        string         `json:"endpoint"`
	HandshakeAgeSec *int64         `json:"handshake_age_sec"`
	Detail          map[string]any `json:"detail,omitempty"`
}

type AuditCheck struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

type Bench struct {
	TS          int64    `json:"ts"`
	DurationSec int      `json:"duration_sec,omitempty"`
	TxMbps      *float64 `json:"tx_mbps"`
	RxMbps      *float64 `json:"rx_mbps"`
	Retransmits *int64   `json:"retransmits"`
	JitterMs    *float64 `json:"jitter_ms"`
	RTTMs       *float64 `json:"rtt_ms"`
	OK          bool     `json:"ok"`
	Error       string   `json:"error,omitempty"`
}

type LinkStats struct {
	Uptime24hPct   *float64  `json:"uptime_24h_pct"`
	AvgRTT24hMs    *float64  `json:"avg_rtt_24h_ms"`
	P95RTT24hMs    *float64  `json:"p95_rtt_24h_ms"`
	AvgLoss24hPct  *float64  `json:"avg_loss_24h_pct"`
	SampleCount24h int       `json:"sample_count_24h"`
	SparklineRTT   []float64 `json:"sparkline_rtt"`
	LatestBench    *Bench    `json:"latest_bench"`
}

type LinkOverview struct {
	Link
	LinkStats
}

type Summary struct {
	OnlineCount       int      `json:"online_count"`
	TotalCount        int      `json:"total_count"`
	BestRTTMs         *float64 `json:"best_rtt_ms"`
	AggregateCapMbps  float64  `json:"aggregate_cap_mbps"`
	ActiveDefaultLink string   `json:"active_default_link"`
}

type OverviewResponse struct {
	Available         bool           `json:"available"`
	DataDir           string         `json:"data_dir"`
	SnapshotAvailable bool           `json:"snapshot_available"`
	DBAvailable       bool           `json:"db_available"`
	UpdatedAt         string         `json:"updated_at"`
	UpdatedTS         int64          `json:"updated_ts"`
	Meta              map[string]any `json:"meta"`
	ActiveDefaultLink string         `json:"active_default_link"`
	IPv6Route         map[string]any `json:"ipv6_route"`
	Audit             []AuditCheck   `json:"audit"`
	Links             []LinkOverview `json:"links"`
	Summary           Summary        `json:"summary"`
	Error             string         `json:"error,omitempty"`
}

type SeriesPoint struct {
	TS         int64    `json:"ts"`
	ICMPRTTMs  *float64 `json:"icmp_rtt_ms"`
	TCPRTTMs   *float64 `json:"tcp_rtt_ms"`
	ICMPP95Ms  *float64 `json:"icmp_p95_ms"`
	ICMPJitter *float64 `json:"icmp_jitter_ms"`
	LossPct    *float64 `json:"loss_pct"`
	RxMbps     *float64 `json:"rx_mbps"`
	TxMbps     *float64 `json:"tx_mbps"`
	Up         float64  `json:"up"`
}

type SeriesLink struct {
	LinkID    string        `json:"link_id"`
	Name      string        `json:"name"`
	ShortName string        `json:"short_name"`
	Color     string        `json:"color"`
	Priority  int           `json:"priority"`
	Points    []SeriesPoint `json:"points"`
}

type SeriesResponse struct {
	Available bool         `json:"available"`
	Range     string       `json:"range"`
	BucketSec int64        `json:"bucket_sec"`
	FromTS    int64        `json:"from_ts"`
	ToTS      int64        `json:"to_ts"`
	Links     []SeriesLink `json:"links"`
}

type BenchLink struct {
	LinkID        string   `json:"link_id"`
	Name          string   `json:"name"`
	ShortName     string   `json:"short_name"`
	Priority      int      `json:"priority"`
	Color         string   `json:"color"`
	BandwidthMbps float64  `json:"bandwidth_mbps"`
	Latest        *Bench   `json:"latest"`
	TxPct         *float64 `json:"tx_pct"`
	RxPct         *float64 `json:"rx_pct"`
}

type BenchRun struct {
	ID          int64    `json:"id"`
	TS          int64    `json:"ts"`
	LinkID      string   `json:"link_id"`
	LinkName    string   `json:"link_name,omitempty"`
	DurationSec int      `json:"duration_sec"`
	TxMbps      *float64 `json:"tx_mbps"`
	RxMbps      *float64 `json:"rx_mbps"`
	Retransmits *int64   `json:"retransmits"`
	JitterMs    *float64 `json:"jitter_ms"`
	RTTMs       *float64 `json:"rtt_ms"`
	OK          bool     `json:"ok"`
	Error       string   `json:"error,omitempty"`
}

type BenchmarksResponse struct {
	Available bool        `json:"available"`
	Links     []BenchLink `json:"links"`
	Runs      []BenchRun  `json:"runs"`
	Limit     int         `json:"limit"`
}

type Event struct {
	ID       int64          `json:"id"`
	TS       int64          `json:"ts"`
	Level    string         `json:"level"`
	LinkID   string         `json:"link_id"`
	LinkName string         `json:"link_name,omitempty"`
	Category string         `json:"category"`
	Message  string         `json:"message"`
	Detail   map[string]any `json:"detail"`
}

type EventsResponse struct {
	Available bool    `json:"available"`
	Events    []Event `json:"events"`
	Limit     int     `json:"limit"`
}

type DiagFile struct {
	Name       string `json:"name"`
	SizeBytes  int64  `json:"size_bytes"`
	ModifiedTS int64  `json:"modified_ts"`
}

type DiagResponse struct {
	Available  bool           `json:"available"`
	LatestFile string         `json:"latest_file,omitempty"`
	Latest     map[string]any `json:"latest"`
	Files      []DiagFile     `json:"files"`
}

type SeriesRange struct {
	Key         string
	DurationSec int64
	BucketSec   int64
}

type rowScanner interface {
	Scan(dest ...any) error
}

func nullableFloat(v sql.NullFloat64, digits int) *float64 {
	if !v.Valid {
		return nil
	}
	r := roundTo(v.Float64, digits)
	return &r
}
