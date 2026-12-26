// Package fleet implements MEK's host-native Spec Maintainer and Shared Public
// Services Provider: fleet TOML single-source-of-truth store, manifest
// rendering, telemetry probing, service control, watchdog, domain sync and
// the three-tier public storage gateway.
package fleet

import "errors"

// Sentinel errors returned (wrapped) by fleet operations.
var (
	// ErrForbidden indicates a hard safety red-line violation.
	ErrForbidden = errors.New("forbidden")
	// ErrNotFound indicates the requested fleet object does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid indicates malformed input or schema validation failure.
	ErrInvalid = errors.New("invalid")
)

// ---------------------------------------------------------------------------
// Fleet TOML schemas (/srv/mek/fleet/*.toml and nodes/*.toml)
// ---------------------------------------------------------------------------

// NodeSpec matches nodes/<id>.toml (schema = "mek-node/v1").
type NodeSpec struct {
	Schema       string           `toml:"schema" json:"schema"`
	ID           string           `toml:"id" json:"id"`
	Name         string           `toml:"name" json:"name"`
	Hostname     string           `toml:"hostname" json:"hostname"`
	Domain       string           `toml:"domain" json:"domain"`
	Role         string           `toml:"role" json:"role"`
	Tier         string           `toml:"tier" json:"tier"`
	Management   string           `toml:"management" json:"management"`
	Touch        string           `toml:"touch" json:"touch"`
	Site         string           `toml:"site" json:"site"`
	Arch         string           `toml:"arch" json:"arch"`
	OS           string           `toml:"os" json:"os"`
	InitSystem   string           `toml:"init_system" json:"init_system"`
	Access       NodeAccess       `toml:"access" json:"access"`
	Paths        NodePaths        `toml:"paths" json:"paths"`
	Constraints  NodeConstraints  `toml:"constraints" json:"constraints"`
	Capabilities NodeCapabilities `toml:"capabilities" json:"capabilities"`
	Watchdog     *NodeWatchdog    `toml:"watchdog,omitempty" json:"watchdog,omitempty"`
	Notes        NodeNotes        `toml:"notes" json:"notes"`
}

// NodeAccess describes how to reach a node.
type NodeAccess struct {
	IP             string   `toml:"ip" json:"ip"`
	StaticTargetIP string   `toml:"static_target_ip,omitempty" json:"static_target_ip,omitempty"`
	AltIPs         []string `toml:"alt_ips,omitempty" json:"alt_ips,omitempty"`
	ExternalDomain string   `toml:"external_domain,omitempty" json:"external_domain,omitempty"`
	SSHAlias       string   `toml:"ssh_alias,omitempty" json:"ssh_alias,omitempty"`
	SSHUser        string   `toml:"ssh_user,omitempty" json:"ssh_user,omitempty"`
	SSHPort        int      `toml:"ssh_port,omitempty" json:"ssh_port,omitempty"`
	ProbeMode      string   `toml:"probe_mode,omitempty" json:"probe_mode,omitempty"`
	ProbePath      string   `toml:"probe_path,omitempty" json:"probe_path,omitempty"`
	AltHTTPProbe   string   `toml:"alt_http_probe,omitempty" json:"alt_http_probe,omitempty"`
	AllowOffline   bool     `toml:"allow_offline,omitempty" json:"allow_offline,omitempty"`
	KeeperDeviceID string   `toml:"keeper_device_id,omitempty" json:"keeper_device_id,omitempty"`
}

// NodePaths describes filesystem layout on a node.
type NodePaths struct {
	MekRoot   string `toml:"mek_root" json:"mek_root"`
	EtcDir    string `toml:"etc_dir" json:"etc_dir"`
	BinDir    string `toml:"bin_dir" json:"bin_dir"`
	DataDir   string `toml:"data_dir" json:"data_dir"`
	LogDir    string `toml:"log_dir" json:"log_dir"`
	Workspace string `toml:"workspace" json:"workspace"`
}

