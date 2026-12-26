package energy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

const energyCacheTTL = 60 * time.Second

type cacheVersionKey struct {
	acMaxID      int64
	meterMaxID   int64
	weatherMaxID int64
	alertMaxID   int64
	cfgHash      string
}

type cacheEntry struct {
	key       cacheVersionKey
	createdAt time.Time
	value     any
}

type computeCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
}

func newComputeCache() *computeCache {
	return &computeCache{entries: make(map[string]cacheEntry)}
}

func (c *computeCache) get(name string, key cacheVersionKey, now time.Time) (any, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	e, ok := c.entries[name]
	c.mu.RUnlock()
	if !ok || e.key != key || now.Sub(e.createdAt) >= energyCacheTTL {
		return nil, false
	}
	return e.value, true
}

func (c *computeCache) set(name string, key cacheVersionKey, now time.Time, val any) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries[name] = cacheEntry{key: key, createdAt: now, value: val}
	c.mu.Unlock()
}

func (s *Service) cacheVersion(ctx context.Context, cfg AppConfig) cacheVersionKey {
	var k cacheVersionKey
	readDB := s.db.Read()
	_ = readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM energy_ac_samples`).Scan(&k.acMaxID)
	_ = readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM energy_meter_samples`).Scan(&k.meterMaxID)
	_ = readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM energy_weather_samples`).Scan(&k.weatherMaxID)
	_ = readDB.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM energy_alerts`).Scan(&k.alertMaxID)
	if raw, err := json.Marshal(cfg); err == nil {
		sum := sha256.Sum256(raw)
		k.cfgHash = hex.EncodeToString(sum[:8])
	}
	return k
}

// DashboardStats returns cached dashboard stats invalidated by new samples or config changes.
func (s *Service) DashboardStats(ctx context.Context, cfg AppConfig, now time.Time) (map[string]any, error) {
	ver := s.cacheVersion(ctx, cfg)
	if v, ok := s.cache.get("dashboard", ver, now); ok {
		return v.(map[string]any), nil
	}
	stats, err := ComputeDashboardStats(ctx, cfg, s.db.Read(), now)
	if err == nil {
		s.cache.set("dashboard", ver, now, stats)
	}
	return stats, err
}

// AcStats returns cached AC stats invalidated by new samples or config changes.
func (s *Service) AcStats(ctx context.Context, cfg AppConfig, now time.Time) (map[string]any, error) {
	ver := s.cacheVersion(ctx, cfg)
	if v, ok := s.cache.get("ac_stats", ver, now); ok {
		return v.(map[string]any), nil
	}
	stats, err := ComputeAcStats(ctx, s.db.Read(), now.Unix())
	if err == nil {
		s.cache.set("ac_stats", ver, now, stats)
	}
	return stats, err
}

// AcThermalModel returns cached thermal modeling when policyOverride is nil; bypasses cache for live what-if tuning.
func (s *Service) AcThermalModel(ctx context.Context, cfg AppConfig, policyOverride *ThermostatPolicy, now time.Time) (*AcModelReport, error) {
	if policyOverride != nil {
		return ComputeAcThermalModel(ctx, s.db.Read(), cfg, policyOverride, now)
	}
	ver := s.cacheVersion(ctx, cfg)
	if v, ok := s.cache.get("ac_model", ver, now); ok {
		return v.(*AcModelReport), nil
	}
	rep, err := ComputeAcThermalModel(ctx, s.db.Read(), cfg, nil, now)
	if err == nil {
		s.cache.set("ac_model", ver, now, rep)
	}
	return rep, err
}

// Service-scoped wrappers reducing direct s.db.Read()/Write() coupling in HTTP handlers.
func (s *Service) QueryMeterSamples(ctx context.Context, rangeKey string, recentLimit int) ([]MeterSampleRecord, error) {
	return QueryMeterSamples(ctx, s.db.Read(), rangeKey, recentLimit)
}
func (s *Service) QueryAcSamples(ctx context.Context, rangeKey string, recentLimit, maxPoints int) ([]AcSampleRecord, error) {
	return QueryAcSamples(ctx, s.db.Read(), rangeKey, recentLimit, maxPoints)
}
func (s *Service) DailySummary(ctx context.Context, days int, nowTS int64) ([]DailySummaryItem, error) {
	return ComputeDailySummary(ctx, s.db.Read(), days, nowTS)
}
func (s *Service) RecentAlerts(ctx context.Context, limit int) ([]AlertRecord, error) {
	return QueryRecentAlerts(ctx, s.db.Read(), limit)
}
func (s *Service) LatestAcRawAttributes(ctx context.Context) map[string]any {
	return GetLatestAcRawAttributes(ctx, s.db.Read())
}
func (s *Service) LastAcSample(ctx context.Context, where string) (*AcSampleRecord, error) {
	return GetLastAcSample(ctx, s.db.Read(), where)
}
func (s *Service) LastMeterSample(ctx context.Context, okOnly bool) (*MeterSampleRecord, error) {
	return GetLastMeterSample(ctx, s.db.Read(), okOnly)
}
func (s *Service) InsertThermalFeedback(ctx context.Context, rec *ThermalFeedbackRecord) (int64, error) {
	return InsertThermalFeedback(ctx, s.db.Write(), rec)
}
func (s *Service) ExportMeterSamples(ctx context.Context) ([]MeterSampleRecord, error) {
	return QueryAllMeterSamplesExport(ctx, s.db.Read())
}
func (s *Service) ExportAcSamples(ctx context.Context) ([]AcSampleRecord, error) {
	return QueryAllAcSamplesExport(ctx, s.db.Read())
}
