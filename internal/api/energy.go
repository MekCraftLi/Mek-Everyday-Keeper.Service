package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/energy"
)

func (s *Server) SetEnergyService(es *energy.Service) {
	s.energySvc = es
}

func (s *Server) handleEnergyOverview(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	rangeKey := energy.NormalizeRange(r.URL.Query().Get("range"))
	cfg := s.energySvc.Config()
	paths := s.energySvc.Paths()
	now := time.Now().Local()

	stats, _ := s.energySvc.DashboardStats(r.Context(), cfg, now)
	acStats, _ := s.energySvc.AcStats(r.Context(), cfg, now)
	samples, _ := s.energySvc.QueryMeterSamples(r.Context(), rangeKey, 0)
	recentSamples, _ := s.energySvc.QueryMeterSamples(r.Context(), rangeKey, 40)
	acSamples, _ := s.energySvc.QueryAcSamples(r.Context(), rangeKey, 0, 450)
	recentAcSamples, _ := s.energySvc.QueryAcSamples(r.Context(), rangeKey, 40, 0)
	daily, _ := s.energySvc.DailySummary(r.Context(), 30, now.Unix())
	alerts, _ := s.energySvc.RecentAlerts(r.Context(), 30)

	writeJSON(w, http.StatusOK, map[string]any{
		"server_time":       now.Format("2006-01-02T15:04:05-07:00"),
		"server_ts":         now.Unix(),
		"range":             rangeKey,
		"cred_status":       energy.GetCredStatus(paths.CredPath),
		"ac_config_status":  energy.GetAcConfigStatus(paths.AcConfigPath),
		"stats":             stats,
		"ac_stats":          acStats,
		"samples":           samples,
		"recent_samples":    recentSamples,
		"ac_samples":        acSamples,
		"recent_ac_samples": recentAcSamples,
		"daily":             daily,
		"alerts":            alerts,
		"config":            energy.SanitizeConfig(cfg),
	})
}

func (s *Server) handleEnergyAcDetail(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	rangeKey := energy.NormalizeRange(r.URL.Query().Get("range"))
	cfg := s.energySvc.Config()
	paths := s.energySvc.Paths()
	now := time.Now().Local()

	acStats, _ := s.energySvc.AcStats(r.Context(), cfg, now)
	latestRaw := s.energySvc.LatestAcRawAttributes(r.Context())
	acSamples, _ := s.energySvc.QueryAcSamples(r.Context(), rangeKey, 0, 450)
	recentAcSamples, _ := s.energySvc.QueryAcSamples(r.Context(), rangeKey, 60, 0)
	sanitized := energy.SanitizeConfig(cfg)

	writeJSON(w, http.StatusOK, map[string]any{
		"server_time":           now.Format("2006-01-02T15:04:05-07:00"),
		"server_ts":             now.Unix(),
		"range":                 rangeKey,
		"ac_config_status":      energy.GetAcConfigStatus(paths.AcConfigPath),
		"ac_stats":              acStats,
		"latest_raw":            latestRaw,
		"latest_raw_attributes": latestRaw,
		"ac_samples":            acSamples,
		"recent_ac_samples":     recentAcSamples,
		"sampling":              sanitized["sampling"],
	})
}

