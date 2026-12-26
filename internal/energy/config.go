package energy

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/conv"
	"github.com/MekCraftLi/Mek-Everyday-Keeper.Service/internal/fileutil"
)

type Paths struct {
	Dir               string
	ConfigPath        string
	CredPath          string
	AcConfigPath      string
	FeishuCredDefault string
}

func DiscoverPaths(dir string) Paths {
	if strings.TrimSpace(dir) == "" {
		dir = "./data/energy"
	}
	return Paths{
		Dir:               dir,
		ConfigPath:        filepath.Join(dir, "config.json"),
		CredPath:          filepath.Join(dir, "qf.cred.json"),
		AcConfigPath:      filepath.Join(dir, "midea_ac.json"),
		FeishuCredDefault: filepath.Join(dir, "feishu_credentials.json"),
	}
}

type SamplingConfig struct {
	IntervalMinutes       int `json:"interval_minutes"`
	AcIntervalSeconds     int `json:"ac_interval_seconds"`
	MinRateIntervalMinute int `json:"min_rate_interval_minutes"`
	ManualCooldownSeconds int `json:"manual_cooldown_seconds"`
}

type AlertsConfig struct {
	Enabled               bool     `json:"enabled"`
	MaxBalanceRatePerHour *float64 `json:"max_balance_rate_per_hour"`
	MaxPowerRatePerHour   *float64 `json:"max_power_rate_per_hour"`
	LowBalanceThreshold   *float64 `json:"low_balance_threshold"`
	LowPowerThreshold     *float64 `json:"low_power_threshold"`
	CooldownMinutes       int      `json:"cooldown_minutes"`
	NotifyOnAuthError     bool     `json:"notify_on_auth_error"`
	ConsecutiveErrorAlert int      `json:"consecutive_error_alert"`
}

type FeishuConfig struct {
	Enabled         bool   `json:"enabled"`
	CredentialsPath string `json:"credentials_path"`
	ChatID          string `json:"chat_id"`
	Proxy           string `json:"proxy"`
	FallbackDirect  bool   `json:"fallback_direct"`
	WebhookURL      string `json:"webhook_url"`
}

type WeatherConfig struct {
	Enabled      bool    `json:"enabled"`
	StationID    string  `json:"station_id"`
	StationName  string  `json:"station_name"`
	Latitude     float64 `json:"latitude"`
	Longitude    float64 `json:"longitude"`
	CacheSeconds int     `json:"cache_seconds"`
}

type ThermostatPolicy struct {
	Enabled                 bool    `json:"enabled"`
	DryRun                  bool    `json:"dry_run"`
	WorkWindowStartHour     float64 `json:"work_window_start_hour"`
	PlannedWorkEndHour      float64 `json:"planned_work_end_hour"`
	TargetTempEcoC          float64 `json:"target_temp_eco_c"`
	TargetTempComfortC      float64 `json:"target_temp_comfort_c"`
	TriggerIndoorTempC      float64 `json:"trigger_indoor_temp_c"`
	TriggerPcActiveMinutes  int     `json:"trigger_pc_active_minutes"`
	MaxContinuousHeatHours  float64 `json:"max_continuous_heat_hours"`
	CoastBeforeEndHours     float64 `json:"coast_before_end_hours"`
	ExtremeColdOutdoorTempC float64 `json:"extreme_cold_outdoor_temp_c"`
	MinOffCooldownMinutes   int     `json:"min_off_cooldown_minutes"`
	LookbackDays            int     `json:"lookback_days"`
}

type AppConfig struct {
	Sampling   SamplingConfig   `json:"sampling"`
	Alerts     AlertsConfig     `json:"alerts"`
	Feishu     FeishuConfig     `json:"feishu"`
	Weather    WeatherConfig    `json:"weather"`
	Thermostat ThermostatPolicy `json:"thermostat"`
}

func ptrFloat(v float64) *float64 { return conv.Ptr(v) }

