// Package config loads service configuration from a YAML file plus environment
// variables. Secrets (account password, broker credentials, webhook tokens) are
// NEVER read from the file itself — they come from the environment so the repo
// can stay public. The whole file is passed through os.ExpandEnv, so ${VAR}
// placeholders may be used anywhere (e.g. webhook headers).
package config

import (
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration is a time.Duration that unmarshals from strings like "30s", "5m".
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	if s == "" {
		*d = 0
		return nil
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

// D returns the value as a time.Duration.
func (d Duration) D() time.Duration { return time.Duration(d) }

type Config struct {
	Ecoflow   Ecoflow         `yaml:"ecoflow"`
	HTTP      HTTP            `yaml:"http"`
	Rules     []Rule          `yaml:"rules"`
	Republish Republish       `yaml:"republish"`
	Log       Log             `yaml:"log"`
}

type Ecoflow struct {
	// APIHost is the EcoFlow app API host. Thailand/EU/global => api.ecoflow.com.
	APIHost string `yaml:"api_host"`
	// Email may be set here (non-secret) or via EF_EMAIL. Password is env-only (EF_PASSWORD).
	Email string `yaml:"email"`
	// RefreshInterval re-logs-in and reconnects MQTT to rotate the certificate.
	RefreshInterval Duration `yaml:"refresh_interval"`
	Devices         []Device `yaml:"devices"`
}

type Device struct {
	SN   string `yaml:"sn"`
	Name string `yaml:"name"`
}

type HTTP struct {
	Addr string `yaml:"addr"`
}

type Log struct {
	Level string `yaml:"level"` // debug|info|warn|error
}

type Rule struct {
	Name     string   `yaml:"name"`
	SN       string   `yaml:"sn"`    // optional: restrict to one device; empty = all
	Field    string   `yaml:"field"` // e.g. cms_batt_soc
	Op       string   `yaml:"op"`    // < <= > >= == !=
	Value    float64  `yaml:"value"`
	For      Duration `yaml:"for"`      // condition must hold this long before firing
	Cooldown Duration `yaml:"cooldown"` // min time between fires
	Webhook  *Webhook `yaml:"webhook"`
}

type Webhook struct {
	URL     string            `yaml:"url"`
	Method  string            `yaml:"method"` // default POST
	Headers map[string]string `yaml:"headers"`
	// Body is a Go text/template with .SN .Name .Field .Value .Threshold .Rule available.
	Body            string   `yaml:"body"`
	TimeoutSeconds  int      `yaml:"timeout_seconds"`
	InsecureSkipTLS bool     `yaml:"insecure_skip_tls"`
}

type Republish struct {
	Enabled     bool   `yaml:"enabled"`
	Broker      string `yaml:"broker"`       // tcp://host:1883 or ssl://host:8883
	TopicPrefix string `yaml:"topic_prefix"` // default "ecoflow"
	ClientID    string `yaml:"client_id"`
	// Username/Password via env REPUBLISH_USER / REPUBLISH_PASS.
	Username        string `yaml:"username"`
	PerField        bool   `yaml:"per_field"` // also publish <prefix>/<sn>/<field>
	InsecureSkipTLS bool   `yaml:"insecure_skip_tls"`
}

// Load reads, env-expands, and validates the config file.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	expanded := os.ExpandEnv(string(raw))

	var cfg Config
	if err := yaml.Unmarshal([]byte(expanded), &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	cfg.applyDefaults()
	cfg.applyEnvSecrets()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Ecoflow.APIHost == "" {
		c.Ecoflow.APIHost = "api.ecoflow.com"
	}
	if c.Ecoflow.RefreshInterval == 0 {
		c.Ecoflow.RefreshInterval = Duration(12 * time.Hour)
	}
	if c.HTTP.Addr == "" {
		c.HTTP.Addr = ":8080"
	}
	if c.Republish.TopicPrefix == "" {
		c.Republish.TopicPrefix = "ecoflow"
	}
	if c.Log.Level == "" {
		c.Log.Level = "info"
	}
	for i := range c.Rules {
		if c.Rules[i].Webhook != nil && c.Rules[i].Webhook.Method == "" {
			c.Rules[i].Webhook.Method = "POST"
		}
	}
}

// Password holds the EcoFlow app password from EF_PASSWORD (never persisted here).
func (c *Config) applyEnvSecrets() {
	if v := os.Getenv("EF_EMAIL"); v != "" {
		c.Ecoflow.Email = v
	}
	if v := os.Getenv("EF_API_HOST"); v != "" {
		c.Ecoflow.APIHost = v
	}
	if v := os.Getenv("REPUBLISH_USER"); v != "" {
		c.Republish.Username = v
	}
}

// Password returns the EcoFlow app password from the environment.
func (c *Config) Password() string { return os.Getenv("EF_PASSWORD") }

// RepublishPassword returns the local-broker password from the environment.
func (c *Config) RepublishPassword() string { return os.Getenv("REPUBLISH_PASS") }

func (c *Config) validate() error {
	if c.Ecoflow.Email == "" {
		return fmt.Errorf("ecoflow email required (set EF_EMAIL or ecoflow.email)")
	}
	if c.Password() == "" {
		return fmt.Errorf("EF_PASSWORD environment variable required")
	}
	if len(c.Ecoflow.Devices) == 0 {
		return fmt.Errorf("at least one ecoflow.devices entry required")
	}
	for _, d := range c.Ecoflow.Devices {
		if d.SN == "" {
			return fmt.Errorf("device entry missing sn")
		}
	}
	for _, r := range c.Rules {
		if r.Webhook == nil {
			return fmt.Errorf("rule %q has no action (webhook)", r.Name)
		}
		switch r.Op {
		case "<", "<=", ">", ">=", "==", "!=":
		default:
			return fmt.Errorf("rule %q invalid op %q", r.Name, r.Op)
		}
	}
	if c.Republish.Enabled && c.Republish.Broker == "" {
		return fmt.Errorf("republish.enabled but broker empty")
	}
	return nil
}