// NodeConstraints captures hardware limits and red-line constraints.
type NodeConstraints struct {
	RAMTotalMB         int     `toml:"ram_total_mb,omitempty" json:"ram_total_mb,omitempty"`
	RAMServiceBudgetMB int     `toml:"ram_service_budget_mb,omitempty" json:"ram_service_budget_mb,omitempty"`
	SwapWarnPct        float64 `toml:"swap_warn_pct,omitempty" json:"swap_warn_pct,omitempty"`
	DiskWarnPct        float64 `toml:"disk_warn_pct,omitempty" json:"disk_warn_pct,omitempty"`
	FlashRO            bool    `toml:"flash_ro,omitempty" json:"flash_ro,omitempty"`
	PersistRoot        string  `toml:"persist_root,omitempty" json:"persist_root,omitempty"`
	VolatileRoot       string  `toml:"volatile_root,omitempty" json:"volatile_root,omitempty"`
	ForbidFlashLogging bool    `toml:"forbid_flash_logging,omitempty" json:"forbid_flash_logging,omitempty"`
	GPU                string  `toml:"gpu,omitempty" json:"gpu,omitempty"`
}

// NodeCapabilities describes declared services and hardware features.
type NodeCapabilities struct {
	Services            []string `toml:"services,omitempty" json:"services,omitempty"`
	DHCPLeasesFile      string   `toml:"dhcp_leases_file,omitempty" json:"dhcp_leases_file,omitempty"`
	DNSSyncMode         string   `toml:"dns_sync_mode,omitempty" json:"dns_sync_mode,omitempty"`
	TunnelPeer          string   `toml:"tunnel_peer,omitempty" json:"tunnel_peer,omitempty"`
	WANIface            string   `toml:"wan_iface,omitempty" json:"wan_iface,omitempty"`
	LANIface            string   `toml:"lan_iface,omitempty" json:"lan_iface,omitempty"`
	TunnelIface         string   `toml:"tunnel_iface,omitempty" json:"tunnel_iface,omitempty"`
	DiskMount           string   `toml:"disk_mount,omitempty" json:"disk_mount,omitempty"`
	ProvidesStorageTier string   `toml:"provides_storage_tier,omitempty" json:"provides_storage_tier,omitempty"`
	ArchiveRoot         string   `toml:"archive_root,omitempty" json:"archive_root,omitempty"`
	ProvidesIPv6Egress  bool     `toml:"provides_ipv6_egress,omitempty" json:"provides_ipv6_egress,omitempty"`
}

// NodeWatchdog configures built-in telemetry watchdog recovery for a node.
type NodeWatchdog struct {
	Enabled               bool   `toml:"enabled" json:"enabled"`
	KeeperDeviceID        string `toml:"keeper_device_id" json:"keeper_device_id"`
	TaskName              string `toml:"task_name" json:"task_name"`
	StaleSeconds          int    `toml:"stale_seconds" json:"stale_seconds"`
	PollSeconds           int    `toml:"poll_seconds" json:"poll_seconds"`
	BackoffInitialSeconds int    `toml:"backoff_initial_seconds" json:"backoff_initial_seconds"`
	BackoffMaxSeconds     int    `toml:"backoff_max_seconds" json:"backoff_max_seconds"`
}

// NodeNotes holds human/AI summary and red-line notes.
type NodeNotes struct {
	Summary     string `toml:"summary" json:"summary"`
	Maintenance string `toml:"maintenance,omitempty" json:"maintenance,omitempty"`
	Rollback    string `toml:"rollback,omitempty" json:"rollback,omitempty"`
}

