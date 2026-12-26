package energy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/storage/sqlite"
)

const offlineLogCooldownSec = 1800

type Service struct {
	db      *sqlite.DB
	paths   Paths
	meterMu sync.Mutex
	acMu    sync.Mutex
	tunnel  *PersistentTunnel
	cache   *computeCache
}

func NewService(db *sqlite.DB, dir string) *Service {
	return &Service{
		db:     db,
		paths:  DiscoverPaths(dir),
		tunnel: NewPersistentTunnel(),
		cache:  newComputeCache(),
	}
}

func (s *Service) Paths() Paths {
	return s.paths
}

func (s *Service) Config() AppConfig {
	return LoadAppConfig(s.paths)
}

func (s *Service) Start(ctx context.Context) {
	if !fileExists(s.paths.ConfigPath) && !fileExists(s.paths.CredPath) && !fileExists(s.paths.AcConfigPath) {
		log.Printf("[energy] no config/cred files in %s; background schedulers idle", s.paths.Dir)
		return
	}
	log.Printf("[energy] starting meter & AC workers (dir=%s)", s.paths.Dir)
	go s.runMeterLoop(ctx)
	go s.runAcLoop(ctx)
}

func (s *Service) Close() {
	if s.tunnel != nil {
		s.tunnel.Close()
	}
}