func DefaultAppConfig() AppConfig {
	return AppConfig{
		Sampling: SamplingConfig{
			IntervalMinutes:       30,
			AcIntervalSeconds:     30,
			MinRateIntervalMinute: 5,
			ManualCooldownSeconds: 60,
		},
		Alerts: AlertsConfig{
			Enabled:               true,
			MaxBalanceRatePerHour: ptrFloat(1.5),
			MaxPowerRatePerHour:   ptrFloat(2.0),
			LowBalanceThreshold:   ptrFloat(20.0),
			LowPowerThreshold:     ptrFloat(20.0),
			CooldownMinutes:       180,
			NotifyOnAuthError:     true,
			ConsecutiveErrorAlert: 2,
		},
		Feishu: FeishuConfig{
			Enabled:        true,
			Proxy:          "http://127.0.0.1:7897",
			FallbackDirect: true,
		},
		Weather: WeatherConfig{
			Enabled:      true,
			StationID:    "NnPsM",
			StationName:  "西安长安",
			Latitude:     34.1580,
			Longitude:    108.9420,
			CacheSeconds: 600,
		},
		Thermostat: DefaultThermostatPolicy(),
	}
}

func DefaultThermostatPolicy() ThermostatPolicy {
	return ThermostatPolicy{
		Enabled:                 true,
		DryRun:                  true,
		WorkWindowStartHour:     18.5,
		PlannedWorkEndHour:      4.5,
		TargetTempEcoC:          19.5,
		TargetTempComfortC:      20.5,
		TriggerIndoorTempC:      17.5,
		TriggerPcActiveMinutes:  10,
		MaxContinuousHeatHours:  6.5,
		CoastBeforeEndHours:     2.0,
		ExtremeColdOutdoorTempC: -1.0,
		MinOffCooldownMinutes:   90,
		LookbackDays:            30,
	}
}

func NormalizeThermostatPolicy(p ThermostatPolicy) ThermostatPolicy {
	def := DefaultThermostatPolicy()
	if p.WorkWindowStartHour < 0 || p.WorkWindowStartHour >= 24 {
		p.WorkWindowStartHour = def.WorkWindowStartHour
	}
	if p.PlannedWorkEndHour < 0 || p.PlannedWorkEndHour >= 24 {
		p.PlannedWorkEndHour = def.PlannedWorkEndHour
	}
	if p.TargetTempEcoC < 16 || p.TargetTempEcoC > 28 {
		p.TargetTempEcoC = def.TargetTempEcoC
	}
	if p.TargetTempComfortC < 16 || p.TargetTempComfortC > 30 {
		p.TargetTempComfortC = def.TargetTempComfortC
	}
	if p.TargetTempComfortC < p.TargetTempEcoC {
		p.TargetTempComfortC = p.TargetTempEcoC
	}
	if p.TriggerIndoorTempC < 10 || p.TriggerIndoorTempC > 26 {
		p.TriggerIndoorTempC = def.TriggerIndoorTempC
	}
	if p.TriggerPcActiveMinutes < 1 || p.TriggerPcActiveMinutes > 180 {
		p.TriggerPcActiveMinutes = def.TriggerPcActiveMinutes
	}
	if p.MaxContinuousHeatHours < 1 || p.MaxContinuousHeatHours > 18 {
		p.MaxContinuousHeatHours = def.MaxContinuousHeatHours
	}
	if p.CoastBeforeEndHours < 0 || p.CoastBeforeEndHours > 6 {
		p.CoastBeforeEndHours = def.CoastBeforeEndHours
	}
	if p.ExtremeColdOutdoorTempC < -30 || p.ExtremeColdOutdoorTempC > 15 {
		p.ExtremeColdOutdoorTempC = def.ExtremeColdOutdoorTempC
	}
	if p.MinOffCooldownMinutes < 10 || p.MinOffCooldownMinutes > 480 {
		p.MinOffCooldownMinutes = def.MinOffCooldownMinutes
	}
	if p.LookbackDays < 3 || p.LookbackDays > 180 {
		p.LookbackDays = def.LookbackDays
	}
	return p
}

