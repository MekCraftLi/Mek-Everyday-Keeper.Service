package camera

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/model"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

type telemetrySnapshot struct {
	sysInfo   *SysInfo
	camInfo   *CamInfo
	charging  *bool
	irOn      *bool
	ledOn     *bool
	batteryMV *int
}

func (s *Service) readTelemetry(ctx context.Context, client *RPCClient, cfg AppConfig) (telemetrySnapshot, error) {
	var tel telemetrySnapshot
	t := 4 * time.Second
	si, err := client.SysInfo(ctx, t)
	if err != nil {
		if isTransportErr(err) {
			return tel, err
		}
	} else {
		tel.sysInfo = si
	}
	if ci, err := client.CamInfo(ctx, t); err == nil {
		tel.camInfo = ci
	}
	if lv, err := client.GpioGet(ctx, gpioChargePin, t); err == nil {
		b := lv != 0
		tel.charging = &b
	}
	if lv, err := client.GpioGet(ctx, cfg.IR.Pin, t); err == nil {
		b := lv != 0
		tel.irOn = &b
	}
	if lv, err := client.GpioGet(ctx, cfg.LED.Pin, t); err == nil {
		b := lv != 0
		tel.ledOn = &b
	}
	if adc, err := client.AdcRead(ctx, nil, t); err == nil && adc.Valid && adc.MV > 0 {
		// Firmware already applies the 1:2 battery divider on channel 0.
		mv := int(adc.MV)
		tel.batteryMV = &mv
	}
	return tel, nil
}

// batteryPercentFromMV estimates 1S LiPo state-of-charge (0..100%) from
// measured ADC voltage (mV), using separate curves for charging vs discharging
// calibrated from the BK7252NL full discharge/float telemetry.
func batteryPercentFromMV(mv int, charging bool) int {
	type pt struct{ mv, pct int }
	var curve []pt
	if charging {
		curve = []pt{
			{2500, 0},
			{2760, 5},
			{2805, 15},
			{2840, 40},
			{2875, 65},
			{2905, 88},
			{2924, 100},
		}
	} else {
		curve = []pt{
			{1612, 0},
			{2348, 5},
			{2452, 10},
			{2502, 20},
			{2542, 30},
			{2562, 40},
			{2582, 50},
			{2608, 60},
			{2644, 70},
			{2670, 80},
			{2684, 90},
			{2740, 100},
		}
	}
	if mv <= curve[0].mv {
		return 0
	}
	last := curve[len(curve)-1]
	if mv >= last.mv {
		return 100
	}
	for i := 1; i < len(curve); i++ {
		if mv <= curve[i].mv {
			lo, hi := curve[i-1], curve[i]
			return lo.pct + (mv-lo.mv)*(hi.pct-lo.pct)/(hi.mv-lo.mv)
		}
	}
	return 100
}

func (s *Service) applyTelemetry(cfg AppConfig, nowMs int64, ip, via string, tel telemetrySnapshot) {
	s.stateMu.Lock()
	s.status.Online = true
	s.status.DeviceID = cfg.DeviceID
	s.status.Name = cfg.Name
	s.status.IP = ip
	s.status.ViaTarget = via
	s.status.TransportMode = cfg.Transport.Mode
	s.status.LastProbeAt = nowMs
	s.status.LastError = ""
	if tel.sysInfo != nil {
		s.status.FirmwareVer = tel.sysInfo.FirmwareVer
		s.status.UptimeMs = tel.sysInfo.UptimeMs
		rssi := tel.sysInfo.RSSI
		s.status.RSSI = &rssi
		heap := tel.sysInfo.FreeHeap
		s.status.FreeHeap = &heap
	}
	if tel.camInfo != nil {
		s.status.SensorChip = tel.camInfo.ChipID
		if tel.camInfo.Width > 0 && tel.camInfo.Height > 0 {
			s.status.SensorRes = fmt.Sprintf("%dx%d", tel.camInfo.Width, tel.camInfo.Height)
		}
	}
	if tel.charging != nil {
		s.status.Charging = tel.charging
	}
	if tel.batteryMV != nil {
		s.status.BatteryMV = tel.batteryMV
	}
	if s.status.BatteryMV != nil && (tel.batteryMV != nil || tel.charging != nil) {
		charging := s.status.Charging != nil && *s.status.Charging
		pct := batteryPercentFromMV(*s.status.BatteryMV, charging)
		s.status.BatteryPct = &pct
	}
	if tel.irOn != nil {
		s.status.IROn = tel.irOn
	}
	if tel.ledOn != nil {
		s.status.LEDOn = tel.ledOn
	}
	s.stateMu.Unlock()

	if s.db != nil {
		_ = s.db.UpsertDevice(context.Background(), model.Device{
			ID:         cfg.DeviceID,
			Name:       cfg.Name,
			OS:         DeviceOS,
			LastSeenAt: nowMs,
		})
	}
}