// ServiceSpec matches one [[services]] entry in services.toml.
type ServiceSpec struct {
	ID             string   `toml:"id" json:"id"`
	Name           string   `toml:"name" json:"name"`
	NodeID         string   `toml:"node_id" json:"node_id"`
	Category       string   `toml:"category" json:"category"`
	Lifecycle      string   `toml:"lifecycle" json:"lifecycle"`
	AllowStop      *bool    `toml:"allow_stop,omitempty" json:"allow_stop,omitempty"`
	SingletonOnHub bool     `toml:"singleton_on_hub,omitempty" json:"singleton_on_hub,omitempty"`
	Runtime        string   `toml:"runtime" json:"runtime"`
	Units          []string `toml:"units,omitempty" json:"units,omitempty"`
	Timers         []string `toml:"timers,omitempty" json:"timers,omitempty"`
	ComposeDir     string   `toml:"compose_dir,omitempty" json:"compose_dir,omitempty"`
	Containers     []string `toml:"containers,omitempty" json:"containers,omitempty"`
	ProcessMatch   string   `toml:"process_match,omitempty" json:"process_match,omitempty"`
	StartCmd       string   `toml:"start_cmd,omitempty" json:"start_cmd,omitempty"`
	Ports          []int    `toml:"ports,omitempty" json:"ports,omitempty"`
	WebURL         string   `toml:"web_url,omitempty" json:"web_url,omitempty"`
	FallbackURL    string   `toml:"fallback_url,omitempty" json:"fallback_url,omitempty"`
	RAMLimitMB     int      `toml:"ram_limit_mb,omitempty" json:"ram_limit_mb,omitempty"`
	SourcePath     string   `toml:"source_path,omitempty" json:"source_path,omitempty"`
	ConfigPath     string   `toml:"config_path,omitempty" json:"config_path,omitempty"`
	DataPath       string   `toml:"data_path,omitempty" json:"data_path,omitempty"`
	Portable       bool     `toml:"portable,omitempty" json:"portable,omitempty"`
	BackupPolicy   string   `toml:"backup_policy,omitempty" json:"backup_policy,omitempty"`
	Notes          string   `toml:"notes,omitempty" json:"notes,omitempty"`
}

// ServicesFile matches services.toml.
type ServicesFile struct {
	Schema    string        `toml:"schema" json:"schema"`
	UpdatedAt string        `toml:"updated_at" json:"updated_at"`
	Services  []ServiceSpec `toml:"services" json:"services"`
}

// DomainRecord matches one [[records]] entry in domains.toml.
type DomainRecord struct {
	FQDN        string `toml:"fqdn" json:"fqdn"`
	Target      string `toml:"target" json:"target"`
	FallbackIP  string `toml:"fallback_ip,omitempty" json:"fallback_ip,omitempty"`
	Kind        string `toml:"kind" json:"kind"`
	NodeID      string `toml:"node_id,omitempty" json:"node_id,omitempty"`
	ServiceID   string `toml:"service_id,omitempty" json:"service_id,omitempty"`
	Port        int    `toml:"port,omitempty" json:"port,omitempty"`
	SyncRouters *bool  `toml:"sync_routers,omitempty" json:"sync_routers,omitempty"`
	Notes       string `toml:"notes,omitempty" json:"notes,omitempty"`
}

// SyncRoutersEnabled returns the effective sync_routers flag (default true).
func (r DomainRecord) SyncRoutersEnabled() bool {
	if r.SyncRouters == nil {
		return true
	}
	return *r.SyncRouters
}

// DomainsFile matches domains.toml.
type DomainsFile struct {
	Schema    string         `toml:"schema" json:"schema"`
	TLD       string         `toml:"tld" json:"tld"`
	HubIP     string         `toml:"hub_ip" json:"hub_ip"`
	UpdatedAt string         `toml:"updated_at" json:"updated_at"`
	Records   []DomainRecord `toml:"records" json:"records"`
}

// StoragePolicy matches [policy] in storage.toml.
type StoragePolicy struct {
	DefaultHubRoot       string `toml:"default_hub_root" json:"default_hub_root"`
	DefaultWorkspaceRoot string `toml:"default_workspace_root" json:"default_workspace_root"`
	PortabilityContract  string `toml:"portability_contract" json:"portability_contract"`
	FlashProtectionRule  string `toml:"flash_protection_rule" json:"flash_protection_rule"`
}

// StorageGateway matches [gateway] in storage.toml.
type StorageGateway struct {
	Tier0Root            string   `toml:"tier0_root" json:"tier0_root"`
	Tier1NSRoot          string   `toml:"tier1_ns_root" json:"tier1_ns_root"`
	Tier2NSRoot          string   `toml:"tier2_ns_root" json:"tier2_ns_root"`
	AllowedTier1Prefix   string   `toml:"allowed_tier1_prefix" json:"allowed_tier1_prefix"`
	AllowedTier2Prefixes []string `toml:"allowed_tier2_prefixes" json:"allowed_tier2_prefixes"`
	DefaultVerifySHA256  bool     `toml:"default_verify_sha256" json:"default_verify_sha256"`
}

