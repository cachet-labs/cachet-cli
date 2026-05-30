package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr bool
		// errContains, when non-empty, must appear in the returned error.
		errContains string
	}{
		{
			name:    "empty config (no provider) is valid",
			cfg:     Config{},
			wantErr: false,
		},
		{
			name:    "clean anthropic config",
			cfg:     Config{Provider: "anthropic", APIKey: "sk-ant-x", Temperature: 0.2},
			wantErr: false,
		},
		{
			name:    "clean openai config",
			cfg:     Config{Provider: "openai", APIKey: "sk-x", Temperature: 1.0},
			wantErr: false,
		},
		{
			name:        "unknown non-empty provider is rejected and names the value",
			cfg:         Config{Provider: "anthropi"},
			wantErr:     true,
			errContains: "anthropi",
		},
		{
			name:        "temperature below range rejected",
			cfg:         Config{Provider: "anthropic", APIKey: "k", Temperature: -0.1},
			wantErr:     true,
			errContains: "temperature",
		},
		{
			name:        "temperature above range rejected",
			cfg:         Config{Provider: "anthropic", APIKey: "k", Temperature: 2.5},
			wantErr:     true,
			errContains: "temperature",
		},
		{
			name:    "temperature at lower bound 0 accepted",
			cfg:     Config{Temperature: 0},
			wantErr: false,
		},
		{
			name:    "temperature at upper bound 2 accepted",
			cfg:     Config{Temperature: 2},
			wantErr: false,
		},
		{
			name: "bad redact pattern rejected and names the pattern",
			cfg: Config{
				Temperature: 0.2,
				Redact:      RedactConfig{Patterns: []string{"valid", "([unclosed"}},
			},
			wantErr:     true,
			errContains: "([unclosed",
		},
		{
			name: "all valid redact patterns accepted",
			cfg: Config{
				Temperature: 0.2,
				Redact:      RedactConfig{Patterns: []string{"Bearer [^ ]+", `\d+`}},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Validate() = nil, want error")
				}
				if tt.errContains != "" && !strings.Contains(err.Error(), tt.errContains) {
					t.Fatalf("Validate() error = %q, want it to contain %q", err.Error(), tt.errContains)
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
		})
	}
}

func TestWarnings(t *testing.T) {
	tests := []struct {
		name       string
		cfg        Config
		wantCount  int
		wantSubstr string
	}{
		{
			name:      "clean config has no warnings",
			cfg:       Config{Provider: "anthropic", APIKey: "sk-ant-x"},
			wantCount: 0,
		},
		{
			name:      "empty config has no warnings",
			cfg:       Config{},
			wantCount: 0,
		},
		{
			name:       "provider set but apiKey empty warns",
			cfg:        Config{Provider: "anthropic"},
			wantCount:  1,
			wantSubstr: "apiKey is empty",
		},
		{
			name:       "apiKey set but provider empty warns",
			cfg:        Config{APIKey: "sk-x"},
			wantCount:  1,
			wantSubstr: "provider",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.cfg.Warnings()
			if len(got) != tt.wantCount {
				t.Fatalf("Warnings() = %v (len %d), want len %d", got, len(got), tt.wantCount)
			}
			if tt.wantCount == 0 && got != nil {
				t.Fatalf("Warnings() = %v, want nil for clean config", got)
			}
			if tt.wantSubstr != "" {
				joined := strings.Join(got, "\n")
				if !strings.Contains(joined, tt.wantSubstr) {
					t.Fatalf("Warnings() = %v, want one containing %q", got, tt.wantSubstr)
				}
			}
		})
	}
}

func TestLoadEnvOverridesFileValues(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "cachet.config.json")
	fileJSON := `{
		"provider": "openai",
		"apiKey": "file-key",
		"model": "file-model"
	}`
	if err := os.WriteFile(cfgPath, []byte(fileJSON), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Chdir(dir)
	t.Setenv("CACHET_API_KEY", "env-key")
	t.Setenv("CACHET_PROVIDER", "anthropic")
	t.Setenv("CACHET_MODEL", "env-model")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.APIKey != "env-key" {
		t.Errorf("APIKey = %q, want env override %q", cfg.APIKey, "env-key")
	}
	if cfg.Provider != "anthropic" {
		t.Errorf("Provider = %q, want env override %q", cfg.Provider, "anthropic")
	}
	if cfg.Model != "env-model" {
		t.Errorf("Model = %q, want env override %q", cfg.Model, "env-model")
	}
}

func TestLoadNoConfigNoError(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() with no config should not error, got: %v", err)
	}
	if cfg == nil {
		t.Fatal("Load() returned nil config")
	}
	// No-config mode must produce a config that passes Validate (lenient default).
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config should be valid, got: %v", err)
	}
}