func (s *Service) runMeterLoop(ctx context.Context) {
	for {
		cfg := s.Config()
		next := NextScheduledSlot(time.Now().Local(), cfg.Sampling.IntervalMinutes)
		jitter := time.Duration(rand.Intn(45)) * time.Second
		wait := time.Until(next.Add(jitter))
		if wait < 5*time.Second {
			wait = 5 * time.Second
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if fileExists(s.paths.CredPath) {
			res := s.SampleMeter(ctx, "timer", false, false)
			log.Printf("[energy-meter] scheduled sample ok=%v", res["ok"])
		}
	}
}

func (s *Service) runAcLoop(ctx context.Context) {
	for {
		started := time.Now()
		cfg := s.Config()
		intervalSec := clampInt(cfg.Sampling.AcIntervalSeconds, 10, 3600)
		sleepSec := intervalSec

		if fileExists(s.paths.AcConfigPath) {
			res := s.pollAcOnce(ctx, cfg)
			if errType, _ := res["error_type"].(string); errType == "ac_disabled" || errType == "host_offline" {
				if sleepSec < 60 {
					sleepSec = 60
				}
			}
		} else {
			sleepSec = 60
		}

		wait := time.Duration(sleepSec)*time.Second - time.Since(started)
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
	}
}

func (s *Service) pollAcOnce(ctx context.Context, cfg AppConfig) map[string]any {
	s.acMu.Lock()
	defer s.acMu.Unlock()

	reading, qerr := QueryAcWithTunnel(ctx, s.tunnel, s.paths.AcConfigPath)
	if qerr != nil {
		s.tunnel.Close()
		if qerr.ErrorType != "ac_disabled" {
			logged := s.recordAcErrorThrottled(ctx, qerr.ErrorType, qerr.Message, "daemon")
			if logged {
				log.Printf("[energy-ac] error type=%s msg=%s", qerr.ErrorType, qerr.Message)
			}
		}
		return map[string]any{"ok": false, "error_type": qerr.ErrorType, "message": qerr.Message}
	}

	rec, err := s.recordAcSuccess(ctx, cfg, reading, "daemon", nil)
	if err != nil {
		log.Printf("[energy-ac] record error: %v", err)
		return map[string]any{"ok": false, "error_type": "db_error", "message": err.Error()}
	}
	return map[string]any{"ok": true, "sample": rec}
}

func (s *Service) SampleAcManual(ctx context.Context, source string, meterSampleID *int64) map[string]any {
	s.acMu.Lock()
	defer s.acMu.Unlock()

	cfg := s.Config()
	reading, qerr := QueryAcWithTunnel(ctx, s.tunnel, s.paths.AcConfigPath)
	if qerr != nil && s.tunnel != nil {
		s.tunnel.Close()
	}
	curTS := time.Now().Unix()
	curISO := FormatLocalTS(curTS)

	if qerr != nil {
		if qerr.ErrorType == "ac_disabled" {
			return map[string]any{
				"ok":         false,
				"skipped":    true,
				"error_type": qerr.ErrorType,
				"message":    qerr.Message,
				"sampled_at": curISO,
			}
		}
		clipped := clipRunes(qerr.Message, 500)
		et := qerr.ErrorType
		rec := AcSampleRecord{
			SampledAt:     curISO,
			TS:            curTS,
			OK:            0,
			ErrorType:     &et,
			ErrorMessage:  &clipped,
			Source:        source,
			MeterSampleID: meterSampleID,
		}
		id, _ := InsertAcSample(ctx, s.db.Write(), &rec)
		rec.ID = id
		return map[string]any{
			"ok":         false,
			"error_type": qerr.ErrorType,
			"message":    qerr.Message,
			"sample":     rec,
		}
	}

	rec, err := s.recordAcSuccess(ctx, cfg, reading, source, meterSampleID)
	if err != nil {
		return map[string]any{"ok": false, "error_type": "db_error", "message": err.Error()}
	}
	return map[string]any{"ok": true, "sample": rec}
}

func (s *Service) recordAcSuccess(ctx context.Context, cfg AppConfig, reading *AcReading, source string, meterSampleID *int64) (*AcSampleRecord, error) {
	curTS := time.Now().Unix()
	curISO := FormatLocalTS(curTS)
	minRateSec := int64(max(1, cfg.Sampling.MinRateIntervalMinute) * 60)

	attrs := make(map[string]any, len(reading.RawAttributes)+2)
	for k, v := range reading.RawAttributes {
		attrs[k] = v
	}
	outdoorTemp := reading.OutdoorTemp
	obs := GetOutdoorWeather(ctx, cfg)
	if obs != nil && obs.Fresh {
		s.persistWeatherSample(ctx, curISO, curTS, obs, reading.OutdoorTemp)
	}
	if outdoorTemp == nil {
		if obs != nil {
			t := obs.TempC
			outdoorTemp = &t
			attrs["_outdoor_temp_fallback"] = obs.TempC
			attrs["_outdoor_temp_source"] = obs.Source
		}
	} else {
		attrs["_outdoor_temp_source"] = "ac_sensor"
	}
	if obs != nil {
		if obs.Humidity != nil {
			attrs["_outdoor_humidity_pct"] = *obs.Humidity
		}
		if obs.WindSpeedMs != nil {
			attrs["_outdoor_wind_ms"] = *obs.WindSpeedMs
		}
		if obs.WeatherInfo != "" {
			attrs["_outdoor_weather_info"] = obs.WeatherInfo
		}
	}

	rawBytes, _ := json.Marshal(attrs)
	rawStr := string(rawBytes)
	if len(rawStr) > 65536 {
		rawStr = rawStr[:65536]
	}

	prevOK, _ := GetLastAcSample(ctx, s.db.Read(), "WHERE ok = 1 AND total_energy_kwh IS NOT NULL")
	if prevOK == nil {
		prevOK, _ = GetLastAcSample(ctx, s.db.Read(), "WHERE ok = 1")
	}
	delta := ComputeAcDeltaMetrics(prevOK, curTS, reading.TotalEnergyKwh, minRateSec)

	boolInt := func(b *bool) *int {
		if b == nil {
			return nil
		}
		v := 0
		if *b {
			v = 1
		}
		return &v
	}

	dev := reading.DeviceName
	ip := reading.IPAddress
	rec := AcSampleRecord{
		SampledAt:        curISO,
		TS:               curTS,
		OK:               1,
		DeviceName:       &dev,
		IPAddress:        &ip,
		PowerOn:          boolInt(reading.PowerOn),
		Mode:             reading.Mode,
		ModeName:         reading.ModeName,
		TargetTemp:       reading.TargetTemp,
		IndoorTemp:       reading.IndoorTemp,
		OutdoorTemp:      outdoorTemp,
		FanSpeed:         reading.FanSpeed,
		EcoMode:          boolInt(reading.EcoMode),
		AuxHeating:       boolInt(reading.AuxHeating),
		RealtimePowerW:   reading.RealtimePowerW,
		TotalEnergyKwh:   reading.TotalEnergyKwh,
		DeltaSeconds:     delta.DeltaSeconds,
		AcEnergyConsumed: delta.AcEnergyConsumed,
		AcRatePerHour:    delta.AcRatePerHour,
		Source:           source,
		MeterSampleID:    meterSampleID,
		RawJSON:          &rawStr,
	}
	id, err := InsertAcSample(ctx, s.db.Write(), &rec)
	if err != nil {
		return nil, err
	}
	rec.ID = id
	return &rec, nil
}

func (s *Service) persistWeatherSample(ctx context.Context, curISO string, curTS int64, obs *WeatherObservation, acOutdoor *float64) {
	strPtr := func(v string) *string {
		v = strings.TrimSpace(v)
		if v == "" {
			return nil
		}
		return &v
	}
	tempCopy := obs.TempC
	var rawPtr *string
	if len(obs.RawJSON) > 0 && len(obs.RawJSON) <= 65536 {
		r := obs.RawJSON
		rawPtr = &r
	}
	rec := WeatherSampleRecord{
		SampledAt:        curISO,
		TS:               curTS,
		Source:           obs.Source,
		StationID:        strPtr(obs.StationID),
		StationName:      strPtr(obs.StationName),
		TempC:            &tempCopy,
		FeelsTempC:       obs.FeelsTempC,
		HumidityPct:      obs.Humidity,
		WindSpeedMs:      obs.WindSpeedMs,
		WindDir:          strPtr(obs.WindDir),
		WindPower:        strPtr(obs.WindPower),
		PressureHpa:      obs.PressureHpa,
		Rain1hMm:         obs.Rain1hMm,
		WeatherInfo:      strPtr(obs.WeatherInfo),
		Sunrise:          strPtr(obs.Sunrise),
		Sunset:           strPtr(obs.Sunset),
		ForecastNextMinC: obs.ForecastNextMinC,
		ForecastNextMaxC: obs.ForecastNextMaxC,
		ForecastNextInfo: strPtr(obs.ForecastNextInfo),
		AcOutdoorTempC:   acOutdoor,
		RawJSON:          rawPtr,
	}
	if _, err := InsertWeatherSample(ctx, s.db.Write(), &rec); err != nil {
		log.Printf("[energy-weather] persist error: %v", err)
	}
}

func (s *Service) recordAcErrorThrottled(ctx context.Context, errType, msg, source string) bool {
	curTS := time.Now().Unix()
	latest, err := GetLastAcSample(ctx, s.db.Read(), "")
	if err == nil && latest != nil && latest.OK == 0 && latest.ErrorType != nil && *latest.ErrorType == errType {
		if curTS-latest.TS < offlineLogCooldownSec {
			return false
		}
	}
	clipped := clipRunes(msg, 500)
	rec := AcSampleRecord{
		SampledAt:    FormatLocalTS(curTS),
		TS:           curTS,
		OK:           0,
		ErrorType:    &errType,
		ErrorMessage: &clipped,
		Source:       source,
	}
	_, _ = InsertAcSample(ctx, s.db.Write(), &rec)
	return true
}

func (s *Service) SampleMeter(ctx context.Context, source string, dryRun bool, includeAc bool) map[string]any {
	s.meterMu.Lock()
	defer s.meterMu.Unlock()

	cfg := s.Config()
	curTS := time.Now().Unix()
	curISO := FormatLocalTS(curTS)
	prevOK, _ := GetLastMeterSample(ctx, s.db.Read(), true)

	reading, qerr := QueryMeter(ctx, s.paths.CredPath)
	if qerr != nil {
		if qerr.ErrorType == "missing_cred" {
			return map[string]any{"ok": false, "skipped": true, "error_type": qerr.ErrorType, "message": qerr.Message, "sampled_at": curISO}
		}
		if dryRun {
			return map[string]any{"ok": false, "dry_run": true, "error_type": qerr.ErrorType, "http_status": qerr.HTTPStatus, "message": qerr.Message}
		}
		clipped := clipRunes(qerr.Message, 500)
		et := qerr.ErrorType
		rec := MeterSampleRecord{
			SampledAt:    curISO,
			TS:           curTS,
			OK:           0,
			HTTPStatus:   qerr.HTTPStatus,
			ErrorType:    &et,
			ErrorMessage: &clipped,
			Source:       source,
		}
		id, _ := InsertMeterSample(ctx, s.db.Write(), &rec)
		rec.ID = id
		alertsSent := s.evaluateMeterErrorAlerts(ctx, cfg, curTS, curISO, qerr, id)
		return map[string]any{"ok": false, "error_type": qerr.ErrorType, "message": qerr.Message, "sample": rec, "alerts": alertsSent}
	}

	minRateSec := int64(max(1, cfg.Sampling.MinRateIntervalMinute) * 60)
	delta := ComputeDeltaMetrics(prevOK, curTS, reading.Balance, reading.Power, minRateSec)

	if dryRun {
		return map[string]any{
			"ok":         true,
			"dry_run":    true,
			"sampled_at": curISO,
			"balance":    reading.Balance,
			"power":      reading.Power,
			"delta":      delta,
		}
	}

	rawCopy := reading.RawJSON
	stCopy := reading.HTTPStatus
	rec := MeterSampleRecord{
		SampledAt:          curISO,
		TS:                 curTS,
		OK:                 1,
		HTTPStatus:         &stCopy,
		Balance:            reading.Balance,
		Power:              reading.Power,
		DeltaSeconds:       delta.DeltaSeconds,
		BalanceConsumed:    delta.BalanceConsumed,
		PowerConsumed:      delta.PowerConsumed,
		BalanceRatePerHour: delta.BalanceRatePerHour,
		PowerRatePerHour:   delta.PowerRatePerHour,
		IsRecharge:         delta.IsRecharge,
		RechargeBalance:    delta.RechargeBalance,
		RechargePower:      delta.RechargePower,
		Source:             source,
		RawJSON:            &rawCopy,
	}
	id, err := InsertMeterSample(ctx, s.db.Write(), &rec)
	if err != nil {
		return map[string]any{"ok": false, "error_type": "db_error", "message": err.Error()}
	}
	rec.ID = id

	var latestAc *AcSampleRecord
	if includeAc {
		acRes := s.SampleAcManual(ctx, source, &id)
		if sRec, ok := acRes["sample"].(AcSampleRecord); ok {
			latestAc = &sRec
		} else if sPtr, ok := acRes["sample"].(*AcSampleRecord); ok {
			latestAc = sPtr
		}
	} else {
		latestAc, _ = GetLastAcSample(ctx, s.db.Read(), "WHERE ok = 1")
	}

	alertsSent := s.evaluateSuccessAlerts(ctx, cfg, curTS, &rec, prevOK, reading, latestAc)
	return map[string]any{"ok": true, "sample": rec, "ac_sample": latestAc, "alerts": alertsSent}
}

func (s *Service) dispatchAlert(ctx context.Context, cfg AppConfig, nowTS int64, alertType, severity, title, message string, metricVal, threshVal *float64, sampleID *int64, extraWebhook string) AlertRecord {
	res := NotifyFeishu(ctx, cfg, message, extraWebhook)
	delivered := 0
	if res.Delivered {
		delivered = 1
	}
	det := res.Detail
	rec := AlertRecord{
		CreatedAt:      FormatLocalTS(nowTS),
		TS:             nowTS,
		AlertType:      alertType,
		Severity:       severity,
		Title:          title,
		Message:        message,
		MetricValue:    metricVal,
		ThresholdValue: threshVal,
		Delivered:      delivered,
		DeliveryDetail: &det,
		SampleID:       sampleID,
	}
	id, _ := InsertAlert(ctx, s.db.Write(), &rec)
	rec.ID = id
	return rec
}

func (s *Service) inCooldown(ctx context.Context, alertType string, nowTS int64, cooldownMin int) bool {
	lastTS, ok := GetLastAlertTS(ctx, s.db.Read(), alertType)
	if !ok {
		return false
	}
	return (nowTS - lastTS) < int64(cooldownMin)*60
}

func (s *Service) evaluateMeterErrorAlerts(ctx context.Context, cfg AppConfig, nowTS int64, nowISO string, qerr *MeterQueryError, sampleID int64) []AlertRecord {
	if !cfg.Alerts.Enabled {
		return nil
	}
	var sent []AlertRecord
	if qerr.ErrorType == "auth_error" && cfg.Alerts.NotifyOnAuthError {
		authCD := max(360, cfg.Alerts.CooldownMinutes)
		if !s.inCooldown(ctx, "auth_error", nowTS, authCD) {
			msg := fmt.Sprintf("🔑 [电表监控] 全房通 Token 已过期\n时间：%s\n详情：%s\n处理：重新抓包更新 %s", nowISO, qerr.Message, s.paths.CredPath)
			sent = append(sent, s.dispatchAlert(ctx, cfg, nowTS, "auth_error", "critical", "全房通 Token 已过期", msg, nil, nil, &sampleID, ""))
		}
	} else if qerr.ErrorType != "auth_error" {
		consec := CountConsecutiveMeterErrors(ctx, s.db.Read())
		thresh := int64(cfg.Alerts.ConsecutiveErrorAlert)
		if consec >= thresh && !s.inCooldown(ctx, "fetch_error", nowTS, cfg.Alerts.CooldownMinutes) {
			mv := float64(consec)
			tv := float64(thresh)
			msg := fmt.Sprintf("⚠️ [电表监控] 连续 %d 次采样失败\n时间：%s\n错误类型：%s\n详情：%s", consec, nowISO, qerr.ErrorType, qerr.Message)
			sent = append(sent, s.dispatchAlert(ctx, cfg, nowTS, "fetch_error", "warning", fmt.Sprintf("电表连续 %d 次采样失败", consec), msg, &mv, &tv, &sampleID, ""))
		}
	}
	return sent
}

func (s *Service) evaluateSuccessAlerts(ctx context.Context, cfg AppConfig, nowTS int64, sample *MeterSampleRecord, prevOK *MeterSampleRecord, reading *MeterReading, ac *AcSampleRecord) []AlertRecord {
	if !cfg.Alerts.Enabled {
		return nil
	}
	var sent []AlertRecord
	cdMin := cfg.Alerts.CooldownMinutes
	if sample.IsRecharge == 0 {
		var triggers []string
		var metricVal, threshVal *float64
		if cfg.Alerts.MaxPowerRatePerHour != nil && sample.PowerRatePerHour != nil && *sample.PowerRatePerHour > *cfg.Alerts.MaxPowerRatePerHour {
			triggers = append(triggers, fmt.Sprintf("耗电速度 %.2f 度/小时（阈值 %.2f 度/小时）", *sample.PowerRatePerHour, *cfg.Alerts.MaxPowerRatePerHour))
			metricVal = sample.PowerRatePerHour
			threshVal = cfg.Alerts.MaxPowerRatePerHour
		}
		if cfg.Alerts.MaxBalanceRatePerHour != nil && sample.BalanceRatePerHour != nil && *sample.BalanceRatePerHour > *cfg.Alerts.MaxBalanceRatePerHour {
			triggers = append(triggers, fmt.Sprintf("消费速度 %.2f 元/小时（阈值 %.2f 元/小时）", *sample.BalanceRatePerHour, *cfg.Alerts.MaxBalanceRatePerHour))
			if metricVal == nil {
				metricVal = sample.BalanceRatePerHour
				threshVal = cfg.Alerts.MaxBalanceRatePerHour
			}
		}
		if len(triggers) > 0 && !s.inCooldown(ctx, "high_rate", nowTS, cdMin) {
			lines := []string{
				"⚡ [电表监控] 用电速度异常偏高",
				fmt.Sprintf("触发项：%s", strings.Join(triggers, "；")),
			}
			if sample.Balance != nil && sample.Power != nil {
				lines = append(lines, fmt.Sprintf("当前剩余：余额 ¥%.2f，余量 %.2f 度", *sample.Balance, *sample.Power))
			}
			if ac != nil && ac.RealtimePowerW != nil {
				lines = append(lines, fmt.Sprintf("空调实时：%.0fW", *ac.RealtimePowerW))
			}
			sent = append(sent, s.dispatchAlert(ctx, cfg, nowTS, "high_rate", "critical", "用电速度超过阈值", strings.Join(lines, "\n"), metricVal, threshVal, &sample.ID, reading.CredNotifyWebhook))
		}
	}

	lowBal := cfg.Alerts.LowBalanceThreshold
	if lowBal == nil {
		lowBal = reading.CredNotifyThreshold
	}
	if lowBal != nil && sample.Balance != nil && *sample.Balance < *lowBal && !s.inCooldown(ctx, "low_balance", nowTS, cdMin) {
		msg := fmt.Sprintf("🔋 [电表监控] 电费余额偏低\n当前余额：¥%.2f（低于阈值 ¥%.2f）\n采样时间：%s", *sample.Balance, *lowBal, sample.SampledAt)
		sent = append(sent, s.dispatchAlert(ctx, cfg, nowTS, "low_balance", "warning", "电费余额低于阈值", msg, sample.Balance, lowBal, &sample.ID, reading.CredNotifyWebhook))
	}
	if cfg.Alerts.LowPowerThreshold != nil && sample.Power != nil && *sample.Power < *cfg.Alerts.LowPowerThreshold && !s.inCooldown(ctx, "low_power", nowTS, cdMin) {
		msg := fmt.Sprintf("🔋 [电表监控] 剩余电量偏低\n剩余电量：%.2f 度（低于阈值 %.2f 度）\n采样时间：%s", *sample.Power, *cfg.Alerts.LowPowerThreshold, sample.SampledAt)
		sent = append(sent, s.dispatchAlert(ctx, cfg, nowTS, "low_power", "warning", "剩余电量低于阈值", msg, sample.Power, cfg.Alerts.LowPowerThreshold, &sample.ID, reading.CredNotifyWebhook))
	}
	return sent
}

func clampInt(v, minV, maxV int) int {
	if v < minV {
		return minV
	}
	if v > maxV {
		return maxV
	}
	return v
}
