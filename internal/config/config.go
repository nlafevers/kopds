package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config holds the application configuration.
type Config struct {
	LibraryPath        string        `mapstructure:"library_path"`
	DatabasePath       string        `mapstructure:"database_path"`
	BaseURL            string        `mapstructure:"base_url"`
	Port               int           `mapstructure:"port"`
	LogLevel           string        `mapstructure:"log_level"`
	JSONLog            bool          `mapstructure:"json_log"`
	LogPath            string        `mapstructure:"log_path"`
	SyncInterval       time.Duration `mapstructure:"sync_interval"`
	ImageCachePath     string        `mapstructure:"image_cache_path"`
	ImageCacheMaxCount int           `mapstructure:"image_cache_max_count"`
	StorageCapMB       int           `mapstructure:"storage_cap_mb"`
	RateLimitEnabled   bool          `mapstructure:"rate_limit_enabled"`
	RateLimitPerMinute int           `mapstructure:"rate_limit_per_minute"`
	RateLimitBurst     int           `mapstructure:"rate_limit_burst"`
	TrustProxyHeaders  bool          `mapstructure:"trust_proxy_headers"`
}

// Load loads the configuration from file and environment variables.
func Load() (*Config, error) {
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("./config")
	if dir, err := os.UserConfigDir(); err == nil {
		viper.AddConfigPath(filepath.Join(dir, "kopds"))
	}
	viper.AddConfigPath("/var/lib/kopds")
	viper.AddConfigPath("/etc/kopds")

	viper.SetDefault("library_path", "")
	viper.SetDefault("port", 8080)
	viper.SetDefault("database_path", "./data/kopds.db")
	viper.SetDefault("base_url", "http://localhost:8080")
	viper.SetDefault("log_level", "info")
	viper.SetDefault("json_log", false)
	viper.SetDefault("log_path", "")
	viper.SetDefault("sync_interval", "30m")
	viper.SetDefault("image_cache_path", "cache/images")
	viper.SetDefault("image_cache_max_count", 1000)
	viper.SetDefault("storage_cap_mb", 0)
	viper.SetDefault("rate_limit_enabled", true)
	viper.SetDefault("rate_limit_per_minute", 30)
	viper.SetDefault("rate_limit_burst", 10)
	viper.SetDefault("trust_proxy_headers", false)

	viper.SetEnvPrefix("KOPDS")
	viper.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	viper.AutomaticEnv()

	if err := viper.ReadInConfig(); err != nil {
		var configFileNotFoundError viper.ConfigFileNotFoundError
		if !errors.As(err, &configFileNotFoundError) {
			return nil, err
		}
	}

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, err
	}

	resolveExecutablePaths("kopds", &cfg.DatabasePath, &cfg.LogPath, &cfg.ImageCachePath)

	return &cfg, nil
}

func resolveExecutablePaths(appName string, databasePath *string, logPath *string, extraPaths ...*string) {
	exePath, err := os.Executable()
	if err != nil {
		return
	}

	exeDir := filepath.Dir(exePath)
	resolvePath(exeDir, databasePath)
	if logPath != nil && *logPath != "" {
		resolvePath(exeDir, logPath)
	} else if logPath != nil {
		defaultLog := filepath.Join(exeDir, appName+".log")
		if _, err := os.Stat(defaultLog); err == nil {
			*logPath = defaultLog
		}
	}
	for _, path := range extraPaths {
		resolvePath(exeDir, path)
	}
}

func resolvePath(exeDir string, path *string) {
	if path != nil && *path != "" && !filepath.IsAbs(*path) {
		*path = filepath.Join(exeDir, *path)
	}
}

// Validate ensures the configuration is valid.
func (c *Config) Validate() error {
	if c.LibraryPath == "" {
		return errors.New("library_path is required")
	}

	// Basic check for Calibre library
	info, err := os.Stat(c.LibraryPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("library_path must be a directory")
	}

	if c.ImageCacheMaxCount <= 0 {
		return errors.New("image_cache_max_count must be greater than 0")
	}

	return nil
}