func (s *Service) GetOverview(ctx context.Context, dateISO string) (OverviewResponse, error) {
	now := time.Now()
	loc := now.Location()
	if strings.TrimSpace(dateISO) == "" {
		dateISO = now.Format("2006-01-02")
	}
	dayStart, err := time.ParseInLocation("2006-01-02", dateISO, loc)
	if err != nil {
		dayStart = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		dateISO = dayStart.Format("2006-01-02")
	}
	dayEnd := dayStart.Add(24*time.Hour - time.Millisecond)

	cfg := s.Config()
	status := s.snapshotStatus()
	status.PushMode = cfg.Schedule.PushMode
	if cfg.Enabled && cfg.Schedule.HourlyEnabled {
		status.NextHourlyAt = nextScheduledTime(now, cfg.Schedule.IntervalMinutes, cfg.Schedule.OffsetSeconds).UnixMilli()
	}

	// Query assets for the selected day and last 30 days.
	var dayAssets []sqlite.AssetWithAnnotations
	if s.db != nil {
		dayAssets, _ = s.db.QueryAssetsAllChronological(ctx, AssetKindCameraSnapshot, "", cfg.DeviceID, dayStart.UTC().UnixMilli(), dayEnd.UTC().UnixMilli(), false)
		monthStart := now.Add(-30 * 24 * time.Hour).UTC().UnixMilli()
		monthAssets, _ := s.db.QueryAssets(ctx, AssetKindCameraSnapshot, "", cfg.DeviceID, monthStart, now.UTC().UnixMilli(), 5000, false)
		var totalBytes int64
		for _, a := range monthAssets {
			totalBytes += a.SizeBytes
		}
		status.MonthCount = len(monthAssets)
		status.MonthBytes = totalBytes
		if status.LastAssetID == "" && len(monthAssets) > 0 {
			status.LastAssetID = monthAssets[0].ID
			status.LastCaptureAt = monthAssets[0].CapturedAt
		}
	}

	// Index history attempts by slot hour for the selected date.
	s.stateMu.RLock()
	histCopy := append([]AttemptRecord(nil), s.history...)
	s.stateMu.RUnlock()

	failedByHour := make(map[int]AttemptRecord)
	for _, r := range histCopy {
		if strings.HasPrefix(r.SlotHour, dateISO+" ") && !r.Success {
			if h, perr := strconv.Atoi(strings.TrimPrefix(r.SlotHour, dateISO+" ")); perr == nil && h >= 0 && h < 24 {
				failedByHour[h] = r
			}
		}
	}

	// Build snapshots list & map best asset per hour (prefer latest in that hour).
	daySnapshots := make([]SnapshotItem, 0, len(dayAssets))
	slotAsset := make(map[int]SnapshotItem)
	hourCounts := make(map[int]int)
	intervalMin := cfg.Schedule.IntervalMinutes
	if intervalMin <= 0 {
		intervalMin = 10
	}
	okIntervalSlots := make(map[int]bool)
	for _, a := range dayAssets {
		tLocal := time.UnixMilli(a.CapturedAt).In(loc)
		h := tLocal.Hour()
		item := SnapshotItem{
			AssetID:    a.ID,
			CapturedAt: a.CapturedAt,
			SizeBytes:  a.SizeBytes,
			Hour:       h,
			Trigger:    "hourly",
		}
		if a.Width != nil {
			item.Width = *a.Width
		}
		if a.Height != nil {
			item.Height = *a.Height
		}
		if len(a.Metadata) > 0 {
			var m map[string]any
			if json.Unmarshal(a.Metadata, &m) == nil {
				if v, ok := m["trigger"].(string); ok && v != "" {
					item.Trigger = v
				}
				if v, ok := m["ir_used"].(bool); ok {
					item.IRUsed = v
				}
				if v, ok := m["ir_reason"].(string); ok {
					item.IRReason = v
				}
				if v, ok := m["mean_luma"].(float64); ok {
					val := v
					item.MeanLuma = &val
				}
				if v, ok := m["capture_ms"].(float64); ok {
					item.CaptureMs = int64(v)
				}
			}
		}
		daySnapshots = append(daySnapshots, item)
		hourCounts[h]++
		slotIdx := (h*60 + tLocal.Minute()) / intervalMin
		okIntervalSlots[slotIdx] = true
		prev, exists := slotAsset[h]
		if !exists || item.CapturedAt > prev.CapturedAt {
			slotAsset[h] = item
		}
	}
	sort.Slice(daySnapshots, func(i, j int) bool {
		return daySnapshots[i].CapturedAt > daySnapshots[j].CapturedAt
	})

	isToday := dateISO == now.Format("2006-01-02")
	isFutureDay := dayStart.After(time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 59, 0, loc))
	curHour := now.Hour()

	slots := make([]HourlySlot, 24)
	for h := 0; h < 24; h++ {
		sl := HourlySlot{
			Hour:  h,
			Label: fmt.Sprintf("%02d:00", h),
			Count: hourCounts[h],
		}
		if item, ok := slotAsset[h]; ok {
			sl.Status = "ok"
			sl.AssetID = item.AssetID
			sl.CapturedAt = item.CapturedAt
			sl.SizeBytes = item.SizeBytes
			sl.Width = item.Width
			sl.Height = item.Height
			sl.CaptureMs = item.CaptureMs
			sl.MeanLuma = item.MeanLuma
			sl.IRUsed = item.IRUsed
			sl.IRReason = item.IRReason
			sl.Trigger = item.Trigger
		} else if fail, hasFail := failedByHour[h]; hasFail {
			sl.Status = "failed"
			sl.Attempts = fail.Attempts
			sl.Error = fail.Error
			sl.CapturedAt = fail.TS
		} else if isFutureDay || (isToday && h > curHour) {
			sl.Status = "pending"
		} else {
			sl.Status = "missed"
		}
		slots[h] = sl
	}

	slotsPerDay := (1440 + intervalMin - 1) / intervalMin
	expectedCount := slotsPerDay
	if isFutureDay {
		expectedCount = 0
	} else if isToday {
		curSlotIdx := (now.Hour()*60 + now.Minute()) / intervalMin
		expectedCount = curSlotIdx + 1
		if expectedCount > slotsPerDay {
			expectedCount = slotsPerDay
		}
	}
	okCount := len(okIntervalSlots)
	if expectedCount > 0 && okCount > expectedCount {
		okCount = expectedCount
	}

	status.TodayOK = okCount
	status.TodayExpected = expectedCount
	if expectedCount > 0 {
		pct := math.Round((float64(okCount)/float64(expectedCount))*1000) / 10
		status.TodayPct = &pct
	}

	// Recent 60 attempts descending.
	recent := make([]AttemptRecord, 0, 60)
	for i := len(histCopy) - 1; i >= 0 && len(recent) < 60; i-- {
		recent = append(recent, histCopy[i])
	}

	return OverviewResponse{
		Date:           dateISO,
		ServerTimeMs:   now.UTC().UnixMilli(),
		Status:         status,
		Config:         cfg.Public(),
		Slots:          slots,
		DaySnapshots:   daySnapshots,
		RecentAttempts: recent,
		DayVideo:       s.GetVideoInfo(dateISO),
		Videos:         s.ListVideos(),
	}, nil
}

