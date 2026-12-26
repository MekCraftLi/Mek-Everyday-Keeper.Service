package camera

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/lanprobe"
)

type TransportConfig struct {
	Mode               string   `json:"mode"`                           // "direct" | "ssh_tunnel"
	SSHTarget          string   `json:"ssh_target,omitempty"`           // primary jump host for ssh_tunnel mode
	FallbackSSHTargets []string `json:"fallback_ssh_targets,omitempty"` // fallback jump hosts
	ConnectTimeoutSec  int      `json:"connect_timeout"`
}

type ScheduleConfig struct {
	HourlyEnabled   bool    `json:"hourly_enabled"`
	PushMode        bool    `json:"push_mode"`        // true: device sleeps & pushes every interval_minutes
	IntervalMinutes int     `json:"interval_minutes"` // capture interval in minutes (default 10)
	OffsetSeconds   int     `json:"offset_seconds"`   // seconds after slot boundary, default 2
	RetryDelaysSec  []int   `json:"retry_delays_sec"`
	TimeoutSec      int     `json:"timeout_sec"`
	VideoFPS        float64 `json:"video_fps"`         // H.264 synthesis framerate (default 6)
	AutoArchiveH264 bool    `json:"auto_archive_h264"` // auto-synthesize previous day & clean JPEGs
}

type IRConfig struct {
	AutoEnabled         bool    `json:"auto_enabled"`
	Mode                string  `json:"mode"` // "auto" | "always_on" | "always_off"
	NightStartHour      int     `json:"night_start_hour"`
	NightEndHour        int     `json:"night_end_hour"`
	Pin                 uint8   `json:"pin"`
	WarmupMs            int     `json:"warmup_ms"`
	TurnOffAfterCapture bool    `json:"turn_off_after_capture"`
	DarkLumaThreshold   float64 `json:"dark_luma_threshold"`
}

type LEDConfig struct {
	Pin uint8 `json:"pin"`
}

type AppConfig struct {
	Enabled      bool            `json:"enabled"`
	DeviceID     string          `json:"device_id"`
	Name         string          `json:"name"`
	IPAddress    string          `json:"ip_address"`
	CandidateIPs []string        `json:"candidate_ips,omitempty"`
	ProbeRange   string          `json:"probe_range,omitempty"`
	Port         int             `json:"port"`
	AuthKeyHex   string          `json:"auth_key_hex,omitempty"`
	Transport    TransportConfig `json:"transport"`
	Schedule     ScheduleConfig  `json:"schedule"`
	IR           IRConfig        `json:"ir"`
	LED          LEDConfig       `json:"led"`
}

// PublicConfig is the API-safe projection of AppConfig (never exposes AuthKeyHex).
type PublicConfig struct {
	Enabled      bool            `json:"enabled"`
	DeviceID     string          `json:"device_id"`
	Name         string          `json:"name"`
	IPAddress    string          `json:"ip_address"`
	CandidateIPs []string        `json:"candidate_ips,omitempty"`
	ProbeRange   string          `json:"probe_range,omitempty"`
	Port         int             `json:"port"`
	HasAuthKey   bool            `json:"has_auth_key"`
	Transport    TransportConfig `json:"transport"`
	Schedule     ScheduleConfig  `json:"schedule"`
	IR           IRConfig        `json:"ir"`
	LED          LEDConfig       `json:"led"`
}

func (c AppConfig) Public() PublicConfig {
	return PublicConfig{
		Enabled:      c.Enabled,
		DeviceID:     c.DeviceID,
		Name:         c.Name,
		IPAddress:    c.IPAddress,
		CandidateIPs: append([]string(nil), c.CandidateIPs...),
		ProbeRange:   c.ProbeRange,
		Port:         c.Port,
		HasAuthKey:   strings.TrimSpace(c.AuthKeyHex) != "",
		Transport:    c.Transport,
		Schedule:     c.Schedule,
		IR:           c.IR,
		LED:          c.LED,
	}
}

func DefaultAppConfig() AppConfig {
	return AppConfig{
		Enabled:      true,
		DeviceID:     "cam-bk7252nl-01",
		Name:         "室内整点相机",
		IPAddress:    "192.168.2.143",
		CandidateIPs: []string{"192.168.2.143"},
		ProbeRange:   lanprobe.DefaultDHCPRange,
		Port:         4242,
		Transport: TransportConfig{
			Mode: "direct",
			FallbackSSHTargets: []string{
				"Jiaha@192.168.2.2",
				"Jiaha@192.168.2.3",
				"Jiaha@100.119.227.40",
				"Jiaha@10.88.0.2",
			},
			ConnectTimeoutSec: 8,
		},
		Schedule: ScheduleConfig{
			HourlyEnabled:   true,
			PushMode:        true,
			IntervalMinutes: 10,
			OffsetSeconds:   2,
			RetryDelaysSec:  []int{20, 60},
			TimeoutSec:      15,
			VideoFPS:        6,
			AutoArchiveH264: true,
		},
		IR: IRConfig{
			AutoEnabled:         true,
			Mode:                "auto",
			NightStartHour:      19,
			NightEndHour:        7,
			Pin:                 7,
			WarmupMs:            450,
			TurnOffAfterCapture: true,
			DarkLumaThreshold:   38.0,
		},
		LED: LEDConfig{
			Pin: 22,
		},
	}
}