// StorageTier matches one [[tiers]] entry in storage.toml.
type StorageTier struct {
	ID                  string            `toml:"id" json:"id"`
	Tier                int               `toml:"tier" json:"tier"`
	Name                string            `toml:"name" json:"name"`
	NodeID              string            `toml:"node_id" json:"node_id"`
	Host                string            `toml:"host,omitempty" json:"host,omitempty"`
	FallbackIP          string            `toml:"fallback_ip,omitempty" json:"fallback_ip,omitempty"`
	SSHUser             string            `toml:"ssh_user,omitempty" json:"ssh_user,omitempty"`
	MountPoint          string            `toml:"mount_point,omitempty" json:"mount_point,omitempty"`
	BaseDir             string            `toml:"base_dir" json:"base_dir"`
	AccessMethod        string            `toml:"access_method,omitempty" json:"access_method,omitempty"`
	LinkHint            string            `toml:"link_hint,omitempty" json:"link_hint,omitempty"`
	ToolBin             string            `toml:"tool_bin,omitempty" json:"tool_bin,omitempty"`
	ConfigDir           string            `toml:"config_dir,omitempty" json:"config_dir,omitempty"`
	AccountHint         string            `toml:"account_hint,omitempty" json:"account_hint,omitempty"`
	CapacityHintGB      float64           `toml:"capacity_hint_gb,omitempty" json:"capacity_hint_gb,omitempty"`
	WarnUsagePct        float64           `toml:"warn_usage_pct,omitempty" json:"warn_usage_pct,omitempty"`
	CritUsagePct        float64           `toml:"crit_usage_pct,omitempty" json:"crit_usage_pct,omitempty"`
	ManagedPaths        []string          `toml:"managed_paths,omitempty" json:"managed_paths,omitempty"`
	ExistingServiceDirs []string          `toml:"existing_service_dirs,omitempty" json:"existing_service_dirs,omitempty"`
	Subdirs             map[string]string `toml:"subdirs,omitempty" json:"subdirs,omitempty"`
	Rules               []string          `toml:"rules,omitempty" json:"rules,omitempty"`
	Purpose             string            `toml:"purpose,omitempty" json:"purpose,omitempty"`
	Retention           string            `toml:"retention,omitempty" json:"retention,omitempty"`
}

// BackupJob matches one [[backup_jobs]] entry in storage.toml.
type BackupJob struct {
	ID            string   `toml:"id" json:"id"`
	Name          string   `toml:"name" json:"name"`
	Schedule      string   `toml:"schedule" json:"schedule"`
	Sources       []string `toml:"sources" json:"sources"`
	Targets       []string `toml:"targets" json:"targets"`
	RetentionDays int      `toml:"retention_days" json:"retention_days"`
	VerifySHA256  bool     `toml:"verify_sha256" json:"verify_sha256"`
}

// StorageFile matches storage.toml.
type StorageFile struct {
	Schema     string         `toml:"schema" json:"schema"`
	UpdatedAt  string         `toml:"updated_at" json:"updated_at"`
	Policy     StoragePolicy  `toml:"policy" json:"policy"`
	Gateway    StorageGateway `toml:"gateway" json:"gateway"`
	Tiers      []StorageTier  `toml:"tiers" json:"tiers"`
	BackupJobs []BackupJob    `toml:"backup_jobs" json:"backup_jobs"`
}

// ToolchainSpec matches one [[toolchains]] entry in toolchains.toml.
type ToolchainSpec struct {
	ID          string  `toml:"id" json:"id"`
	Name        string  `toml:"name" json:"name"`
	Category    string  `toml:"category" json:"category"`
	TargetArch  string  `toml:"target_arch" json:"target_arch"`
	Path        string  `toml:"path" json:"path"`
	ExtraPath   string  `toml:"extra_path,omitempty" json:"extra_path,omitempty"`
	BinDir      string  `toml:"bin_dir,omitempty" json:"bin_dir,omitempty"`
	RunPrefix   string  `toml:"run_prefix,omitempty" json:"run_prefix,omitempty"`
	ActivateCmd string  `toml:"activate_cmd,omitempty" json:"activate_cmd,omitempty"`
	VerifyCmd   string  `toml:"verify_cmd,omitempty" json:"verify_cmd,omitempty"`
	SizeHintGB  float64 `toml:"size_hint_gb,omitempty" json:"size_hint_gb,omitempty"`
	Notes       string  `toml:"notes,omitempty" json:"notes,omitempty"`
}

