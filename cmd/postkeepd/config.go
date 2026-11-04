package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/viper"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
)

// envPrefix is the prefix for environment overrides, e.g. POSTKEEP_LISTEN.
const envPrefix = "POSTKEEP"

// Config is the postkeepd configuration, read from a YAML/TOML/JSON file by
// Viper. Scalar keys can be overridden from the environment
// (POSTKEEP_LISTEN, POSTKEEP_DB, POSTKEEP_LOG_LEVEL,
// POSTKEEP_SHUTDOWN_TIMEOUT, POSTKEEP_WEBHOOK_MAX_BODY_BYTES).
type Config struct {
	Listen          string        `mapstructure:"listen"`
	DB              string        `mapstructure:"db"`
	LogLevel        string        `mapstructure:"log_level"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	Webhook         WebhookConfig `mapstructure:"webhook"`
}

// WebhookConfig configures the webhook Source mounted at /in/{name}.
type WebhookConfig struct {
	// MaxBodyBytes is the request read limit; 0 means the webhook default.
	MaxBodyBytes int64            `mapstructure:"max_body_bytes"`
	Endpoints    []EndpointConfig `mapstructure:"endpoints"`
}

// EndpointConfig is one named webhook endpoint.
type EndpointConfig struct {
	Name string `mapstructure:"name"`
	// Secret enables Postkeep-Signature HMAC checks. Empty = open endpoint:
	// anyone who can reach it can store events.
	Secret       string `mapstructure:"secret"`
	DedupeHeader string `mapstructure:"dedupe_header"`
}

// errNoEndpoints is returned when the config has no webhook endpoints.
var errNoEndpoints = errors.New("postkeepd: no webhook endpoints configured (webhook.endpoints)")

// loadConfig reads the config file at path (required) and applies
// defaults and environment overrides.
func loadConfig(path string) (Config, error) {
	v := viper.New()
	v.SetDefault("listen", ":8080")
	v.SetDefault("db", "postkeep.db")
	v.SetDefault("log_level", "info")
	v.SetDefault("shutdown_timeout", 10*time.Second)
	v.SetDefault("webhook.max_body_bytes", 0)
	v.SetEnvPrefix(envPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if path == "" {
		return Config{}, errors.New("postkeepd: config file required (-config or POSTKEEP_CONFIG)")
	}
	v.SetConfigFile(path)
	if err := v.ReadInConfig(); err != nil {
		return Config{}, fmt.Errorf("postkeepd: read config: %w", err)
	}
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return Config{}, fmt.Errorf("postkeepd: parse config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if c.Listen == "" {
		return errors.New("postkeepd: listen is empty")
	}
	if c.DB == "" {
		return errors.New("postkeepd: db is empty")
	}
	if len(c.Webhook.Endpoints) == 0 {
		return errNoEndpoints
	}
	// Name rules (non-empty, unique, no "/") are enforced by webhook.New.
	_, err := webhook.New(c.webhookConfig())
	return err
}

func (c Config) webhookConfig() webhook.Config {
	eps := make([]webhook.Endpoint, 0, len(c.Webhook.Endpoints))
	for _, e := range c.Webhook.Endpoints {
		eps = append(eps, webhook.Endpoint{Name: e.Name, Secret: e.Secret, DedupeHeader: e.DedupeHeader})
	}
	return webhook.Config{Endpoints: eps, MaxBodyBytes: c.Webhook.MaxBodyBytes}
}