func LoadAppConfig(p Paths) AppConfig {
	cfg := DefaultAppConfig()
	raw, err := os.ReadFile(p.ConfigPath)
	if err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.Sampling.IntervalMinutes <= 0 {
		cfg.Sampling.IntervalMinutes = 30
	}
	if cfg.Sampling.AcIntervalSeconds <= 0 {
		cfg.Sampling.AcIntervalSeconds = 30
	}
	if cfg.Sampling.MinRateIntervalMinute <= 0 {
		cfg.Sampling.MinRateIntervalMinute = 5
	}
	if cfg.Sampling.ManualCooldownSeconds < 0 {
		cfg.Sampling.ManualCooldownSeconds = 60
	}
	if cfg.Alerts.CooldownMinutes <= 0 {
		cfg.Alerts.CooldownMinutes = 180
	}
	if cfg.Alerts.ConsecutiveErrorAlert <= 0 {
		cfg.Alerts.ConsecutiveErrorAlert = 2
	}
	if cfg.Weather.CacheSeconds <= 0 {
		cfg.Weather.CacheSeconds = 600
	}
	cfg.Thermostat = NormalizeThermostatPolicy(cfg.Thermostat)
	if strings.TrimSpace(cfg.Feishu.CredentialsPath) == "" || !fileExists(cfg.Feishu.CredentialsPath) {
		if fileExists(p.FeishuCredDefault) {
			cfg.Feishu.CredentialsPath = p.FeishuCredDefault
		}
	}
	return cfg
}

func SaveAppConfig(p Paths, cfg AppConfig) error {
	return fileutil.WriteJSONAtomic(p.ConfigPath, cfg, 0o600)
}

func SanitizeConfig(cfg AppConfig) map[string]any {
	return map[string]any{
		"sampling":   cfg.Sampling,
		"alerts":     cfg.Alerts,
		"weather":    cfg.Weather,
		"thermostat": cfg.Thermostat,
		"feishu": map[string]any{
			"enabled":              cfg.Feishu.Enabled,
			"has_credentials_file": fileExists(cfg.Feishu.CredentialsPath),
			"has_chat_id":          strings.TrimSpace(cfg.Feishu.ChatID) != "",
			"has_webhook":          strings.TrimSpace(cfg.Feishu.WebhookURL) != "",
			"proxy":                cfg.Feishu.Proxy,
			"fallback_direct":      cfg.Feishu.FallbackDirect,
		},
	}
}

