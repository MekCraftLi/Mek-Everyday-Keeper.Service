package routers

import (
	"context"
	"math"
	"path/filepath"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

// RouterLiveState holds metadata and latest measured telemetry for one router.
type RouterLiveState struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	IP          string   `json:"ip"`
	Arch        string   `json:"arch"`
	WANIF       string   `json:"wan_iface"`
	LANIF       string   `json:"lan_iface"`
	TunnelIF    string   `json:"tunnel_iface"`
	DiskMount   string   `json:"disk_mount"`
	Online      bool     `json:"online"`
	LastPollAt  int64    `json:"last_poll_at"`
	LastError   string   `json:"last_error,omitempty"`
	CPUPct      *float64 `json:"cpu_pct,omitempty"`
	MemPct      *float64 `json:"mem_pct,omitempty"`
	MemUsedMB   *float64 `json:"mem_used_mb,omitempty"`
	MemTotalMB  *float64 `json:"mem_total_mb,omitempty"`
	Load1       *float64 `json:"load1,omitempty"`
	Load5       *float64 `json:"load5,omitempty"`
	Load15      *float64 `json:"load15,omitempty"`
	TempC       *float64 `json:"temp_c,omitempty"`
	DiskPct     *float64 `json:"disk_pct,omitempty"`
	DiskUsedMB  *float64 `json:"disk_used_mb,omitempty"`
	DiskTotalMB *float64 `json:"disk_total_mb,omitempty"`
	UptimeSec   *float64 `json:"uptime_sec,omitempty"`
	Conntrack   *int64   `json:"conntrack,omitempty"`
	WANRxBps    *float64 `json:"wan_rx_bps,omitempty"`
	WANTxBps    *float64 `json:"wan_tx_bps,omitempty"`
	TunnelRxBps *float64 `json:"tunnel_rx_bps,omitempty"`
	TunnelTxBps *float64 `json:"tunnel_tx_bps,omitempty"`
}

// OverviewResponse is returned by GET /api/v1/routers/overview.
type OverviewResponse struct {
	Enabled             bool              `json:"enabled"`
	PollIntervalSeconds int               `json:"poll_interval_seconds"`
	Routers             []RouterLiveState `json:"routers"`
}

type prevCounterSnapshot struct {
	tsMs     int64
	cpuTotal uint64
	cpuIdle  uint64
	netDevs  map[string]NetDevCounters
}

// ProbeFunc fetches raw probe output for a router target (injectable for tests).
type ProbeFunc func(ctx context.Context, target RouterTarget) (string, error)

// Service polls configured routers periodically and saves their metrics in SQLite.
type Service struct {
	db      *sqlite.DB
	dataDir string
	cfgPath string
	probeFn ProbeFunc

	mu       sync.RWMutex
	cfg      AppConfig
	live     map[string]RouterLiveState
	prev     map[string]prevCounterSnapshot
	cancelFn context.CancelFunc
	wg       sync.WaitGroup
}

// NewService creates a router telemetry collector service.
func NewService(db *sqlite.DB, dataDir string) *Service {
	cfgPath := filepath.Join(dataDir, "config.json")
	cfg, _ := LoadOrInitConfig(cfgPath)
	s := &Service{
		db:      db,
		dataDir: dataDir,
		cfgPath: cfgPath,
		cfg:     cfg,
		live:    make(map[string]RouterLiveState),
		prev:    make(map[string]prevCounterSnapshot),
	}
	s.probeFn = func(ctx context.Context, target RouterTarget) (string, error) {
		c := s.Config()
		return SSHProbe(ctx, target.SSHTarget, target.DiskMount, s.dataDir, c.SSHTimeoutSeconds)
	}
	s.initLiveFromConfig(cfg)
	return s
}

