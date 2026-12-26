package routers

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
)

const DeviceOS = "openwrt"

// RouterTarget defines a managed OpenWrt/Linux router monitored over SSH.
type RouterTarget struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Role      string `json:"role"` // e.g. "station" or "home"
	IP        string `json:"ip"`
	SSHTarget string `json:"ssh_target"`
	Arch      string `json:"arch"`
	WANIF     string `json:"wan_iface"`
	LANIF     string `json:"lan_iface"`
	TunnelIF  string `json:"tunnel_iface"`
	DiskMount string `json:"disk_mount"`
}

// AppConfig holds persistent configuration for router telemetry collection.
type AppConfig struct {
	Enabled             bool           `json:"enabled"`
	PollIntervalSeconds int            `json:"poll_interval_seconds"`
	SSHTimeoutSeconds   int            `json:"ssh_timeout_seconds"`
	Routers             []RouterTarget `json:"routers"`
}

// DefaultConfig returns the default dual-router monitoring configuration.
func DefaultConfig() AppConfig {
	return AppConfig{
		Enabled:             true,
		PollIntervalSeconds: 30,
		SSHTimeoutSeconds:   8,
		Routers: []RouterTarget{
			{
				ID:        "router-openwrt8",
				Name:      "OpenWrt8",
				Role:      "station",
				IP:        "192.168.0.1",
				SSHTarget: "root@192.168.0.1",
				Arch:      "aarch64 · 4C",
				WANIF:     "eth2",
				LANIF:     "br-lan",
				TunnelIF:  "f2p-lan",
				DiskMount: "/overlay",
			},
			{
				ID:        "router-mr3000d",
				Name:      "MR3000D",
				Role:      "home",
				IP:        "192.168.2.1",
				SSHTarget: "root@192.168.2.1",
				Arch:      "armv7l · 2C",
				WANIF:     "eth3",
				LANIF:     "br0",
				TunnelIF:  "f2p-lan",
				DiskMount: "/data",
			},
		},
	}
}

// Normalize clamps intervals and fills missing defaults on router targets.
func (c AppConfig) Normalize() AppConfig {
	if c.PollIntervalSeconds < 5 {
		c.PollIntervalSeconds = 30
	}
	if c.PollIntervalSeconds > 3600 {
		c.PollIntervalSeconds = 3600
	}
	if c.SSHTimeoutSeconds < 2 {
		c.SSHTimeoutSeconds = 8
	}
	if c.SSHTimeoutSeconds > 30 {
		c.SSHTimeoutSeconds = 30
	}
	if len(c.Routers) == 0 {
		c.Routers = DefaultConfig().Routers
	}
	for i := range c.Routers {
		r := &c.Routers[i]
		r.ID = strings.TrimSpace(r.ID)
		r.Name = strings.TrimSpace(r.Name)
		r.SSHTarget = strings.TrimSpace(r.SSHTarget)
		r.IP = strings.TrimSpace(r.IP)
		r.WANIF = strings.TrimSpace(r.WANIF)
		r.LANIF = strings.TrimSpace(r.LANIF)
		r.TunnelIF = strings.TrimSpace(r.TunnelIF)
		r.DiskMount = strings.TrimSpace(r.DiskMount)
		if r.Name == "" {
			r.Name = r.ID
		}
		if r.DiskMount == "" {
			r.DiskMount = "/"
		}
	}
	return c
}

// LoadOrInitConfig loads JSON config from path, or writes DefaultConfig on first run.
func LoadOrInitConfig(path string) (AppConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			def := DefaultConfig()
			_ = SaveConfig(path, def)
			return def, nil
		}
		return DefaultConfig(), err
	}
	var cfg AppConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultConfig(), err
	}
	return cfg.Normalize(), nil
}

// SaveConfig atomically writes JSON config to path.
func SaveConfig(path string, cfg AppConfig) error {
	return fileutil.WriteJSONAtomic(path, cfg.Normalize(), 0o644)
}
