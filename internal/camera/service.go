package camera

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/assets"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const (
	AssetKindCameraSnapshot       = "camera_snapshot"
	DeviceOS                      = "freertos-bk7252nl"
	gpioChargePin           uint8 = 4
	maxHistoryRecords             = 2500
)

type AttemptRecord struct {
	TS          int64    `json:"ts"`
	SlotHour    string   `json:"slot_hour"` // "YYYY-MM-DD HH" in local tz
	Trigger     string   `json:"trigger"`   // "hourly" | "manual"
	Success     bool     `json:"success"`
	AssetID     string   `json:"asset_id,omitempty"`
	SizeBytes   int64    `json:"size_bytes,omitempty"`
	Width       int      `json:"width,omitempty"`
	Height      int      `json:"height,omitempty"`
	CaptureMs   int64    `json:"capture_ms,omitempty"`
	MeanLuma    *float64 `json:"mean_luma,omitempty"`
	IRUsed      bool     `json:"ir_used"`
	IRReason    string   `json:"ir_reason,omitempty"`
	CRCOK       bool     `json:"crc_ok"`
	Attempts    int      `json:"attempts"`
	Error       string   `json:"error,omitempty"`
	ViaTarget   string   `json:"via_target,omitempty"`
	IP          string   `json:"ip,omitempty"`
	FirmwareVer string   `json:"firmware_ver,omitempty"`
	RSSI        *int     `json:"rssi,omitempty"`
	FreeHeap    *uint32  `json:"free_heap,omitempty"`
	BatteryMV   *int     `json:"battery_mv,omitempty"`
	Charging    *bool    `json:"charging,omitempty"`
}

type LiveStatus struct {
	Online        bool     `json:"online"`
	DeviceID      string   `json:"device_id"`
	Name          string   `json:"name"`
	FirmwareVer   string   `json:"firmware_ver,omitempty"`
	UptimeMs      uint32   `json:"uptime_ms,omitempty"`
	IP            string   `json:"ip,omitempty"`
	ViaTarget     string   `json:"via_target,omitempty"`
	TransportMode string   `json:"transport_mode"`
	RSSI          *int     `json:"rssi,omitempty"`
	FreeHeap      *uint32  `json:"free_heap,omitempty"`
	Charging      *bool    `json:"charging,omitempty"`
	BatteryMV     *int     `json:"battery_mv,omitempty"`
	BatteryPct    *int     `json:"battery_pct,omitempty"`
	IROn          *bool    `json:"ir_on,omitempty"`
	LEDOn         *bool    `json:"led_on,omitempty"`
	SafeMode      *bool    `json:"safe_mode,omitempty"`
	PushMode      bool     `json:"push_mode"`
	SensorChip    string   `json:"sensor_chip,omitempty"`
	SensorRes     string   `json:"sensor_res,omitempty"`
	LastProbeAt   int64    `json:"last_probe_at,omitempty"`
	LastCaptureAt int64    `json:"last_capture_at,omitempty"`
	LastAssetID   string   `json:"last_asset_id,omitempty"`
	LastError     string   `json:"last_error,omitempty"`
	NextHourlyAt  int64    `json:"next_hourly_at,omitempty"`
	Busy          bool     `json:"busy"`
	TodayOK       int      `json:"today_ok"`
	TodayExpected int      `json:"today_expected"`
	TodayPct      *float64 `json:"today_success_pct,omitempty"`
	MonthCount    int      `json:"month_count"`
	MonthBytes    int64    `json:"month_bytes"`
}

