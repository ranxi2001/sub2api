package config

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// LoadForMigrations reads only PostgreSQL/timezone settings. Migration jobs must
// not validate OAuth, JWT, Redis, HTTP or worker configuration or bootstrap users.
// Environment overrides the same config sources as normal startup.
func LoadForMigrations() (*Config, error) {
	v := viper.New()
	v.SetConfigName("config")
	v.SetConfigType("yaml")
	configureConfigSource(v.SetConfigFile, v.AddConfigPath)
	v.AutomaticEnv()
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	setDatabaseDefaults(v.SetDefault)
	v.SetDefault("timezone", "Asia/Shanghai")
	if err := v.ReadInConfig(); err != nil {
		var missing viper.ConfigFileNotFoundError
		if !errors.As(err, &missing) {
			return nil, errors.New("cannot read migration config; check CONFIG_FILE and YAML syntax")
		}
	}
	var cfg struct {
		Database DatabaseConfig `mapstructure:"database"`
		Timezone string         `mapstructure:"timezone"`
	}
	// Unmarshal only database settings; error values can contain credentials.
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, errors.New("invalid database configuration")
	}
	cfg.Timezone = v.GetString("timezone")
	if tz := strings.TrimSpace(os.Getenv("TZ")); tz != "" {
		cfg.Timezone = tz
	}
	if _, err := time.LoadLocation(cfg.Timezone); err != nil {
		return nil, errors.New("invalid database timezone")
	}
	if err := cfg.Database.ValidateMigrationMode(); err != nil {
		return nil, err
	}
	if cfg.Database.Host == "" || cfg.Database.User == "" || cfg.Database.DBName == "" || cfg.Database.Port < 1 || cfg.Database.Port > 65535 {
		return nil, errors.New("database host, user, dbname and valid port are required")
	}
	return &Config{Database: cfg.Database, Timezone: cfg.Timezone}, nil
}