func (s *Service) snapshotStatus() LiveStatus {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.status
}

// NoteMetricSamples keeps live camera battery telemetry fresh from the 10-minute
// HTTP metrics batches, even when an accompanying image push fails or is delayed.
func (s *Service) NoteMetricSamples(samples []model.MetricSample) {
	cfg := s.Config()
	if cfg.DeviceID == "" || len(samples) == 0 {
		return
	}
	var newestBattTS, newestChgTS int64
	var battMV *int
	var charging *bool
	for _, sm := range samples {
		if sm.DeviceID != cfg.DeviceID {
			continue
		}
		switch sm.Metric {
		case "camera.battery_mv":
			if sm.TS >= newestBattTS && sm.Value > 0 {
				newestBattTS = sm.TS
				v := int(math.Round(sm.Value))
				battMV = &v
			}
		case "camera.charging":
			if sm.TS >= newestChgTS {
				newestChgTS = sm.TS
				b := sm.Value >= 0.5
				charging = &b
			}
		}
	}
	if battMV == nil && charging == nil {
		return
	}
	s.stateMu.Lock()
	if battMV != nil {
		s.status.BatteryMV = battMV
	}
	if charging != nil {
		s.status.Charging = charging
	}
	if s.status.BatteryMV != nil {
		ch := s.status.Charging != nil && *s.status.Charging
		pct := batteryPercentFromMV(*s.status.BatteryMV, ch)
		s.status.BatteryPct = &pct
	}
	s.stateMu.Unlock()
}