func (s *Service) initLiveFromConfig(cfg AppConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range cfg.Routers {
		st := s.live[r.ID]
		st.ID = r.ID
		st.Name = r.Name
		st.Role = r.Role
		st.IP = r.IP
		st.Arch = r.Arch
		st.WANIF = r.WANIF
		st.LANIF = r.LANIF
		st.TunnelIF = r.TunnelIF
		st.DiskMount = r.DiskMount
		s.live[r.ID] = st
	}
}

// SetProbeFunc overrides the SSH probe function (for unit tests).
func (s *Service) SetProbeFunc(fn ProbeFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.probeFn = fn
}

// Config returns a copy of the active router monitoring config.
func (s *Service) Config() AppConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.Routers = append([]RouterTarget(nil), s.cfg.Routers...)
	return cp
}

// UpdateConfig validates, persists, and applies updated router monitoring config.
func (s *Service) UpdateConfig(next AppConfig) (AppConfig, error) {
	next = next.Normalize()
	if err := SaveConfig(s.cfgPath, next); err != nil {
		return AppConfig{}, err
	}
	s.mu.Lock()
	s.cfg = next
	s.mu.Unlock()
	s.initLiveFromConfig(next)
	return next, nil
}

// Start registers routers in devices and runs the periodic background collector.
func (s *Service) Start(ctx context.Context) {
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancelFn = cancel
	s.mu.Unlock()

	cfg := s.Config()
	if cfg.Enabled && s.db != nil {
		nowMs := time.Now().UTC().UnixMilli()
		for _, r := range cfg.Routers {
			_ = s.db.UpsertDevice(runCtx, model.Device{
				ID:         r.ID,
				Name:       r.Name,
				OS:         DeviceOS,
				LastSeenAt: nowMs,
			})
		}
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.pollLoop(runCtx)
	}()
}

// Close stops background polling and waits for completion.
func (s *Service) Close() {
	s.mu.RLock()
	cancel := s.cancelFn
	s.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *Service) pollLoop(ctx context.Context) {
	// Baseline poll after 1s, then quick 2s follow-up so CPU & rate deltas populate immediately.
	select {
	case <-ctx.Done():
		return
	case <-time.After(1 * time.Second):
		_, _ = s.ProbeAll(ctx)
	}
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Second):
		_, _ = s.ProbeAll(ctx)
	}

	for {
		interval := time.Duration(s.Config().PollIntervalSeconds) * time.Second
		if interval < 5*time.Second {
			interval = 30 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
			_, _ = s.ProbeAll(ctx)
		}
	}
}

// ProbeAll collects telemetry from all configured routers concurrently and stores samples.
func (s *Service) ProbeAll(ctx context.Context) (OverviewResponse, error) {
	cfg := s.Config()
	if !cfg.Enabled {
		return s.Overview(), nil
	}
	var wg sync.WaitGroup
	for _, r := range cfg.Routers {
		target := r
		wg.Add(1)
		go func() {
			defer wg.Done()
			timeout := time.Duration(cfg.SSHTimeoutSeconds+2) * time.Second
			pctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			s.probeOne(pctx, target, time.Now().UTC().UnixMilli())
		}()
	}
	wg.Wait()
	return s.Overview(), nil
}

func (s *Service) probeOne(ctx context.Context, target RouterTarget, nowMs int64) {
	s.mu.RLock()
	fn := s.probeFn
	s.mu.RUnlock()

	raw, err := fn(ctx, target)
	if err != nil {
		s.recordError(target, nowMs, err.Error())
		return
	}
	parsed, err := ParseProbeOutput(raw)
	if err != nil {
		s.recordError(target, nowMs, err.Error())
		return
	}
	s.applySample(ctx, target, parsed, nowMs)
}

func (s *Service) recordError(target RouterTarget, nowMs int64, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.live[target.ID]
	st.ID = target.ID
	st.Name = target.Name
	st.Role = target.Role
	st.IP = target.IP
	st.Arch = target.Arch
	st.WANIF = target.WANIF
	st.LANIF = target.LANIF
	st.TunnelIF = target.TunnelIF
	st.DiskMount = target.DiskMount
	st.Online = false
	st.LastPollAt = nowMs
	st.LastError = errMsg
	s.live[target.ID] = st
}