func (s *Server) handleEnergyAcModel(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	cfg := s.energySvc.Config()
	now := time.Now().Local()

	var override *energy.ThermostatPolicy
	q := r.URL.Query()
	parseFloatParam := func(key string, dst *float64) bool {
		raw := q.Get(key)
		if raw == "" {
			return false
		}
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return false
		}
		*dst = v
		return true
	}
	parseIntParam := func(key string, dst *int) bool {
		raw := q.Get(key)
		if raw == "" {
			return false
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			return false
		}
		*dst = v
		return true
	}

	p := cfg.Thermostat
	hasOverride := false
	hasOverride = parseFloatParam("work_start", &p.WorkWindowStartHour) || hasOverride
	hasOverride = parseFloatParam("work_end", &p.PlannedWorkEndHour) || hasOverride
	hasOverride = parseFloatParam("target_eco", &p.TargetTempEcoC) || hasOverride
	hasOverride = parseFloatParam("target_comfort", &p.TargetTempComfortC) || hasOverride
	hasOverride = parseFloatParam("trigger_temp", &p.TriggerIndoorTempC) || hasOverride
	hasOverride = parseIntParam("trigger_pc_min", &p.TriggerPcActiveMinutes) || hasOverride
	hasOverride = parseFloatParam("max_heat_hours", &p.MaxContinuousHeatHours) || hasOverride
	hasOverride = parseFloatParam("coast_hours", &p.CoastBeforeEndHours) || hasOverride
	hasOverride = parseFloatParam("extreme_cold", &p.ExtremeColdOutdoorTempC) || hasOverride
	hasOverride = parseIntParam("cooldown_min", &p.MinOffCooldownMinutes) || hasOverride
	hasOverride = parseIntParam("lookback_days", &p.LookbackDays) || hasOverride
	if hasOverride {
		p = energy.NormalizeThermostatPolicy(p)
		override = &p
	}

	report, err := s.energySvc.AcThermalModel(r.Context(), cfg, override, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "model_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleEnergyAcFeedback(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	var req struct {
		Kind string `json:"kind"`
		Note string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	switch req.Kind {
	case "cold", "comfort", "warm", "vent":
	default:
		writeError(w, http.StatusBadRequest, "invalid_kind", "kind must be cold|comfort|warm|vent")
		return
	}
	nowTS := time.Now().Unix()
	latest, _ := s.energySvc.LastAcSample(r.Context(), "WHERE ok = 1")
	rec := energy.ThermalFeedbackRecord{
		CreatedAt: energy.FormatLocalTS(nowTS),
		TS:        nowTS,
		Kind:      req.Kind,
	}
	if latest != nil {
		rec.IndoorTemp = latest.IndoorTemp
		rec.OutdoorTemp = latest.OutdoorTemp
		rec.TargetTemp = latest.TargetTemp
	}
	if req.Note != "" {
		n := req.Note
		rec.Note = &n
	}
	id, err := s.energySvc.InsertThermalFeedback(r.Context(), &rec)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	rec.ID = id
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "feedback": rec})
}

func (s *Server) handleEnergySample(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	cfg := s.energySvc.Config()
	cooldown := cfg.Sampling.ManualCooldownSeconds
	if !force && cooldown > 0 {
		if latest, err := s.energySvc.LastMeterSample(r.Context(), false); err == nil && latest != nil {
			elapsed := time.Now().Unix() - latest.TS
			if elapsed >= 0 && elapsed < int64(cooldown) {
				rem := int64(cooldown) - elapsed
				writeJSON(w, http.StatusTooManyRequests, map[string]any{
					"ok":          false,
					"error_type":  "cooldown",
					"retry_after": rem,
					"message":     fmt.Sprintf("距离上次采样仅过去 %ds，请 %ds 后再试", elapsed, rem),
				})
				return
			}
		}
	}
	res := s.energySvc.SampleMeter(r.Context(), "manual", false, true)
	status := http.StatusOK
	if ok, _ := res["ok"].(bool); !ok {
		if skipped, _ := res["skipped"].(bool); skipped {
			status = http.StatusBadRequest
		} else {
			status = http.StatusBadGateway
		}
	}
	writeJSON(w, status, res)
}

func (s *Server) handleEnergyAcSample(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	res := s.energySvc.SampleAcManual(r.Context(), "manual", nil)
	status := http.StatusOK
	if ok, _ := res["ok"].(bool); !ok {
		if skipped, _ := res["skipped"].(bool); skipped {
			status = http.StatusBadRequest
		} else {
			status = http.StatusBadGateway
		}
	}
	writeJSON(w, status, res)
}

func (s *Server) handleEnergyTestNotify(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	cfg := s.energySvc.Config()
	nowISO := time.Now().Local().Format("2006-01-02T15:04:05-07:00")
	msg := fmt.Sprintf("✅ [电表监控] 飞书推送连通性测试成功\n服务：Mek-Everyday-Keeper\n时间：%s", nowISO)
	res := energy.NotifyFeishu(r.Context(), cfg, msg, "")
	status := http.StatusOK
	if !res.Delivered {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, res)
}

