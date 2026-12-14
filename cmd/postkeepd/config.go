package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/viper"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/redact"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
)

// envPrefix is the prefix for environment overrides, e.g. POSTKEEP_LISTEN.
const envPrefix = "POSTKEEP"

// Config is the postkeepd configuration, read from a YAML/TOML/JSON file by
// Viper. Scalar keys can be overridden from the environment
// (POSTKEEP_LISTEN, POSTKEEP_DB, POSTKEEP_LOG_LEVEL,
// POSTKEEP_SHUTDOWN_TIMEOUT, POSTKEEP_WEBHOOK_MAX_BODY_BYTES).
// POSTKEEP_REDACT_HEADERS is a comma-separated list that overrides
// redact_headers.
type Config struct {
	Listen          string        `mapstructure:"listen"`
	DB              string        `mapstructure:"db"`
	LogLevel        string        `mapstructure:"log_level"`
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	// RedactHeaders adds header names whose values the API redacts, on top
	// of the built-in defaults (PK-74). It can only add: the defaults are
	// always redacted. Names match case-insensitively. Loaded from
	// redact_headers (a list) or POSTKEEP_REDACT_HEADERS (comma-separated).
	RedactHeaders []string       `mapstructure:"redact_headers"`
	Database      DatabaseConfig `mapstructure:"database"`
	Webhook       WebhookConfig  `mapstructure:"webhook"`
	Routing       RoutingConfig  `mapstructure:"routing"`
	Targets       []TargetConfig `mapstructure:"targets"`
	Auth          AuthConfig     `mapstructure:"auth"`
	Replay        ReplayConfig   `mapstructure:"replay"`
}

// ReplayConfig controls bulk replay (PK-52).
type ReplayConfig struct {
	// MaxEvents caps how many events one bulk replay may replay; a request
	// that matches more is rejected. Default postkeep.DefaultMaxReplayEvents
	// (10,000). POSTKEEP_REPLAY_MAX_EVENTS overrides it.
	MaxEvents int `mapstructure:"max_events"`
}

// TargetConfig is one HTTP forwarding target (PK-34). postkeepd registers a
// built-in worker for it under job kind "forward.<name>"; route events to it
// with a routing rule using that kind. The URL is fixed operator config and
// never taken from event data; only the original body and Headers are sent.
type TargetConfig struct {
	Name    string            `mapstructure:"name"`
	URL     string            `mapstructure:"url"`
	Method  string            `mapstructure:"method"` // POST (default), PUT or PATCH
	Headers map[string]string `mapstructure:"headers"`
	// Timeout bounds one attempt; 0 means forward.DefaultTimeout. It must
	// stay below the job lease (postkeep.DefaultLease).
	Timeout          time.Duration `mapstructure:"timeout"`
	MaxResponseBytes int64         `mapstructure:"max_response_bytes"`
	// AllowPrivateNetworks opts in to loopback/private/link-local
	// destinations (trusted home-lab targets). Off by default.
	AllowPrivateNetworks bool `mapstructure:"allow_private_networks"`
}

// Target converts the config into a forward.Target.
func (t TargetConfig) Target() forward.Target {
	return forward.Target{
		Name: t.Name, URL: t.URL, Method: t.Method, Headers: t.Headers, Timeout: t.Timeout,
		MaxResponseBytes: t.MaxResponseBytes, AllowPrivateNetworks: t.AllowPrivateNetworks,
	}
}

// RoutingConfig holds the routing rules postkeepd adds to its Client at
// startup. Every rule that matches an ingested event enqueues one job; zero
// rules is valid (events are stored, no jobs are enqueued).
type RoutingConfig struct {
	Rules []RuleConfig `mapstructure:"rules"`
}

// RuleConfig is one routing rule; it maps onto postkeep.Rule. Source and
// Kind are required. Header names compare case-insensitively (Viper
// lowercases map keys); use ":path" / ":method" to match the request line
// recorded by the webhook Source.
type RuleConfig struct {
	Name        string            `mapstructure:"name"`
	Source      string            `mapstructure:"source"`
	Endpoint    string            `mapstructure:"endpoint"`
	Headers     map[string]string `mapstructure:"headers"`
	Kind        string            `mapstructure:"kind"`
	Queue       string            `mapstructure:"queue"`
	MaxAttempts int               `mapstructure:"max_attempts"`
}