func (s *Service) ingestMetrics(ctx context.Context, deviceID string, ts int64, online bool, si *SysInfo, charging *bool, batteryMV *int, irOn *bool, captureMs, photoBytes, meanLuma *float64) {
	if s.db == nil || deviceID == "" {
		return
	}
	const minValidEpochMs int64 = 946684800000 // 2000-01-01T00:00:00Z
	nowMs := time.Now().UTC().UnixMilli()
	if ts < minValidEpochMs || ts > nowMs+24*3600*1000 {
		ts = nowMs
	}
	onVal := 0.0
	if online {
		onVal = 1.0
	}
	samples := []model.MetricSample{
		{DeviceID: deviceID, Metric: "camera.online", TS: ts, Value: onVal},
	}
	if si != nil {
		samples = append(samples,
			model.MetricSample{DeviceID: deviceID, Metric: "camera.rssi", TS: ts, Value: float64(si.RSSI)},
			model.MetricSample{DeviceID: deviceID, Metric: "camera.free_heap", TS: ts, Value: float64(si.FreeHeap)},
		)
	}
	if charging != nil {
		v := 0.0
		if *charging {
			v = 1.0
		}
		samples = append(samples, model.MetricSample{DeviceID: deviceID, Metric: "camera.charging", TS: ts, Value: v})
	}
	if batteryMV != nil {
		samples = append(samples, model.MetricSample{DeviceID: deviceID, Metric: "camera.battery_mv", TS: ts, Value: float64(*batteryMV)})
	}
	if irOn != nil {
		v := 0.0
		if *irOn {
			v = 1.0
		}
		samples = append(samples, model.MetricSample{DeviceID: deviceID, Metric: "camera.ir_on", TS: ts, Value: v})
	}
	if captureMs != nil {
		samples = append(samples, model.MetricSample{DeviceID: deviceID, Metric: "camera.capture_ms", TS: ts, Value: *captureMs})
	}
	if photoBytes != nil {
		samples = append(samples, model.MetricSample{DeviceID: deviceID, Metric: "camera.photo_bytes", TS: ts, Value: *photoBytes})
	}
	if meanLuma != nil {
		samples = append(samples, model.MetricSample{DeviceID: deviceID, Metric: "camera.mean_luma", TS: ts, Value: *meanLuma})
	}
	_, _ = s.db.IngestMetrics(ctx, samples)
}