func roundTo(v float64, decimals int) float64 {
	return conv.RoundTo(v, decimals)
}

func ptrFloat(v float64) *float64 {
	return conv.Ptr(v)
}

func ptrInt64(v int64) *int64 {
	return conv.Ptr(v)
}

func computeIfaceRateBps(prevMap, curMap map[string]NetDevCounters, iface string, dtSec float64) (rxBps, txBps *float64) {
	if iface == "" || dtSec <= 0 {
		return nil, nil
	}
	prev, okPrev := prevMap[iface]
	cur, okCur := curMap[iface]
	if !okPrev || !okCur {
		return nil, nil
	}
	if cur.RxBytes >= prev.RxBytes {
		v := roundTo(float64(cur.RxBytes-prev.RxBytes)*8.0/dtSec, 0)
		rxBps = &v
	}
	if cur.TxBytes >= prev.TxBytes {
		v := roundTo(float64(cur.TxBytes-prev.TxBytes)*8.0/dtSec, 0)
		txBps = &v
	}
	return rxBps, txBps
}

func (s *Service) applySample(ctx context.Context, target RouterTarget, parsed *ProbeOutput, nowMs int64) {
	s.mu.Lock()
	prev, hasPrev := s.prev[target.ID]
	s.prev[target.ID] = prevCounterSnapshot{
		tsMs:     nowMs,
		cpuTotal: parsed.CPUTotal,
		cpuIdle:  parsed.CPUIdle,
		netDevs:  parsed.NetDevs,
	}

	st := RouterLiveState{
		ID:         target.ID,
		Name:       target.Name,
		Role:       target.Role,
		IP:         target.IP,
		Arch:       target.Arch,
		WANIF:      target.WANIF,
		LANIF:      target.LANIF,
		TunnelIF:   target.TunnelIF,
		DiskMount:  target.DiskMount,
		Online:     true,
		LastPollAt: nowMs,
	}

	var samples []model.MetricSample
	addMetric := func(name string, val float64) {
		samples = append(samples, model.MetricSample{
			DeviceID: target.ID,
			Metric:   name,
			TS:       nowMs,
			Value:    val,
		})
	}

	if hasPrev && nowMs > prev.tsMs {
		dtSec := float64(nowMs-prev.tsMs) / 1000.0
		if parsed.HasCPU && prev.cpuTotal > 0 && parsed.CPUTotal > prev.cpuTotal && parsed.CPUIdle >= prev.cpuIdle {
			dTotal := float64(parsed.CPUTotal - prev.cpuTotal)
			dIdle := float64(parsed.CPUIdle - prev.cpuIdle)
			pct := roundTo(math.Max(0, math.Min(100, (dTotal-dIdle)/dTotal*100.0)), 2)
			st.CPUPct = ptrFloat(pct)
			addMetric("cpu.usage_pct", pct)
		}
		if rx, tx := computeIfaceRateBps(prev.netDevs, parsed.NetDevs, target.WANIF, dtSec); rx != nil || tx != nil {
			if rx != nil {
				st.WANRxBps = rx
				addMetric("net.rx_bps", *rx)
			}
			if tx != nil {
				st.WANTxBps = tx
				addMetric("net.tx_bps", *tx)
			}
		}
		if rx, tx := computeIfaceRateBps(prev.netDevs, parsed.NetDevs, target.TunnelIF, dtSec); rx != nil || tx != nil {
			if rx != nil {
				st.TunnelRxBps = rx
				addMetric("net.tunnel_rx_bps", *rx)
			}
			if tx != nil {
				st.TunnelTxBps = tx
				addMetric("net.tunnel_tx_bps", *tx)
			}
		}
	}

	if parsed.HasMem && parsed.MemTotalKB > 0 {
		pct := roundTo(float64(parsed.MemUsedKB)*100.0/float64(parsed.MemTotalKB), 2)
		usedMB := roundTo(float64(parsed.MemUsedKB)/1024.0, 1)
		totMB := roundTo(float64(parsed.MemTotalKB)/1024.0, 1)
		st.MemPct = ptrFloat(pct)
		st.MemUsedMB = ptrFloat(usedMB)
		st.MemTotalMB = ptrFloat(totMB)
		addMetric("mem.usage_pct", pct)
		addMetric("mem.used_mb", usedMB)
	}
	if parsed.HasLoad {
		l1 := roundTo(parsed.Load1, 2)
		l5 := roundTo(parsed.Load5, 2)
		l15 := roundTo(parsed.Load15, 2)
		st.Load1 = ptrFloat(l1)
		st.Load5 = ptrFloat(l5)
		st.Load15 = ptrFloat(l15)
		addMetric("cpu.load1", l1)
	}
	if parsed.HasTemp {
		t := roundTo(parsed.TempC, 1)
		st.TempC = ptrFloat(t)
		addMetric("thermal.temp_c", t)
	}
	if parsed.HasDisk && parsed.DiskTotalKB > 0 {
		dp := roundTo(parsed.DiskPct, 1)
		du := roundTo(float64(parsed.DiskUsedKB)/1024.0, 1)
		dt := roundTo(float64(parsed.DiskTotalKB)/1024.0, 1)
		st.DiskPct = ptrFloat(dp)
		st.DiskUsedMB = ptrFloat(du)
		st.DiskTotalMB = ptrFloat(dt)
		addMetric("disk.usage_pct", dp)
	}
	if parsed.HasUptime {
		u := math.Round(parsed.UptimeSec)
		st.UptimeSec = ptrFloat(u)
	}
	if parsed.HasConntrack {
		st.Conntrack = ptrInt64(parsed.Conntrack)
		addMetric("router.conntrack", float64(parsed.Conntrack))
	}

	// Preserve any previously computed WAN/CPU values if this poll didn't compute a delta yet.
	if st.CPUPct == nil {
		st.CPUPct = s.live[target.ID].CPUPct
	}
	if st.WANRxBps == nil {
		st.WANRxBps = s.live[target.ID].WANRxBps
		st.WANTxBps = s.live[target.ID].WANTxBps
	}
	if st.TunnelRxBps == nil {
		st.TunnelRxBps = s.live[target.ID].TunnelRxBps
		st.TunnelTxBps = s.live[target.ID].TunnelTxBps
	}
	s.live[target.ID] = st
	s.mu.Unlock()

	if s.db != nil {
		_ = s.db.UpsertDevice(ctx, model.Device{
			ID:         target.ID,
			Name:       target.Name,
			OS:         DeviceOS,
			LastSeenAt: nowMs,
		})
		if len(samples) > 0 {
			_, _ = s.db.IngestMetrics(ctx, samples)
		}
	}
}

// Overview returns current configuration and live states for all configured routers.
func (s *Service) Overview() OverviewResponse {
	cfg := s.Config()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RouterLiveState, 0, len(cfg.Routers))
	for _, r := range cfg.Routers {
		if st, ok := s.live[r.ID]; ok {
			out = append(out, st)
		} else {
			out = append(out, RouterLiveState{
				ID:        r.ID,
				Name:      r.Name,
				Role:      r.Role,
				IP:        r.IP,
				Arch:      r.Arch,
				WANIF:     r.WANIF,
				LANIF:     r.LANIF,
				TunnelIF:  r.TunnelIF,
				DiskMount: r.DiskMount,
			})
		}
	}
	return OverviewResponse{
		Enabled:             cfg.Enabled,
		PollIntervalSeconds: cfg.PollIntervalSeconds,
		Routers:             out,
	}
}