// ToolchainsFile matches toolchains.toml.
type ToolchainsFile struct {
	Schema     string          `toml:"schema" json:"schema"`
	UpdatedAt  string          `toml:"updated_at" json:"updated_at"`
	Toolchains []ToolchainSpec `toml:"toolchains" json:"toolchains"`
}

// ProjectSpec matches one [[projects]] entry in projects.toml.
type ProjectSpec struct {
	ID               string            `toml:"id" json:"id"`
	Name             string            `toml:"name" json:"name"`
	Category         string            `toml:"category" json:"category"`
	PrimaryNode      string            `toml:"primary_node" json:"primary_node"`
	Paths            map[string]string `toml:"paths,omitempty" json:"paths,omitempty"`
	Toolchains       []string          `toml:"toolchains,omitempty" json:"toolchains,omitempty"`
	TargetNodes      []string          `toml:"target_nodes,omitempty" json:"target_nodes,omitempty"`
	Services         []string          `toml:"services,omitempty" json:"services,omitempty"`
	StorageNamespace string            `toml:"storage_namespace,omitempty" json:"storage_namespace,omitempty"`
	Notes            string            `toml:"notes,omitempty" json:"notes,omitempty"`
}

// ProjectsFile matches projects.toml.
type ProjectsFile struct {
	Schema    string        `toml:"schema" json:"schema"`
	UpdatedAt string        `toml:"updated_at" json:"updated_at"`
	Projects  []ProjectSpec `toml:"projects" json:"projects"`
}

// ---------------------------------------------------------------------------
// Runtime / API structs
// ---------------------------------------------------------------------------

// ProbeDisk matches one element of the probe JSON "disks" array.
type ProbeDisk struct {
	Mount   string  `json:"mount"`
	TotalKB uint64  `json:"total_kb"`
	UsedKB  uint64  `json:"used_kb"`
	AvailKB uint64  `json:"avail_kb"`
	Pct     float64 `json:"pct"`
}

// ProbeIface matches one element of the probe JSON "ifaces" array.
type ProbeIface struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
}

// ProbeNetCounters matches a probe JSON "net" interface entry.
type ProbeNetCounters struct {
	Rx uint64 `json:"rx"`
	Tx uint64 `json:"tx"`
}

// ProbeServiceCheck matches one element of the probe JSON "services" array.
type ProbeServiceCheck struct {
	Name string `json:"name"`
	Up   bool   `json:"up"`
}

// ProbeOutput matches the exact JSON emitted by probe/mek-probe.sh.
type ProbeOutput struct {
	Hostname    string                      `json:"hostname"`
	Arch        string                      `json:"arch"`
	Kernel      string                      `json:"kernel"`
	TS          int64                       `json:"ts"`
	UptimeS     float64                     `json:"uptime_s"`
	Cores       int                         `json:"cores"`
	Load1       float64                     `json:"load1"`
	Load5       float64                     `json:"load5"`
	Load15      float64                     `json:"load15"`
	CPUTotal    uint64                      `json:"cpu_total"`
	CPUIdle     uint64                      `json:"cpu_idle"`
	Conntrack   *int64                      `json:"conntrack"`
	MemTotalKB  uint64                      `json:"mem_total_kb"`
	MemAvailKB  uint64                      `json:"mem_avail_kb"`
	SwapTotalKB uint64                      `json:"swap_total_kb"`
	SwapUsedKB  uint64                      `json:"swap_used_kb"`
	TempC       *float64                    `json:"temp_c"`
	Disks       []ProbeDisk                 `json:"disks"`
	Ifaces      []ProbeIface                `json:"ifaces"`
	Net         map[string]ProbeNetCounters `json:"net"`
	Services    []ProbeServiceCheck         `json:"services"`
}