type BatteryPoint struct {
	TS       int64 `json:"ts"`
	MV       int   `json:"mv"`
	Charging *bool `json:"charging,omitempty"`
}

type BatteryHistoryResponse struct {
	DeviceID   string         `json:"device_id"`
	FromMS     int64          `json:"from_ms"`
	ToMS       int64          `json:"to_ms"`
	Count      int            `json:"count"`
	CurrentMV  *int           `json:"current_mv,omitempty"`
	MinMV      *int           `json:"min_mv,omitempty"`
	MaxMV      *int           `json:"max_mv,omitempty"`
	Charging   *bool          `json:"charging,omitempty"`
	RateMVPerH *float64       `json:"rate_mv_per_h,omitempty"`
	Points     []BatteryPoint `json:"points"`
}

func (s *Service) GetBatteryHistory(ctx context.Context, hours int) (BatteryHistoryResponse, error) {
	if hours <= 0 {
		hours = 6
	}
	if hours > 168 {
		hours = 168
	}
	cfg := s.Config()
	toMs := time.Now().UTC().UnixMilli()
	fromMs := toMs - int64(hours)*3600*1000
	resp := BatteryHistoryResponse{
		DeviceID: cfg.DeviceID,
		FromMS:   fromMs,
		ToMS:     toMs,
		Points:   []BatteryPoint{},
	}
	if s.db == nil || cfg.DeviceID == "" {
		return resp, nil
	}

	mvSamples, err := s.db.QueryMetricSamplesRange(ctx, cfg.DeviceID, "camera.battery_mv", fromMs, toMs)
	if err != nil {
		return resp, err
	}
	chgSamples, _ := s.db.QueryMetricSamplesRange(ctx, cfg.DeviceID, "camera.charging", fromMs, toMs)

	points := make([]BatteryPoint, 0, len(mvSamples))
	chgIdx := 0
	var minMV, maxMV int
	for i, m := range mvSamples {
		mv := int(math.Round(m.Value))
		for chgIdx+1 < len(chgSamples) && chgSamples[chgIdx+1].TS <= m.TS {
			chgIdx++
		}
		var chg *bool
		if chgIdx < len(chgSamples) && math.Abs(float64(m.TS-chgSamples[chgIdx].TS)) <= 90_000 {
			b := chgSamples[chgIdx].Value >= 0.5
			chg = &b
		}
		if i == 0 || mv < minMV {
			minMV = mv
		}
		if i == 0 || mv > maxMV {
			maxMV = mv
		}
		points = append(points, BatteryPoint{TS: m.TS, MV: mv, Charging: chg})
	}

	resp.Count = len(points)
	if len(points) > 0 {
		last := points[len(points)-1]
		cur := last.MV
		resp.CurrentMV = &cur
		resp.MinMV = &minMV
		resp.MaxMV = &maxMV
		resp.Charging = last.Charging

		// Compute recent charge/discharge rate (mV/h) over up to last 15 minutes (min 60s span).
		cutoff := last.TS - 15*60*1000
		startIdx := len(points) - 1
		for startIdx > 0 && points[startIdx-1].TS >= cutoff {
			startIdx--
		}
		if startIdx == len(points)-1 && len(points) >= 2 {
			startIdx = 0
		}
		spanMs := last.TS - points[startIdx].TS
		if spanMs >= 60_000 {
			rate := float64(last.MV-points[startIdx].MV) / (float64(spanMs) / 3_600_000.0)
			rate = math.Round(rate*10) / 10
			resp.RateMVPerH = &rate
		}
	}

	// Downsample only for large windows while preserving endpoints.
	const maxPoints = 1200
	if len(points) > maxPoints {
		step := float64(len(points)-1) / float64(maxPoints-1)
		ds := make([]BatteryPoint, 0, maxPoints)
		for i := 0; i < maxPoints-1; i++ {
			ds = append(ds, points[int(math.Round(float64(i)*step))])
		}
		ds = append(ds, points[len(points)-1])
		points = ds
	}
	resp.Points = points
	return resp, nil
}