// Rule converts the config into a postkeep.Rule.
func (r RuleConfig) Rule() postkeep.Rule {
	return postkeep.Rule{
		Name: r.Name, Source: r.Source, Endpoint: r.Endpoint, Headers: r.Headers,
		Kind: r.Kind, Queue: r.Queue, MaxAttempts: r.MaxAttempts,
	}
}

// WebhookConfig configures the webhook Source mounted at /in/{name}.
type WebhookConfig struct {
	// MaxBodyBytes is the request read limit; 0 means the webhook default.
	// Negative values are rejected by validate.
	MaxBodyBytes int64 `mapstructure:"max_body_bytes"`
	// SignatureTolerance is the allowed |now - t| window for
	// Postkeep-Signature. Zero means the webhook default (5 minutes).
	// Negative values are rejected by validate.
	SignatureTolerance time.Duration    `mapstructure:"signature_tolerance"`
	Endpoints          []EndpointConfig `mapstructure:"endpoints"`
}

// EndpointConfig is one named webhook endpoint.
type EndpointConfig struct {
	Name string `mapstructure:"name"`
	// Secret enables Postkeep-Signature HMAC checks
	// (t=<unix>,v1=<hex> of t + "." + body). Empty = open endpoint:
	// anyone who can reach it can store events. After loadConfig it holds
	// the resolved secret, whether it came from secret or secret_file.
	Secret string `mapstructure:"secret"`
	// SecretFile is a path whose contents are the secret, for example a
	// key of a read-only mounted k8s Secret (PK-95). It is read once at
	// startup and one trailing newline is stripped. Setting both secret
	// and secret_file is a startup error.
	SecretFile   string `mapstructure:"secret_file"`
	DedupeHeader string `mapstructure:"dedupe_header"`
}

// endpointKey is the config key used in error messages for endpoint i's
// field (secret or secret_file). It names the endpoint, never its secret.
func endpointKey(e EndpointConfig, i int, field string) string {
	if e.Name == "" {
		return fmt.Sprintf("webhook.endpoints[%d].%s", i, field)
	}
	return fmt.Sprintf("webhook.endpoints[%s].%s", e.Name, field)
}

// errSecretAndSecretFile is returned when an endpoint sets both secret and
// secret_file (PK-95).
var errSecretAndSecretFile = errors.New("set secret or secret_file, not both")

// errEmptySecretFile is returned when secret_file is empty after stripping
// the trailing newline and surrounding whitespace (PK-95).
var errEmptySecretFile = errors.New("secret file is empty")

// loadSecretFiles resolves each endpoint's secret_file into Secret. It runs
// once at startup; there is no reload. Errors name the endpoint and the
// file path, never the file contents.
func (c *Config) loadSecretFiles() error {
	for i := range c.Webhook.Endpoints {
		e := &c.Webhook.Endpoints[i]
		if e.SecretFile == "" {
			continue
		}
		key := endpointKey(*e, i, "secret_file")
		if e.Secret != "" {
			return fmt.Errorf("postkeepd: %s: %w", key, errSecretAndSecretFile)
		}
		raw, err := os.ReadFile(e.SecretFile)
		if err != nil {
			// The *PathError carries the path and the OS reason only.
			return fmt.Errorf("postkeepd: %s: read secret file: %w", key, err)
		}
		secret := string(raw)
		if s, ok := strings.CutSuffix(secret, "\r\n"); ok {
			secret = s
		} else {
			secret = strings.TrimSuffix(secret, "\n")
		}
		if strings.TrimSpace(secret) == "" {
			return fmt.Errorf("postkeepd: %s: %s: %w", key, e.SecretFile, errEmptySecretFile)
		}
		e.Secret = secret
	}
	return nil
}

