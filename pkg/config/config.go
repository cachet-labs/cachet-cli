package config

import (
	"fmt"
	"regexp"

	"github.com/spf13/viper"
)

type Config struct {
	Provider    string          `mapstructure:"provider"`
	APIKey      string          `mapstructure:"apiKey"`
	Model       string          `mapstructure:"model"`
	Temperature float64         `mapstructure:"temperature"`
	Redact      RedactConfig    `mapstructure:"redact"`
	Dev         DevConfig       `mapstructure:"dev"`
	Embeddings  EmbeddingConfig `mapstructure:"embeddings"`
}

// EmbeddingConfig enables tier-2 semantic recall. It is entirely optional: when
// Provider is empty, cachet uses component-wise (tier-1) recall only and makes
// no embedding network calls. Provider is "openai" or "ollama".
type EmbeddingConfig struct {
	Provider string `mapstructure:"provider"` // "openai" | "ollama" | "" (off)
	APIKey   string `mapstructure:"apiKey"`   // openai key (ignored for ollama)
	Model    string `mapstructure:"model"`    // optional; provider default otherwise
	URL      string `mapstructure:"url"`      // ollama base URL (default http://localhost:11434)
}

// Enabled reports whether an embedding provider is configured.
func (e EmbeddingConfig) Enabled() bool {
	switch e.Provider {
	case "openai":
		return e.APIKey != ""
	case "ollama":
		return true // local; no key required
	default:
		return false
	}
}

type RedactConfig struct {
	Headers  []string `mapstructure:"headers"`
	Patterns []string `mapstructure:"patterns"`
}

// DevConfig holds settings for `cachet dev` — the combined dev-server + proxy supervisor.
type DevConfig struct {
	Command   string `mapstructure:"command"`   // shell command to start the dev server (e.g. "bun run dev")
	Port      int    `mapstructure:"port"`      // dev server port (default 3000)
	ProxyPort int    `mapstructure:"proxyPort"` // cachet proxy port (default 8080)
	MinStatus int    `mapstructure:"minStatus"` // lowest status code to capture (default 400)
}

// Load reads cachet.config.json from the current directory, applies env overrides.
// Returns an empty Config (not an error) when the config file is absent.
func Load() (*Config, error) {
	v := viper.New()
	v.SetConfigName("cachet.config")
	v.SetConfigType("json")
	v.AddConfigPath(".")

	v.SetDefault("model", "claude-sonnet-4-6")
	v.SetDefault("temperature", 0.2)

	v.SetEnvPrefix("CACHET")
	_ = v.BindEnv("apiKey", "CACHET_API_KEY")
	_ = v.BindEnv("provider", "CACHET_PROVIDER")
	_ = v.BindEnv("model", "CACHET_MODEL")

	if err := v.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); !ok {
			return nil, fmt.Errorf("read config: %w", err)
		}
	}

	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	return &cfg, nil
}

// Validate returns a hard error for configuration values that would fail at
// runtime: an unknown non-empty provider, a temperature outside [0, 2], or a
// redact pattern that does not compile. It is intentionally separate from Load
// so that Load stays lenient (no-config mode and `cachet --help` must work);
// the cmd layer is expected to call Validate before performing real work.
//
// An empty provider is allowed (no-config / stdout fallback). A clean or empty
// Config returns nil.
func (c *Config) Validate() error {
	switch c.Provider {
	case "", "anthropic", "openai":
		// allowed
	default:
		return fmt.Errorf("unknown provider %q (allowed: anthropic, openai)", c.Provider)
	}

	if c.Temperature < 0 || c.Temperature > 2 {
		return fmt.Errorf("temperature %v out of range (must be between 0 and 2)", c.Temperature)
	}

	for _, p := range c.Redact.Patterns {
		if _, err := regexp.Compile(p); err != nil {
			return fmt.Errorf("invalid redact pattern %q: %w", p, err)
		}
	}

	return nil
}

// Warnings returns soft notices about a configuration that is usable but likely
// not what the user intended. These are NOT errors — the CLI should print them
// and continue. Returns nil when there is nothing to warn about.
func (c *Config) Warnings() []string {
	var warnings []string

	if c.Provider != "" && c.APIKey == "" {
		warnings = append(warnings,
			fmt.Sprintf("provider %q set but apiKey is empty — falling back to stdout mode", c.Provider))
	}
	if c.Provider == "" && c.APIKey != "" {
		warnings = append(warnings,
			"apiKey set but provider is empty — falling back to stdout mode (set provider to 'anthropic' or 'openai')")
	}

	return warnings
}
