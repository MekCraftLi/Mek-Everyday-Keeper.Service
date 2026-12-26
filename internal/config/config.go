package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Storage StorageConfig `yaml:"storage"`
	Archive ArchiveConfig `yaml:"archive"`
	Manga   MangaConfig   `yaml:"manga"`
	Fleet   FleetConfig   `yaml:"fleet"`
}

type FleetConfig struct {
	Enabled           bool   `yaml:"enabled"`
	FleetDir          string `yaml:"fleet_dir"`
	ManifestPath      string `yaml:"manifest_path"`
	ContextJSONPath   string `yaml:"context_json_path"`
	DataDir           string `yaml:"data_dir"`
	AuditLogPath      string `yaml:"audit_log_path"`
	PollIntervalSec   int    `yaml:"poll_interval_sec"`
	SSHTimeoutSec     int    `yaml:"ssh_timeout_sec"`
	MekNetBin         string `yaml:"mek_net_bin"`
	MekNetNoProxyPath string `yaml:"mek_net_no_proxy_path"`
}

type MangaConfig struct {
	Enabled          bool   `yaml:"enabled"`
	DataDir          string `yaml:"data_dir"`
	LocalDir         string `yaml:"local_dir"`
	ProxyURL         string `yaml:"proxy_url"`
	FallbackProxyURL string `yaml:"fallback_proxy_url"`
	MihomoSocket     string `yaml:"mihomo_socket"`
	MihomoGroup      string `yaml:"mihomo_group"`
	ProbeIntervalMin int    `yaml:"probe_interval_min"`
	RecordDB         bool   `yaml:"record_db"`

	// On-demand ACG title translation (stateless, one python process per call).
	TranslatePython   string `yaml:"translate_python"`
	TranslateScript   string `yaml:"translate_script"`
	TranslateAPIKey   string `yaml:"translate_api_key"`
	TranslateBaseURL  string `yaml:"translate_base_url"`
	TranslateModel    string `yaml:"translate_model"`
	TranslateProxyURL string `yaml:"translate_proxy_url"`
}

type ServerConfig struct {
	Listen          string `yaml:"listen"`
	AuthToken       string `yaml:"auth_token"`
	ReadTimeoutSec  int    `yaml:"read_timeout_sec"`
	WriteTimeoutSec int    `yaml:"write_timeout_sec"`
	MaxBodyBytes    int64  `yaml:"max_body_bytes"`
}

type StorageConfig struct {
	DataDir         string `yaml:"data_dir"`
	DBPath          string `yaml:"db_path"`
	AssetsDir       string `yaml:"assets_dir"`
	ColdDir         string `yaml:"cold_dir"`
	EnergyDir       string `yaml:"energy_dir"`
	CameraDir       string `yaml:"camera_dir"`
	RoutersDir      string `yaml:"routers_dir"`
	ThumbCacheMaxMB int    `yaml:"thumb_cache_max_mb"`
}

type ArchiveConfig struct {
	Enabled           bool `yaml:"enabled"`
	WorkerConcurrency int  `yaml:"worker_concurrency"`
	TaskTimeoutSec    int  `yaml:"task_timeout_sec"`
	WarmAfterDays     int  `yaml:"warm_after_days"`
	ColdAfterDays     int  `yaml:"cold_after_days"`
}

func Default() Config {
	return Config{
		Server: ServerConfig{
			Listen:          "127.0.0.1:8780",
			ReadTimeoutSec:  30,
			WriteTimeoutSec: 60,
			MaxBodyBytes:    512 * 1024 * 1024, // 512 MiB
		},
		Storage: StorageConfig{
			DataDir:         "./data",
			DBPath:          "./data/keeper.db",
			AssetsDir:       "./data/assets",
			ColdDir:         "./data/cold",
			EnergyDir:       "./data/energy",
			CameraDir:       "./data/camera",
			RoutersDir:      "./data/routers",
			ThumbCacheMaxMB: 256,
		},
		Archive: ArchiveConfig{
			Enabled:           true,
			WorkerConcurrency: 1,
			TaskTimeoutSec:    300,
			WarmAfterDays:     30,
			ColdAfterDays:     30,
		},
		Manga: MangaConfig{
			Enabled:          true,
			DataDir:          "./data/manga",
			LocalDir:         "./data/manga/local",
			ProxyURL:         "http://127.0.0.1:17899",
			FallbackProxyURL: "http://127.0.0.1:7897",
			MihomoSocket:     "/tmp/verge/verge-mihomo.sock",
			MihomoGroup:      "Keeper-Manga",
			ProbeIntervalMin: 15,
			RecordDB:         false,

			TranslatePython:   "python3",
			TranslateScript:   "/opt/manga-translator/translate_title.py",
			TranslateBaseURL:  "https://opencode.ai/zen/go/v1",
			TranslateModel:    "deepseek-v4.1-flash",
			TranslateProxyURL: "http://127.0.0.1:17899",
		},
		Fleet: FleetConfig{
			Enabled:           false,
			FleetDir:          "/srv/mek/fleet",
			ManifestPath:      "/srv/mek/MANIFEST.md",
			ContextJSONPath:   "/srv/mek/fleet-context.json",
			DataDir:           "/srv/mek/data/fleet",
			AuditLogPath:      "/srv/mek/logs/mek-audit.jsonl",
			PollIntervalSec:   60,
			SSHTimeoutSec:     6,
			MekNetBin:         "/opt/mek-net/bin/mek-net",
			MekNetNoProxyPath: "/opt/mek-net/config/no-proxy.sh",
		},
	}
}