func UpdatePublicConfig(p Paths, patch map[string]any) (AppConfig, error) {
	cfg := LoadAppConfig(p)
	if alerts, ok := patch["alerts"].(map[string]any); ok {
		if b, ok := alerts["enabled"].(bool); ok {
			cfg.Alerts.Enabled = b
		}
		if v, exists := alerts["max_balance_rate_per_hour"]; exists {
			cfg.Alerts.MaxBalanceRatePerHour = parseOptNonNegFloat(v)
		}
		if v, exists := alerts["max_power_rate_per_hour"]; exists {
			cfg.Alerts.MaxPowerRatePerHour = parseOptNonNegFloat(v)
		}
		if v, exists := alerts["low_balance_threshold"]; exists {
			cfg.Alerts.LowBalanceThreshold = parseOptNonNegFloat(v)
		}
		if v, exists := alerts["low_power_threshold"]; exists {
			cfg.Alerts.LowPowerThreshold = parseOptNonNegFloat(v)
		}
		if v, ok := asInt(alerts["cooldown_minutes"]); ok && v >= 5 {
			cfg.Alerts.CooldownMinutes = v
		}
		if v, ok := alerts["notify_on_auth_error"].(bool); ok {
			cfg.Alerts.NotifyOnAuthError = v
		}
		if v, ok := asInt(alerts["consecutive_error_alert"]); ok && v >= 1 {
			cfg.Alerts.ConsecutiveErrorAlert = v
		}
	}
	if sampling, ok := patch["sampling"].(map[string]any); ok {
		if v, ok := asInt(sampling["interval_minutes"]); ok && v >= 5 && v <= 1440 {
			cfg.Sampling.IntervalMinutes = v
		}
		if v, ok := asInt(sampling["ac_interval_seconds"]); ok && v >= 10 && v <= 3600 {
			cfg.Sampling.AcIntervalSeconds = v
		}
	}
	if feishu, ok := patch["feishu"].(map[string]any); ok {
		if b, ok := feishu["enabled"].(bool); ok {
			cfg.Feishu.Enabled = b
		}
	}
	if weather, ok := patch["weather"].(map[string]any); ok {
		if b, ok := weather["enabled"].(bool); ok {
			cfg.Weather.Enabled = b
		}
		if s, ok := weather["station_id"].(string); ok && strings.TrimSpace(s) != "" {
			cfg.Weather.StationID = strings.TrimSpace(s)
		}
		if s, ok := weather["station_name"].(string); ok && strings.TrimSpace(s) != "" {
			cfg.Weather.StationName = strings.TrimSpace(s)
		}
		if v, ok := asFloat(weather["latitude"]); ok {
			cfg.Weather.Latitude = v
		}
		if v, ok := asFloat(weather["longitude"]); ok {
			cfg.Weather.Longitude = v
		}
	}
	if th, ok := patch["thermostat"].(map[string]any); ok {
		if b, ok := th["enabled"].(bool); ok {
			cfg.Thermostat.Enabled = b
		}
		if b, ok := th["dry_run"].(bool); ok {
			cfg.Thermostat.DryRun = b
		}
		if v, ok := asFloat(th["work_window_start_hour"]); ok {
			cfg.Thermostat.WorkWindowStartHour = roundFloat(v, 2)
		}
		if v, ok := asFloat(th["planned_work_end_hour"]); ok {
			cfg.Thermostat.PlannedWorkEndHour = roundFloat(v, 2)
		}
		if v, ok := asFloat(th["target_temp_eco_c"]); ok {
			cfg.Thermostat.TargetTempEcoC = roundFloat(v, 1)
		}
		if v, ok := asFloat(th["target_temp_comfort_c"]); ok {
			cfg.Thermostat.TargetTempComfortC = roundFloat(v, 1)
		}
		if v, ok := asFloat(th["trigger_indoor_temp_c"]); ok {
			cfg.Thermostat.TriggerIndoorTempC = roundFloat(v, 1)
		}
		if v, ok := asInt(th["trigger_pc_active_minutes"]); ok {
			cfg.Thermostat.TriggerPcActiveMinutes = v
		}
		if v, ok := asFloat(th["max_continuous_heat_hours"]); ok {
			cfg.Thermostat.MaxContinuousHeatHours = roundFloat(v, 2)
		}
		if v, ok := asFloat(th["coast_before_end_hours"]); ok {
			cfg.Thermostat.CoastBeforeEndHours = roundFloat(v, 2)
		}
		if v, ok := asFloat(th["extreme_cold_outdoor_temp_c"]); ok {
			cfg.Thermostat.ExtremeColdOutdoorTempC = roundFloat(v, 1)
		}
		if v, ok := asInt(th["min_off_cooldown_minutes"]); ok {
			cfg.Thermostat.MinOffCooldownMinutes = v
		}
		if v, ok := asInt(th["lookback_days"]); ok {
			cfg.Thermostat.LookbackDays = v
		}
		cfg.Thermostat = NormalizeThermostatPolicy(cfg.Thermostat)
	}
	if err := SaveAppConfig(p, cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func GetCredStatus(credPath string) map[string]any {
	st, err := os.Stat(credPath)
	if err != nil {
		return map[string]any{"configured": false, "state": "missing", "error": fmt.Sprintf("缺少电表凭据文件 %s", filepath.Base(credPath))}
	}
	raw, err := os.ReadFile(credPath)
	if err != nil {
		return map[string]any{"configured": false, "state": "invalid", "error": fmt.Sprintf("缺少电表凭据文件 %s", filepath.Base(credPath))}
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return map[string]any{"configured": false, "state": "invalid", "error": "qf.cred.json 解析失败"}
	}
	urlStr, _ := obj["url"].(string)
	hdrs, _ := obj["headers"].(map[string]any)
	fields, _ := obj["fields"].(map[string]any)
	balPath, _ := fields["balance"].(string)
	pwrPath, _ := fields["power"].(string)
	method := "GET"
	if m, ok := obj["method"].(string); ok && strings.TrimSpace(m) != "" {
		method = strings.ToUpper(strings.TrimSpace(m))
	}
	ready := strings.TrimSpace(urlStr) != "" && len(hdrs) > 0 && (strings.TrimSpace(balPath) != "" || strings.TrimSpace(pwrPath) != "")
	stateStr := "ready"
	if !ready {
		stateStr = "invalid"
	}
	return map[string]any{
		"configured": ready,
		"state":      stateStr,
		"updated_ts": st.ModTime().Unix(),
		"method":     method,
		"fields":     map[string]any{"balance": strings.TrimSpace(balPath) != "", "power": strings.TrimSpace(pwrPath) != ""},
		"message":    "凭据文件已就绪",
	}
}

func GetAcConfigStatus(acPath string) map[string]any {
	raw, err := os.ReadFile(acPath)
	if err != nil {
		return map[string]any{"configured": false, "enabled": false, "state": "missing"}
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return map[string]any{"configured": false, "enabled": false, "state": "invalid", "error": "midea_ac.json 解析失败"}
	}
	enabled := true
	if b, ok := obj["enabled"].(bool); ok {
		enabled = b
	}
	name, _ := obj["name"].(string)
	if name == "" {
		name = "美的空调"
	}
	ip, _ := obj["ip_address"].(string)
	mode := "direct"
	var sshTarget any
	if tr, ok := obj["transport"].(map[string]any); ok {
		if m, ok := tr["mode"].(string); ok && strings.TrimSpace(m) != "" {
			mode = m
		}
		sshTarget = tr["ssh_target"]
	}
	stateStr := "ready"
	if !enabled {
		stateStr = "disabled"
	}
	proto := 3
	if p := ParseNumber(obj["protocol"]); p != nil {
		proto = int(*p)
	}
	return map[string]any{
		"configured":     true,
		"enabled":        enabled,
		"state":          stateStr,
		"name":           name,
		"device_name":    name,
		"device_id":      obj["device_id"],
		"model":          obj["model"],
		"sn":             obj["sn"],
		"protocol":       proto,
		"ip_address":     ip,
		"candidate_ips":  obj["candidate_ips"],
		"transport_mode": mode,
		"ssh_target":     sshTarget,
		"message":        "空调直连已就绪",
	}
}

func fileExists(p string) bool {
	return fileutil.Exists(p)
}

func parseOptNonNegFloat(v any) *float64 {
	if v == nil {
		return nil
	}
	if f, ok := v.(float64); ok && !math.IsNaN(f) && !math.IsInf(f, 0) && f >= 0 {
		val := roundFloat(f, 3)
		return &val
	}
	return nil
}

func asInt(v any) (int, bool) {
	return conv.AsIntOK(v)
}

func asFloat(v any) (float64, bool) {
	return conv.AsFloatOK(v)
}

func roundFloat(v float64, decimals int) float64 {
	return conv.RoundTo(v, decimals)
}
