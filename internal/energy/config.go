package energy

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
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

type AppConfig struct {
	Sampling SamplingConfig `json:"sampling"`
	Alerts   AlertsConfig   `json:"alerts"`
	Feishu   FeishuConfig   `json:"feishu"`
	Weather  WeatherConfig  `json:"weather"`
}

func ptrFloat(v float64) *float64 { return &v }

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
			StationName:  "哈尔滨",
			Latitude:     45.8038,
			Longitude:    126.5349,
			CacheSeconds: 600,
		},
	}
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
	if strings.TrimSpace(cfg.Feishu.CredentialsPath) == "" || !fileExists(cfg.Feishu.CredentialsPath) {
		if fileExists(p.FeishuCredDefault) {
			cfg.Feishu.CredentialsPath = p.FeishuCredDefault
		}
	}
	return cfg
}

func SaveAppConfig(p Paths, cfg AppConfig) error {
	if err := os.MkdirAll(filepath.Dir(p.ConfigPath), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p.ConfigPath + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p.ConfigPath)
}

func SanitizeConfig(cfg AppConfig) map[string]any {
	return map[string]any{
		"sampling": cfg.Sampling,
		"alerts":   cfg.Alerts,
		"weather":  cfg.Weather,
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
	if strings.TrimSpace(p) == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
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
	switch x := v.(type) {
	case float64:
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	default:
		return 0, false
	}
}

func roundFloat(v float64, decimals int) float64 {
	p := math.Pow10(decimals)
	return math.Round(v*p) / p
}