// NodeLive is the merged node specification plus latest live telemetry.
type NodeLive struct {
	ID            string              `json:"id"`
	Spec          NodeSpec            `json:"spec"`
	Online        bool                `json:"online"`
	ReadOnly      bool                `json:"readonly,omitempty"`
	Push          bool                `json:"push,omitempty"`
	PushStatus    string              `json:"push_status,omitempty"`
	Status        string              `json:"status"`
	ActiveIP      string              `json:"active_ip,omitempty"`
	ProbeMode     string              `json:"probe_mode,omitempty"`
	LastPollAt    int64               `json:"last_poll_at,omitempty"`
	LastSuccessAt int64               `json:"last_success_at,omitempty"`
	LastError     string              `json:"last_error,omitempty"`
	BackoffUntil  int64               `json:"backoff_until,omitempty"`
	Hostname      string              `json:"hostname,omitempty"`
	Arch          string              `json:"arch,omitempty"`
	Kernel        string              `json:"kernel,omitempty"`
	Probe         *ProbeOutput        `json:"probe,omitempty"`
	RTTMs         *float64            `json:"rtt_ms,omitempty"`
	CPUPct        *float64            `json:"cpu_pct,omitempty"`
	MemPct        *float64            `json:"mem_pct,omitempty"`
	MemUsedMB     *float64            `json:"mem_used_mb,omitempty"`
	MemTotalMB    *float64            `json:"mem_total_mb,omitempty"`
	MemAvailMB    *float64            `json:"mem_avail_mb,omitempty"`
	SwapPct       *float64            `json:"swap_pct,omitempty"`
	TempC         *float64            `json:"temp_c,omitempty"`
	Load1         *float64            `json:"load1,omitempty"`
	Load5         *float64            `json:"load5,omitempty"`
	Load15        *float64            `json:"load15,omitempty"`
	UptimeSec     *float64            `json:"uptime_sec,omitempty"`
	Cores         int                 `json:"cores,omitempty"`
	Conntrack     *int64              `json:"conntrack,omitempty"`
	DiskPct       *float64            `json:"disk_pct,omitempty"`
	DiskUsedMB    *float64            `json:"disk_used_mb,omitempty"`
	DiskTotalMB   *float64            `json:"disk_total_mb,omitempty"`
	Disks         []ProbeDisk         `json:"disks,omitempty"`
	Ifaces        []ProbeIface        `json:"ifaces,omitempty"`
	WANRxBps      *float64            `json:"wan_rx_bps,omitempty"`
	WANTxBps      *float64            `json:"wan_tx_bps,omitempty"`
	TunnelRxBps   *float64            `json:"tunnel_rx_bps,omitempty"`
	TunnelTxBps   *float64            `json:"tunnel_tx_bps,omitempty"`
	Services      []ProbeServiceCheck `json:"services,omitempty"`
	Alerts        []string            `json:"alerts,omitempty"`
	LastEventAt   int64               `json:"last_event_at,omitempty"`
	LastActivity  string              `json:"last_activity,omitempty"`
	BatteryPct    *float64            `json:"battery_pct,omitempty"`
}

// ServiceLive represents one service with live runtime state.
type ServiceLive struct {
	Spec         ServiceSpec       `json:"spec"`
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	NodeID       string            `json:"node_id"`
	Lifecycle    string            `json:"lifecycle"`
	Runtime      string            `json:"runtime"`
	State        string            `json:"state"`
	Enabled      string            `json:"enabled,omitempty"`
	RSSKB        int64             `json:"rss_kb,omitempty"`
	MemoryMB     float64           `json:"memory_mb,omitempty"`
	Units        []UnitStatus      `json:"units,omitempty"`
	Timers       []UnitStatus      `json:"timers,omitempty"`
	Containers   []ContainerStatus `json:"containers,omitempty"`
	PortChecks   []PortCheck       `json:"port_checks,omitempty"`
	Controllable bool              `json:"controllable"`
	CheckedAt    int64             `json:"checked_at,omitempty"`
	LastError    string            `json:"last_error,omitempty"`
}