// normalizeRedactHeaders trims redact_headers entries and drops empty ones
// (a trailing comma in POSTKEEP_REDACT_HEADERS is harmless), then rejects any
// name that is not a valid HTTP header name. Errors name the key and the
// offending name, which is a header name and never a secret value.
func (c *Config) normalizeRedactHeaders() error {
	names := make([]string, 0, len(c.RedactHeaders))
	for _, n := range c.RedactHeaders {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		if !validHeaderName(n) {
			return fmt.Errorf("postkeepd: redact_headers: %q is not a valid HTTP header name", n)
		}
		names = append(names, n)
	}
	c.RedactHeaders = names
	return nil
}

// validHeaderName reports whether name is an RFC 9110 token, the grammar of
// an HTTP header field name.
func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", b) >= 0:
		default:
			return false
		}
	}
	return true
}

// redactor returns the header Redactor for this config: the built-in
// defaults plus RedactHeaders.
func (c Config) redactor() *redact.Redactor {
	return redact.New(redact.WithHeaders(c.RedactHeaders...))
}

// errNoEndpoints is returned when the config has no webhook endpoints.
var errNoEndpoints = errors.New("postkeepd: no webhook endpoints configured (webhook.endpoints)")

// errPlaceholderSecret is wrapped with the config key (never the value) when
// a configured secret is a well-known placeholder (PK-82).
var errPlaceholderSecret = errors.New("is a placeholder and must be replaced with a real secret")

func placeholderSecretError(key string) error {
	return fmt.Errorf("postkeepd: %s: %w", key, errPlaceholderSecret)
}

// isPlaceholderSecret reports whether s is a well-known placeholder after
// trim, ignoring case. A leading Bearer, Basic, or Token scheme is stripped
// so values like "Bearer change-me" are also rejected.
func isPlaceholderSecret(s string) bool {
	v := strings.ToLower(strings.TrimSpace(s))
	if typ, rest, ok := strings.Cut(v, " "); ok {
		switch typ {
		case "bearer", "basic", "token":
			v = strings.TrimSpace(rest)
		}
	}
	switch v {
	case "change-me", "changeme", "replace-me", "replaceme":
		return true
	}
	return false
}

// newConfigViper returns a Viper with every postkeepd default registered and
// the POSTKEEP_* environment overrides bound. Registering a default is what
// makes a key's environment override apply, so loadConfig and
// loadMigrateConfig share it.
func newConfigViper() *viper.Viper {
	v := viper.New()
	v.SetDefault("listen", ":8080")
	v.SetDefault("db", defaultSQLiteDB)
	v.SetDefault("log_level", "info")
	v.SetDefault("shutdown_timeout", 10*time.Second)
	v.SetDefault("redact_headers", []string{}) // registers the key so POSTKEEP_REDACT_HEADERS applies
	v.SetDefault("webhook.max_body_bytes", 0)
	v.SetDefault("webhook.signature_tolerance", time.Duration(0))
	v.SetDefault("auth.disabled", false)
	v.SetDefault("auth.username", "")
	v.SetDefault("auth.password", "")
	// database.* (ADR-0008). Defaults register the keys so the
	// POSTKEEP_DATABASE_* environment overrides apply.
	v.SetDefault("database.url", "")
	v.SetDefault("database.url_file", "")
	v.SetDefault("database.migrate_url", "")
	v.SetDefault("database.migrate_url_file", "")
	v.SetDefault("database.schema", "")
	v.SetDefault("database.max_conns", 0)
	v.SetDefault("database.listen", true)
	v.SetDefault("database.migrate", true)
	v.SetDefault("replay.max_events", postkeep.DefaultMaxReplayEvents)
	v.SetEnvPrefix(envPrefix)
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	return v
}

