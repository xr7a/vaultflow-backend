package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
)

const envPrefix = "VF"

type Config struct {
	Server  ServerConfig
	CouchDB CouchDBConfig
	LLM     LLMConfig
	Jobs    JobsConfig
}

type ServerConfig struct {
	Port           int
	AllowedOrigins []string
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
	IdleTimeout    time.Duration
}

type CouchDBConfig struct {
	URL            string
	User           string
	Password       string
	DB             string
	RequestTimeout time.Duration
}

type LLMConfig struct {
	URL            string
	Model          string
	APIKey         string
	RequestTimeout time.Duration
}

type JobsConfig struct {
	EnrichConcurrency int
}

func Load(path string) (Config, error) {
	v := viper.New()
	v.SetEnvPrefix(envPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	setDefaults(v)
	if err := readConfig(v, path); err != nil {
		return Config{}, err
	}

	cfg := Config{
		Server: ServerConfig{
			Port:           v.GetInt("server.port"),
			AllowedOrigins: getEnvStringSlice("server.allowed_origins", v.GetStringSlice("server.allowed_origins")),
			ReadTimeout:    v.GetDuration("server.read_timeout"),
			WriteTimeout:   v.GetDuration("server.write_timeout"),
			IdleTimeout:    v.GetDuration("server.idle_timeout"),
		},
		CouchDB: CouchDBConfig{
			URL:            strings.TrimSpace(v.GetString("couchdb.url")),
			User:           strings.TrimSpace(v.GetString("couchdb.user")),
			Password:       v.GetString("couchdb.password"),
			DB:             strings.TrimSpace(v.GetString("couchdb.db")),
			RequestTimeout: v.GetDuration("couchdb.request_timeout"),
		},
		LLM: LLMConfig{
			URL:            strings.TrimSpace(v.GetString("llm.url")),
			Model:          strings.TrimSpace(v.GetString("llm.model")),
			APIKey:         strings.TrimSpace(v.GetString("llm.api_key")),
			RequestTimeout: v.GetDuration("llm.request_timeout"),
		},
		Jobs: JobsConfig{
			EnrichConcurrency: v.GetInt("jobs.enrich_concurrency"),
		},
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func (c Config) Validate() error {
	if c.Server.Port <= 0 {
		return errors.New("server.port must be positive")
	}
	if c.Server.ReadTimeout <= 0 {
		return errors.New("server.read_timeout must be positive")
	}
	if c.Server.WriteTimeout <= 0 {
		return errors.New("server.write_timeout must be positive")
	}
	if c.Server.IdleTimeout <= 0 {
		return errors.New("server.idle_timeout must be positive")
	}
	if c.CouchDB.URL == "" {
		return errors.New("couchdb.url is required")
	}
	if c.CouchDB.DB == "" {
		return errors.New("couchdb.db is required")
	}
	if c.CouchDB.RequestTimeout <= 0 {
		return errors.New("couchdb.request_timeout must be positive")
	}
	if c.LLM.URL == "" {
		return errors.New("llm.url is required")
	}
	if c.LLM.Model == "" {
		return errors.New("llm.model is required")
	}
	if c.LLM.APIKey == "" {
		return errors.New("llm.api_key is required")
	}
	if c.LLM.RequestTimeout <= 0 {
		return errors.New("llm.request_timeout must be positive")
	}
	if c.Jobs.EnrichConcurrency <= 0 {
		return errors.New("jobs.enrich_concurrency must be positive")
	}
	return nil
}

func setDefaults(v *viper.Viper) {
	v.SetDefault("server.port", 8080)
	v.SetDefault("server.allowed_origins", []string{})
	v.SetDefault("server.read_timeout", "10s")
	v.SetDefault("server.write_timeout", "30s")
	v.SetDefault("server.idle_timeout", "60s")
	v.SetDefault("couchdb.request_timeout", "10s")
	v.SetDefault("llm.request_timeout", "30s")
	v.SetDefault("jobs.enrich_concurrency", 5)
}

func readConfig(v *viper.Viper, path string) error {
	if path != "" {
		v.SetConfigFile(path)
	} else {
		v.SetConfigFile("config.yaml")
	}

	if err := v.ReadInConfig(); err != nil {
		var notFound viper.ConfigFileNotFoundError
		if errors.As(err, &notFound) {
			return nil
		}
		if path == "" {
			if _, statErr := os.Stat("config.yaml"); errors.Is(statErr, os.ErrNotExist) {
				return nil
			}
		}
		return fmt.Errorf("read config: %w", err)
	}

	return nil
}

func getEnvStringSlice(key string, fallback []string) []string {
	envKey := envPrefix + "_" + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
	raw, ok := os.LookupEnv(envKey)
	if !ok {
		return fallback
	}
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		values = append(values, part)
	}
	return values
}