// UnitStatus is the parsed `systemctl show` state of a unit/timer.
type UnitStatus struct {
	Unit        string  `json:"unit"`
	Scope       string  `json:"scope"`
	ActiveState string  `json:"active_state"`
	SubState    string  `json:"sub_state,omitempty"`
	Enabled     string  `json:"enabled,omitempty"`
	MainPID     int     `json:"main_pid,omitempty"`
	MemoryMB    float64 `json:"memory_mb,omitempty"`
}

// ContainerStatus is the parsed `podman ps` state of a container.
type ContainerStatus struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Status string `json:"status,omitempty"`
	Image  string `json:"image,omitempty"`
}

// PortCheck reports whether a TCP port is listening.
type PortCheck struct {
	Port      int  `json:"port"`
	Listening bool `json:"listening"`
}

// DiscoveredDevice is a LAN DHCP lease or Tailscale peer discovered by MEK.
type DiscoveredDevice struct {
	Source   string `json:"source"`
	Site     string `json:"site,omitempty"`
	IP       string `json:"ip"`
	MAC      string `json:"mac,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	OS       string `json:"os,omitempty"`
	Online   bool   `json:"online"`
	Managed  bool   `json:"managed"`
	NodeID   string `json:"node_id,omitempty"`
	Known    bool   `json:"known"`
}

// DomainSyncTarget describes one synchronized domain surface.
type DomainSyncTarget struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Status   string `json:"status"`
	Changed  bool   `json:"changed"`
	Checksum string `json:"checksum,omitempty"`
	Diff     string `json:"diff,omitempty"`
	Error    string `json:"error,omitempty"`
}

// DomainSyncResult is returned by PlanDomainSync and ApplyDomainSync.
type DomainSyncResult struct {
	OK          bool               `json:"ok"`
	Applied     bool               `json:"applied"`
	GeneratedAt int64              `json:"generated_at"`
	Targets     []DomainSyncTarget `json:"targets"`
	HostsBlock  string             `json:"hosts_block,omitempty"`
	MergedHosts string             `json:"merged_hosts,omitempty"`
	RouterHosts string             `json:"router_hosts,omitempty"`
	RouterDNS   string             `json:"router_dns,omitempty"`
	SSHConfig   string             `json:"ssh_config,omitempty"`
	NoProxySH   string             `json:"no_proxy_sh,omitempty"`
	Results     map[string]string  `json:"results,omitempty"`
	Errors      []string           `json:"errors,omitempty"`
}

// StorageTierLive is live capacity/status for one storage tier.
type StorageTierLive struct {
	ID           string  `json:"id"`
	Tier         int     `json:"tier"`
	Name         string  `json:"name"`
	NodeID       string  `json:"node_id"`
	MountPoint   string  `json:"mount_point,omitempty"`
	BaseDir      string  `json:"base_dir"`
	AccessMethod string  `json:"access_method,omitempty"`
	Online       bool    `json:"online"`
	CapacityGB   float64 `json:"capacity_gb,omitempty"`
	UsedGB       float64 `json:"used_gb,omitempty"`
	FreeGB       float64 `json:"free_gb,omitempty"`
	UsagePct     float64 `json:"usage_pct,omitempty"`
	Error        string  `json:"error,omitempty"`
	CheckedAt    int64   `json:"checked_at,omitempty"`
}

// StorageOverview is the unified three-tier storage gateway overview.
type StorageOverview struct {
	GeneratedAt     int64             `json:"generated_at"`
	Policy          StoragePolicy     `json:"policy"`
	Gateway         StorageGateway    `json:"gateway"`
	Tiers           []StorageTierLive `json:"tiers"`
	Namespaces      []string          `json:"namespaces"`
	BackupJobs      []BackupJob       `json:"backup_jobs"`
	TotalCapacityGB float64           `json:"total_capacity_gb,omitempty"`
	TotalUsedGB     float64           `json:"total_used_gb,omitempty"`
}

// StorageObject is one stored object (or directory) in a namespace.
type StorageObject struct {
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
	Tier      int    `json:"tier"`
	Namespace string `json:"namespace"`
	SizeBytes int64  `json:"size_bytes"`
	ModTime   int64  `json:"mod_time,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	IsDir     bool   `json:"is_dir,omitempty"`
}