type HourlySlot struct {
	Hour       int      `json:"hour"`
	Label      string   `json:"label"`
	Status     string   `json:"status"` // "ok" | "failed" | "missed" | "pending"
	Count      int      `json:"count,omitempty"`
	AssetID    string   `json:"asset_id,omitempty"`
	CapturedAt int64    `json:"captured_at,omitempty"`
	SizeBytes  int64    `json:"size_bytes,omitempty"`
	Width      int      `json:"width,omitempty"`
	Height     int      `json:"height,omitempty"`
	CaptureMs  int64    `json:"capture_ms,omitempty"`
	MeanLuma   *float64 `json:"mean_luma,omitempty"`
	IRUsed     bool     `json:"ir_used"`
	IRReason   string   `json:"ir_reason,omitempty"`
	Trigger    string   `json:"trigger,omitempty"`
	Attempts   int      `json:"attempts,omitempty"`
	Error      string   `json:"error,omitempty"`
}

type OverviewResponse struct {
	Date           string             `json:"date"`
	ServerTimeMs   int64              `json:"server_time_ms"`
	Status         LiveStatus         `json:"status"`
	Config         PublicConfig       `json:"config"`
	Slots          []HourlySlot       `json:"slots"`
	DaySnapshots   []SnapshotItem     `json:"day_snapshots"`
	RecentAttempts []AttemptRecord    `json:"recent_attempts"`
	DayVideo       *VideoArchiveInfo  `json:"day_video,omitempty"`
	Videos         []VideoArchiveInfo `json:"videos,omitempty"`
}

type SnapshotItem struct {
	AssetID    string   `json:"asset_id"`
	CapturedAt int64    `json:"captured_at"`
	SizeBytes  int64    `json:"size_bytes"`
	Width      int      `json:"width"`
	Height     int      `json:"height"`
	Trigger    string   `json:"trigger"`
	IRUsed     bool     `json:"ir_used"`
	IRReason   string   `json:"ir_reason,omitempty"`
	MeanLuma   *float64 `json:"mean_luma,omitempty"`
	CaptureMs  int64    `json:"capture_ms,omitempty"`
	Hour       int      `json:"hour"`
}

type ControlRequest struct {
	HourlyEnabled       *bool    `json:"hourly_enabled,omitempty"`
	IntervalMinutes     *int     `json:"interval_minutes,omitempty"`
	AutoArchiveH264     *bool    `json:"auto_archive_h264,omitempty"`
	IRMode              *string  `json:"ir_mode,omitempty"` // "auto" | "always_on" | "always_off"
	IRAutoEnabled       *bool    `json:"ir_auto_enabled,omitempty"`
	TurnOffAfterCapture *bool    `json:"turn_off_after_capture,omitempty"`
	NightStartHour      *int     `json:"night_start_hour,omitempty"`
	NightEndHour        *int     `json:"night_end_hour,omitempty"`
	DarkLumaThreshold   *float64 `json:"dark_luma_threshold,omitempty"`
	IRLevel             *bool    `json:"ir_level,omitempty"`  // immediate GPIO7 set
	LEDLevel            *bool    `json:"led_level,omitempty"` // immediate GPIO22 set
}

type Service struct {
	db         *sqlite.DB
	assetStore *assets.Store
	dir        string
	tunnel     *PersistentTunnel

	opMu         sync.Mutex // serializes camera RPC operations
	videoMu      sync.Mutex // serializes H.264 video synthesis
	streamMu     sync.Mutex
	streamCancel context.CancelFunc
	latestFrame  *cachedStreamFrame
	stateMu      sync.RWMutex
	cfg          AppConfig
	status       LiveStatus
	history      []AttemptRecord
	lastPushAt   time.Time
	cancelFn     context.CancelFunc
	wg           sync.WaitGroup
}

func NewService(db *sqlite.DB, assetStore *assets.Store, dir string) *Service {
	if strings.TrimSpace(dir) == "" {
		dir = "./data/camera"
	}
	cfg, err := LoadConfig(dir)
	if err != nil {
		log.Printf("[camera] config load warning: %v", err)
		cfg = DefaultAppConfig()
	}
	s := &Service{
		db:         db,
		assetStore: assetStore,
		dir:        dir,
		tunnel:     NewPersistentTunnel(),
		cfg:        cfg,
		status: LiveStatus{
			DeviceID:      cfg.DeviceID,
			Name:          cfg.Name,
			IP:            cfg.IPAddress,
			TransportMode: cfg.Transport.Mode,
		},
	}
	s.loadHistory()
	return s
}