func (c *AppConfig) Normalize() {
	def := DefaultAppConfig()
	if strings.TrimSpace(c.DeviceID) == "" {
		c.DeviceID = def.DeviceID
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = def.Name
	}
	if strings.TrimSpace(c.IPAddress) == "" {
		c.IPAddress = def.IPAddress
	}
	if c.Port <= 0 || c.Port > 65535 {
		c.Port = def.Port
	}
	if len(c.CandidateIPs) == 0 && c.IPAddress != "" {
		c.CandidateIPs = []string{c.IPAddress}
	}
	c.CandidateIPs = uniqueNonEmpty(c.CandidateIPs)
	if strings.TrimSpace(c.ProbeRange) == "" {
		c.ProbeRange = def.ProbeRange
	}
	c.Transport.Mode = strings.ToLower(strings.TrimSpace(c.Transport.Mode))
	if c.Transport.Mode != "direct" && c.Transport.Mode != "ssh_tunnel" {
		c.Transport.Mode = def.Transport.Mode
	}
	c.Transport.SSHTarget = strings.TrimSpace(c.Transport.SSHTarget)
	c.Transport.FallbackSSHTargets = uniqueNonEmpty(c.Transport.FallbackSSHTargets)
	if c.Transport.ConnectTimeoutSec <= 0 {
		c.Transport.ConnectTimeoutSec = def.Transport.ConnectTimeoutSec
	}
	if c.Schedule.IntervalMinutes <= 0 || c.Schedule.IntervalMinutes > 1440 {
		c.Schedule.IntervalMinutes = def.Schedule.IntervalMinutes
	}
	if c.Schedule.OffsetSeconds < 0 || c.Schedule.OffsetSeconds > 300 {
		c.Schedule.OffsetSeconds = def.Schedule.OffsetSeconds
	}
	if c.Schedule.TimeoutSec <= 0 || c.Schedule.TimeoutSec > 60 {
		c.Schedule.TimeoutSec = def.Schedule.TimeoutSec
	}
	if c.Schedule.VideoFPS <= 0 || c.Schedule.VideoFPS > 60 {
		c.Schedule.VideoFPS = def.Schedule.VideoFPS
	}
	if len(c.Schedule.RetryDelaysSec) == 0 {
		c.Schedule.RetryDelaysSec = def.Schedule.RetryDelaysSec
	}
	c.IR.Mode = strings.ToLower(strings.TrimSpace(c.IR.Mode))
	if c.IR.Mode != "auto" && c.IR.Mode != "always_on" && c.IR.Mode != "always_off" {
		c.IR.Mode = def.IR.Mode
	}
	if c.IR.NightStartHour < 0 || c.IR.NightStartHour > 23 {
		c.IR.NightStartHour = def.IR.NightStartHour
	}
	if c.IR.NightEndHour < 0 || c.IR.NightEndHour > 23 {
		c.IR.NightEndHour = def.IR.NightEndHour
	}
	if c.IR.Pin == 0 {
		c.IR.Pin = def.IR.Pin
	}
	if c.IR.WarmupMs < 0 || c.IR.WarmupMs > 5000 {
		c.IR.WarmupMs = def.IR.WarmupMs
	}
	if c.IR.DarkLumaThreshold < 0 || c.IR.DarkLumaThreshold > 200 {
		c.IR.DarkLumaThreshold = def.IR.DarkLumaThreshold
	}
	if c.LED.Pin == 0 {
		c.LED.Pin = def.LED.Pin
	}
}

func LoadConfig(dir string) (AppConfig, error) {
	cfg := DefaultAppConfig()
	if strings.TrimSpace(dir) == "" {
		dir = "./data/camera"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return cfg, err
	}
	p := filepath.Join(dir, "config.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			if envKey := strings.TrimSpace(os.Getenv("KEEPER_CAMERA_AUTH_KEY")); envKey != "" {
				cfg.AuthKeyHex = envKey
			}
			_ = SaveConfig(dir, cfg)
			return cfg, nil
		}
		return cfg, fmt.Errorf("read camera config: %w", err)
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultAppConfig(), fmt.Errorf("parse camera config: %w", err)
	}
	if envKey := strings.TrimSpace(os.Getenv("KEEPER_CAMERA_AUTH_KEY")); envKey != "" {
		cfg.AuthKeyHex = envKey
	}
	cfg.Normalize()
	return cfg, nil
}

func SaveConfig(dir string, cfg AppConfig) error {
	if strings.TrimSpace(dir) == "" {
		dir = "./data/camera"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cfg.Normalize()
	return fileutil.WriteJSONAtomic(filepath.Join(dir, "config.json"), cfg, 0o600)
}