// loadConfig reads the config file at path (required) and applies
// defaults and environment overrides.
func loadConfig(path string) (Config, error) {
	v := newConfigViper()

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
	if err := cfg.loadSecretFiles(); err != nil {
		return Config{}, err
	}
	if err := cfg.loadDatabaseURLFile(); err != nil {
		return Config{}, err
	}
	if err := cfg.normalizeRedactHeaders(); err != nil {
		return Config{}, err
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
	if c.Replay.MaxEvents < 1 {
		return errors.New("postkeepd: replay.max_events must be >= 1")
	}
	if c.Webhook.MaxBodyBytes < 0 {
		return errors.New("postkeepd: webhook.max_body_bytes must be >= 0")
	}
	if c.Webhook.SignatureTolerance < 0 {
		return errors.New("postkeepd: webhook.signature_tolerance must be >= 0")
	}
	// Name rules (non-empty, unique, no "/") are enforced by webhook.New.
	if _, err := webhook.New(c.webhookConfig()); err != nil {
		return err
	}
	targets := map[string]bool{}
	for i, t := range c.Targets {
		if err := t.Target().Validate(); err != nil {
			return fmt.Errorf("postkeepd: targets[%d]: %w", i, err)
		}
		if targets[t.Name] {
			return fmt.Errorf("postkeepd: targets[%d]: duplicate target name %q", i, t.Name)
		}
		if t.Timeout >= postkeep.DefaultLease {
			return fmt.Errorf("postkeepd: target %s: timeout %s must be below the job lease %s", t.Name, t.Timeout, postkeep.DefaultLease)
		}
		targets[t.Name] = true
	}
	for i, r := range c.Routing.Rules {
		id := r.Name
		if id == "" {
			id = fmt.Sprintf("#%d", i)
		}
		if r.Source == "" {
			return fmt.Errorf("postkeepd: routing rule %s: source is required", id)
		}
		if r.Kind == "" {
			return fmt.Errorf("postkeepd: routing rule %s: kind is required", id)
		}
		if r.MaxAttempts < 0 {
			return fmt.Errorf("postkeepd: routing rule %s: max_attempts must be >= 0", id)
		}
		if name, ok := strings.CutPrefix(r.Kind, forward.KindPrefix); ok && !targets[name] {
			return fmt.Errorf("postkeepd: routing rule %s: kind %s names no configured target %q", id, r.Kind, name)
		}
	}
	if err := c.rejectPlaceholderSecrets(); err != nil {
		return err
	}
	return c.Auth.validate()
}

// rejectPlaceholderSecrets refuses well-known placeholders in configured
// secrets. The error names the config key and never includes the value.
func (c Config) rejectPlaceholderSecrets() error {
	if !c.Auth.Disabled && isPlaceholderSecret(c.Auth.Password) {
		return placeholderSecretError("auth.password")
	}
	for i, e := range c.Webhook.Endpoints {
		secret := strings.TrimSpace(e.Secret)
		if secret == "" {
			continue // empty = open endpoint
		}
		if isPlaceholderSecret(secret) {
			if e.SecretFile != "" {
				return placeholderSecretError(endpointKey(e, i, "secret_file") + " " + e.SecretFile)
			}
			return placeholderSecretError(endpointKey(e, i, "secret"))
		}
	}
	for i, t := range c.Targets {
		name := t.Name
		if name == "" {
			name = fmt.Sprintf("%d", i)
		}
		keys := make([]string, 0, len(t.Headers))
		for header := range t.Headers {
			keys = append(keys, header)
		}
		sort.Strings(keys)
		for _, header := range keys {
			if isPlaceholderSecret(t.Headers[header]) {
				return placeholderSecretError(fmt.Sprintf("targets[%s].headers.%s", name, header))
			}
		}
	}
	return nil
}

func (c Config) webhookConfig() webhook.Config {
	eps := make([]webhook.Endpoint, 0, len(c.Webhook.Endpoints))
	for _, e := range c.Webhook.Endpoints {
		eps = append(eps, webhook.Endpoint{Name: e.Name, Secret: e.Secret, DedupeHeader: e.DedupeHeader})
	}
	return webhook.Config{
		Endpoints:          eps,
		MaxBodyBytes:       c.Webhook.MaxBodyBytes,
		SignatureTolerance: c.Webhook.SignatureTolerance,
	}
}
