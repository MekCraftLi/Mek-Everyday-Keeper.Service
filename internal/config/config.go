package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Storage StorageConfig `yaml:"storage"`
	Archive ArchiveConfig `yaml:"archive"`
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
			ThumbCacheMaxMB: 256,
		},
		Archive: ArchiveConfig{
			Enabled:           true,
			WorkerConcurrency: 1,
			TaskTimeoutSec:    300,
			WarmAfterDays:     30,
			ColdAfterDays:     90,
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
	}
	if v := os.Getenv("KEEPER_ENERGY_DIR"); v != "" {
		cfg.Storage.EnergyDir = v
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
	if cfg.Server.AuthToken == "" {
		return Config{}, errors.New("server.auth_token or KEEPER_AUTH_TOKEN must be set")
	}

	return cfg, nil
}