func (s *Server) handleEnergyGetConfig(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"config": energy.SanitizeConfig(s.energySvc.Config())})
}

func (s *Server) handleEnergyPutConfig(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	var patch map[string]any
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	updated, err := energy.UpdatePublicConfig(s.energySvc.Paths(), patch)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "config_save_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": energy.SanitizeConfig(updated)})
}

func (s *Server) handleEnergyExportCSV(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	rows, err := s.energySvc.ExportMeterSamples(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{"ID", "采样时间", "状态", "剩余电费(元)", "剩余电量(度)", "间隔(秒)", "区间电费(元)", "区间电量(度)", "电费速度(元/时)", "耗电速度(度/时)", "是否充值", "充值金额(元)", "充值电量(度)", "来源", "错误类型", "错误信息"})
	for _, item := range rows {
		st := "ERR"
		if item.OK != 0 {
			st = "OK"
		}
		rech := ""
		if item.IsRecharge != 0 {
			rech = "是"
		}
		_ = cw.Write([]string{
			strconv.FormatInt(item.ID, 10),
			item.SampledAt,
			st,
			fmtOptFloat(item.Balance),
			fmtOptFloat(item.Power),
			fmtOptInt64(item.DeltaSeconds),
			fmtOptFloat(item.BalanceConsumed),
			fmtOptFloat(item.PowerConsumed),
			fmtOptFloat(item.BalanceRatePerHour),
			fmtOptFloat(item.PowerRatePerHour),
			rech,
			fmtOptFloat(item.RechargeBalance),
			fmtOptFloat(item.RechargePower),
			item.Source,
			fmtOptStr(item.ErrorType),
			fmtOptStr(item.ErrorMessage),
		})
	}
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="power-meter-samples.csv"`)
	_, _ = w.Write(buf.Bytes())
}

func (s *Server) handleEnergyAcExportCSV(w http.ResponseWriter, r *http.Request) {
	if s.energySvc == nil {
		writeError(w, http.StatusServiceUnavailable, "energy_disabled", "energy service not initialized")
		return
	}
	rows, err := s.energySvc.ExportAcSamples(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "db_error", err.Error())
		return
	}
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	cw := csv.NewWriter(&buf)
	_ = cw.Write([]string{"ID", "采样时间", "状态", "设备名", "IP", "开关", "模式", "设定温度(°C)", "室内温度(°C)", "室外温度(°C)", "风速", "ECO", "电辅热", "实时功率(W)", "累计用电(度)", "区间耗电(度)", "功耗速率(度/时)", "来源", "错误类型", "错误信息"})
	boolCN := func(p *int) string {
		if p == nil {
			return ""
		}
		if *p != 0 {
			return "开"
		}
		return "关"
	}
	for _, item := range rows {
		st := "ERR"
		if item.OK != 0 {
			st = "OK"
		}
		_ = cw.Write([]string{
			strconv.FormatInt(item.ID, 10),
			item.SampledAt,
			st,
			fmtOptStr(item.DeviceName),
			fmtOptStr(item.IPAddress),
			boolCN(item.PowerOn),
			fmtOptStr(item.ModeName),
			fmtOptFloat(item.TargetTemp),
			fmtOptFloat(item.IndoorTemp),
			fmtOptFloat(item.OutdoorTemp),
			fmtOptInt64(item.FanSpeed),
			boolCN(item.EcoMode),
			boolCN(item.AuxHeating),
			fmtOptFloat(item.RealtimePowerW),
			fmtOptFloat(item.TotalEnergyKwh),
			fmtOptFloat(item.AcEnergyConsumed),
			fmtOptFloat(item.AcRatePerHour),
			item.Source,
			fmtOptStr(item.ErrorType),
			fmtOptStr(item.ErrorMessage),
		})
	}
	cw.Flush()
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="midea-ac-samples.csv"`)
	_, _ = w.Write(buf.Bytes())
}

func fmtOptFloat(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'f', -1, 64)
}

func fmtOptInt64(p *int64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatInt(*p, 10)
}

func fmtOptStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