// StoragePutRequest describes an upload to the storage gateway.
type StoragePutRequest struct {
	Tier         int    `json:"tier"`
	Namespace    string `json:"namespace"`
	Name         string `json:"name"`
	Data         []byte `json:"data,omitempty"`
	SourcePath   string `json:"source_path,omitempty"`
	VerifySHA256 bool   `json:"verify_sha256,omitempty"`
}

// StoragePutResult reports the outcome of a StoragePut.
type StoragePutResult struct {
	Tier      int               `json:"tier"`
	Namespace string            `json:"namespace"`
	Name      string            `json:"name"`
	Path      string            `json:"path"`
	SizeBytes int64             `json:"size_bytes"`
	SHA256    string            `json:"sha256"`
	Verified  bool              `json:"verified"`
	Targets   map[string]string `json:"targets,omitempty"`
}

// StorageFetchRequest describes a download from the storage gateway.
type StorageFetchRequest struct {
	Tier         int    `json:"tier"`
	Namespace    string `json:"namespace"`
	Name         string `json:"name"`
	DestPath     string `json:"dest_path,omitempty"`
	VerifySHA256 bool   `json:"verify_sha256,omitempty"`
}

// StorageFetchResult contains fetched object bytes and verification result.
type StorageFetchResult struct {
	Tier      int    `json:"tier"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
	Verified  bool   `json:"verified"`
	Data      []byte `json:"-"`
}

// BackupTargetResult reports one target upload for a backup job.
type BackupTargetResult struct {
	Target   string `json:"target"`
	Path     string `json:"path"`
	OK       bool   `json:"ok"`
	Verified bool   `json:"verified,omitempty"`
	Error    string `json:"error,omitempty"`
}

// BackupRunResult reports the outcome of RunBackupJob.
type BackupRunResult struct {
	JobID       string               `json:"job_id"`
	Name        string               `json:"name"`
	OK          bool                 `json:"ok"`
	Archive     string               `json:"archive,omitempty"`
	ArchivePath string               `json:"archive_path,omitempty"`
	Archives    []string             `json:"archives,omitempty"`
	SizeBytes   int64                `json:"size_bytes,omitempty"`
	SHA256      string               `json:"sha256,omitempty"`
	StartedAt   int64                `json:"started_at"`
	FinishedAt  int64                `json:"finished_at"`
	Targets     []BackupTargetResult `json:"targets,omitempty"`
	Output      string               `json:"output,omitempty"`
	Error       string               `json:"error,omitempty"`
}

// HygieneAction describes one safe storage hygiene action.
type HygieneAction struct {
	ID             string `json:"id"`
	Command        string `json:"command,omitempty"`
	DryRun         bool   `json:"dry_run"`
	OK             bool   `json:"ok"`
	ReclaimedBytes int64  `json:"reclaimed_bytes,omitempty"`
	Output         string `json:"output,omitempty"`
	Error          string `json:"error,omitempty"`
}

// HygieneResult reports the outcome of safe storage hygiene.
type HygieneResult struct {
	DryRun         bool            `json:"dry_run"`
	OK             bool            `json:"ok"`
	ReclaimedBytes int64           `json:"reclaimed_bytes,omitempty"`
	Actions        []HygieneAction `json:"actions"`
	Output         string          `json:"output,omitempty"`
	StartedAt      int64           `json:"started_at"`
	FinishedAt     int64           `json:"finished_at"`
}

// AuditEvent is one JSONL audit log record.
type AuditEvent struct {
	TS     int64  `json:"ts"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// OverviewResponse is the top-level /api/v1/fleet/overview payload.
type OverviewResponse struct {
	GeneratedAt int64           `json:"generated_at"`
	Hub         NodeLive        `json:"hub"`
	Nodes       []NodeLive      `json:"nodes"`
	Services    []ServiceLive   `json:"services"`
	Domains     DomainsFile     `json:"domains"`
	Storage     StorageOverview `json:"storage"`
	Toolchains  ToolchainsFile  `json:"toolchains"`
	Projects    ProjectsFile    `json:"projects"`
	Watchdog    []WatchdogState `json:"watchdog,omitempty"`
}