func (s *Service) Start(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	s.cancelFn = cancel

	// Register device entry immediately so it appears in /api/v1/devices.
	s.stateMu.RLock()
	cfg := s.cfg
	s.stateMu.RUnlock()
	if cfg.Enabled && s.db != nil {
		_ = s.db.UpsertDevice(runCtx, model.Device{
			ID:         cfg.DeviceID,
			Name:       cfg.Name,
			OS:         DeviceOS,
			LastSeenAt: time.Now().UTC().UnixMilli(),
		})
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.schedulerLoop(runCtx)
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.telemetryLoop(runCtx)
	}()
}

func (s *Service) isStreamActive() bool {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	return s.streamCancel != nil
}

// telemetryLoop samples battery voltage & charging state every 30s when no live stream is active.
func (s *Service) telemetryLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfg := s.Config()
			if !cfg.Enabled || cfg.Schedule.PushMode || s.isStreamActive() {
				continue
			}
			pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			_, _ = s.Probe(pctx)
			cancel()
		}
	}
}

func (s *Service) Close() {
	if s.cancelFn != nil {
		s.cancelFn()
	}
	s.wg.Wait()
	if s.tunnel != nil {
		s.tunnel.Close()
	}
}

func (s *Service) Config() AppConfig {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.cfg
}

func (s *Service) UpdateConfig(next AppConfig) (AppConfig, error) {
	s.stateMu.Lock()
	// Preserve existing auth key if omitted in patch.
	if strings.TrimSpace(next.AuthKeyHex) == "" && strings.TrimSpace(s.cfg.AuthKeyHex) != "" {
		next.AuthKeyHex = s.cfg.AuthKeyHex
	}
	next.Normalize()
	if err := SaveConfig(s.dir, next); err != nil {
		s.stateMu.Unlock()
		return AppConfig{}, err
	}
	s.cfg = next
	s.status.DeviceID = next.DeviceID
	s.status.Name = next.Name
	s.status.TransportMode = next.Transport.Mode
	if !s.status.Online && next.IPAddress != "" {
		s.status.IP = next.IPAddress
	}
	s.stateMu.Unlock()
	if next.Transport.Mode == "direct" && s.tunnel != nil {
		s.tunnel.Close()
	}
	return next, nil
}