// Load reads YAML configuration if path is non-empty, then applies environment overrides.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return Config{}, err
		}
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return Config{}, err
		}
	}

	if v := os.Getenv("KEEPER_LISTEN"); v != "" {
		cfg.Server.Listen = v
	}
	if v := os.Getenv("KEEPER_AUTH_TOKEN"); v != "" {
		cfg.Server.AuthToken = v
	}
	if v := os.Getenv("KEEPER_DATA_DIR"); v != "" {
		cfg.Storage.DataDir = v
		cfg.Storage.DBPath = filepath.Join(v, "keeper.db")
		cfg.Storage.AssetsDir = filepath.Join(v, "assets")
		cfg.Storage.ColdDir = filepath.Join(v, "cold")
		cfg.Storage.EnergyDir = filepath.Join(v, "energy")
		cfg.Storage.CameraDir = filepath.Join(v, "camera")
		cfg.Storage.RoutersDir = filepath.Join(v, "routers")
		cfg.Manga.DataDir = filepath.Join(v, "manga")
		cfg.Manga.LocalDir = filepath.Join(v, "manga", "local")
	}
	if v := os.Getenv("KEEPER_MANGA_DATA_DIR"); v != "" {
		cfg.Manga.DataDir = v
	}
	if v := os.Getenv("KEEPER_MANGA_LOCAL_DIR"); v != "" {
		cfg.Manga.LocalDir = v
	}
	if v := os.Getenv("KEEPER_MANGA_PROXY_URL"); v != "" {
		cfg.Manga.ProxyURL = v
	}
	if v := os.Getenv("KEEPER_MANGA_FALLBACK_PROXY_URL"); v != "" {
		cfg.Manga.FallbackProxyURL = v
	}
	if v := os.Getenv("KEEPER_MIHOMO_SOCKET"); v != "" {
		cfg.Manga.MihomoSocket = v
	}
	if v := os.Getenv("KEEPER_MIHOMO_GROUP"); v != "" {
		cfg.Manga.MihomoGroup = v
	}
	if v := os.Getenv("KEEPER_MANGA_RECORD_DB"); v != "" {
		cfg.Manga.RecordDB = v == "1" || v == "true" || v == "yes"
	}
	if v := os.Getenv("KEEPER_TRANSLATE_PYTHON"); v != "" {
		cfg.Manga.TranslatePython = v
	}
	if v := os.Getenv("KEEPER_TRANSLATE_SCRIPT"); v != "" {
		cfg.Manga.TranslateScript = v
	}
	if v := os.Getenv("KEEPER_TRANSLATE_API_KEY"); v != "" {
		cfg.Manga.TranslateAPIKey = v
	} else if v := os.Getenv("OPENCODE_GO_API_KEY"); v != "" {
		cfg.Manga.TranslateAPIKey = v
	}
	if v := os.Getenv("KEEPER_TRANSLATE_BASE_URL"); v != "" {
		cfg.Manga.TranslateBaseURL = v
	}
	if v := os.Getenv("KEEPER_TRANSLATE_MODEL"); v != "" {
		cfg.Manga.TranslateModel = v
	}
	// Deliberate: an explicitly empty KEEPER_TRANSLATE_PROXY_URL disables the proxy.
	if v, ok := os.LookupEnv("KEEPER_TRANSLATE_PROXY_URL"); ok {
		cfg.Manga.TranslateProxyURL = strings.TrimSpace(v)
	}
	if v := os.Getenv("KEEPER_ENERGY_DIR"); v != "" {
		cfg.Storage.EnergyDir = v
	}
	if v := os.Getenv("KEEPER_ROUTERS_DIR"); v != "" {
		cfg.Storage.RoutersDir = v
	}
	if v := os.Getenv("KEEPER_DB_PATH"); v != "" {
		cfg.Storage.DBPath = v
	}
	if v := os.Getenv("KEEPER_ASSETS_DIR"); v != "" {
		cfg.Storage.AssetsDir = v
	}
	if v := os.Getenv("KEEPER_MAX_BODY_BYTES"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			cfg.Server.MaxBodyBytes = n
		}
	}
	if v := os.Getenv("KEEPER_FLEET_DIR"); v != "" {
		cfg.Fleet.FleetDir = v
	}
	if v := os.Getenv("KEEPER_MANIFEST_PATH"); v != "" {
		cfg.Fleet.ManifestPath = v
	}
	if v := os.Getenv("KEEPER_FLEET_CONTEXT_PATH"); v != "" {
		cfg.Fleet.ContextJSONPath = v
	}
	if v := os.Getenv("KEEPER_FLEET_DATA_DIR"); v != "" {
		cfg.Fleet.DataDir = v
	}
	if v := os.Getenv("KEEPER_FLEET_AUDIT_LOG"); v != "" {
		cfg.Fleet.AuditLogPath = v
	}
	if v := os.Getenv("KEEPER_FLEET_POLL_SEC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Fleet.PollIntervalSec = n
		}
	}
	if v := os.Getenv("KEEPER_MEKNET_BIN"); v != "" {
		cfg.Fleet.MekNetBin = v
	}
	if v := os.Getenv("KEEPER_MEKNET_NOPROXY_PATH"); v != "" {
		cfg.Fleet.MekNetNoProxyPath = v
	}
	if v, ok := os.LookupEnv("KEEPER_FLEET_ENABLED"); ok {
		v = strings.ToLower(strings.TrimSpace(v))
		cfg.Fleet.Enabled = v == "1" || v == "true" || v == "yes"
	} else if !cfg.Fleet.Enabled && cfg.Fleet.FleetDir != "" {
		if info, err := os.Stat(cfg.Fleet.FleetDir); err == nil && info.IsDir() {
			cfg.Fleet.Enabled = true
		}
	}

	if cfg.Server.Listen == "" {
		cfg.Server.Listen = "127.0.0.1:8780"
	}
	if cfg.Server.ReadTimeoutSec <= 0 {
		cfg.Server.ReadTimeoutSec = 30
	}
	if cfg.Server.WriteTimeoutSec <= 0 {
		cfg.Server.WriteTimeoutSec = 60
	}
	if cfg.Server.MaxBodyBytes <= 0 {
		cfg.Server.MaxBodyBytes = 512 * 1024 * 1024
	}
	if cfg.Storage.DBPath == "" {
		cfg.Storage.DBPath = filepath.Join(cfg.Storage.DataDir, "keeper.db")
	}
	if cfg.Storage.AssetsDir == "" {
		cfg.Storage.AssetsDir = filepath.Join(cfg.Storage.DataDir, "assets")
	}
	if cfg.Storage.ColdDir == "" {
		cfg.Storage.ColdDir = filepath.Join(cfg.Storage.DataDir, "cold")
	}
	if cfg.Storage.EnergyDir == "" {
		cfg.Storage.EnergyDir = filepath.Join(cfg.Storage.DataDir, "energy")
	}
	if cfg.Storage.RoutersDir == "" {
		cfg.Storage.RoutersDir = filepath.Join(cfg.Storage.DataDir, "routers")
	}
	if cfg.Manga.DataDir == "" {
		cfg.Manga.DataDir = filepath.Join(cfg.Storage.DataDir, "manga")
	}
	if cfg.Manga.LocalDir == "" {
		cfg.Manga.LocalDir = filepath.Join(cfg.Manga.DataDir, "local")
	}
	if cfg.Manga.MihomoGroup == "" {
		cfg.Manga.MihomoGroup = "Keeper-Manga"
	}
	if cfg.Manga.ProbeIntervalMin <= 0 {
		cfg.Manga.ProbeIntervalMin = 15
	}
	if cfg.Server.AuthToken == "" {
		return Config{}, errors.New("server.auth_token or KEEPER_AUTH_TOKEN must be set")
	}

	return cfg, nil
}