func (s *Service) schedulerLoop(ctx context.Context) {
	// Light initial probe 4 seconds after startup so UI has live telemetry quickly.
	initTimer := time.NewTimer(4 * time.Second)
	select {
	case <-ctx.Done():
		initTimer.Stop()
		return
	case <-initTimer.C:
		if cfg := s.Config(); cfg.Enabled && !cfg.Schedule.PushMode {
			pctx, cancel := context.WithTimeout(ctx, 18*time.Second)
			_, _ = s.Probe(pctx)
			cancel()
		}
	}

	lastArchiveDate := time.Now().Format("2006-01-02")
	// Archive yesterday's JPEGs into H.264 on startup if enabled and snapshots remain.
	if cfg := s.Config(); cfg.Enabled && cfg.Schedule.AutoArchiveH264 {
		yesterdayISO := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
		go func() {
			vctx, vcancel := context.WithTimeout(ctx, 3*time.Minute)
			defer vcancel()
			_, _ = s.SynthesizeDayVideo(vctx, yesterdayISO, true)
		}()
	}

	for {
		cfg := s.Config()
		nextAt := nextScheduledTime(time.Now(), cfg.Schedule.IntervalMinutes, cfg.Schedule.OffsetSeconds)
		s.stateMu.Lock()
		if cfg.Enabled && cfg.Schedule.HourlyEnabled {
			s.status.NextHourlyAt = nextAt.UnixMilli()
		} else {
			s.status.NextHourlyAt = 0
		}
		s.stateMu.Unlock()

		wait := time.Until(nextAt)
		if wait < time.Second {
			wait = time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		todayISO := time.Now().Format("2006-01-02")
		if todayISO != lastArchiveDate {
			prevDate := lastArchiveDate
			lastArchiveDate = todayISO
			if curCfg := s.Config(); curCfg.Enabled && curCfg.Schedule.AutoArchiveH264 {
				go func(d string) {
					vctx, vcancel := context.WithTimeout(ctx, 3*time.Minute)
					defer vcancel()
					_, _ = s.SynthesizeDayVideo(vctx, d, true)
				}(prevDate)
			}
		}

		cfg = s.Config()
		if !cfg.Enabled || !cfg.Schedule.HourlyEnabled || cfg.Schedule.PushMode {
			continue
		}
		s.runHourlyWithRetries(ctx, cfg)
	}
}

func nextScheduledTime(now time.Time, intervalMin int, offsetSec int) time.Time {
	if intervalMin <= 0 {
		intervalMin = 10
	}
	loc := now.Location()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	elapsedMin := int(now.Sub(dayStart).Minutes())
	slotMin := (elapsedMin / intervalMin) * intervalMin
	candidate := dayStart.Add(time.Duration(slotMin)*time.Minute + time.Duration(offsetSec)*time.Second)
	if !candidate.After(now) {
		candidate = candidate.Add(time.Duration(intervalMin) * time.Minute)
	}
	return candidate
}

func (s *Service) runHourlyWithRetries(ctx context.Context, cfg AppConfig) {
	delays := cfg.Schedule.RetryDelaysSec
	maxAttempts := 1 + len(delays)
	var lastRec AttemptRecord
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		rec, err := s.captureInternal(ctx, "hourly", attempt)
		lastRec = rec
		if err == nil {
			log.Printf("[camera] hourly capture ok: asset=%s %dx%d %dB ir=%v(%s) luma=%.1f via=%s",
				rec.AssetID, rec.Width, rec.Height, rec.SizeBytes, rec.IRUsed, rec.IRReason, ptrFloatVal(rec.MeanLuma), rec.ViaTarget)
			return
		}
		log.Printf("[camera] hourly capture attempt %d/%d failed: %v", attempt, maxAttempts, err)
		if attempt < maxAttempts {
			delay := time.Duration(delays[attempt-1]) * time.Second
			t := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				t.Stop()
				return
			case <-t.C:
			}
		}
	}
	// Record final failed attempt in history once all retries are exhausted.
	s.appendHistory(lastRec)
}

func ptrFloatVal(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func isNightHour(hour, startHour, endHour int) bool {
	if startHour == endHour {
		return false
	}
	if startHour > endHour {
		return hour >= startHour || hour < endHour
	}
	return hour >= startHour && hour < endHour
}


func (s *Service) historyPath() string {
	return filepath.Join(s.dir, "history.json")
}

func (s *Service) loadHistory() {
	raw, err := os.ReadFile(s.historyPath())
	if err != nil {
		return
	}
	var items []AttemptRecord
	if json.Unmarshal(raw, &items) == nil {
		s.history = items
	}
}

func (s *Service) appendHistory(rec AttemptRecord) {
	s.stateMu.Lock()
	s.history = append(s.history, rec)
	if len(s.history) > maxHistoryRecords {
		s.history = s.history[len(s.history)-maxHistoryRecords:]
	}
	snapshot := append([]AttemptRecord(nil), s.history...)
	s.stateMu.Unlock()

	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return
	}
	b, err := json.Marshal(snapshot)
	if err != nil {
		return
	}
	p := s.historyPath()
	tmp := p + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, p)
	}
}


func sleepWithContext(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}


func uniqueNonEmpty(in []string) []string { return conv.UniqueNonEmpty(in) }
