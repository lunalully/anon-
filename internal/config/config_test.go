package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"ANON_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "ANON_HIBP_API_KEY", "HIBP_API_KEY",
		"ANON_BRAVE_API_KEY", "BRAVE_API_KEY", "ANON_SERPER_API_KEY", "SERPER_API_KEY", "ANON_SEARXNG_URL"} {
		t.Setenv(k, "")
	}
}

func TestLoadDefaultsWhenMissing(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "missing.yaml")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Workers != 8 || cfg.Language != "en" || cfg.Timeout.Std() != 20*time.Second {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.Storage.Database != "~/.local/share/anon/anon.db" || cfg.ReportsDir != "./reports" {
		t.Fatalf("unexpected storage defaults: %+v", cfg.Storage)
	}
	if !cfg.Modules.Correlation.Enabled || !cfg.Modules.Username.Enabled {
		t.Fatal("modules should default to enabled")
	}
}

func TestLoadYAMLOverridesAndEnv(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "config.yaml")
	yaml := `
version: 1
language: pt-br
workers: 9
timeout: 15s
investigation_timeout: 2m
modules:
  github:
    enabled: false
sources:
  web:
    brave: true
    max_results: 7
`
	if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_TOKEN", "ghp_env_secret_123456")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Workers != 9 || cfg.Timeout.Std() != 15*time.Second || cfg.InvestigationTimeout.Std() != 2*time.Minute {
		t.Fatalf("overrides not applied: %+v", cfg)
	}
	if cfg.Language != "pt-BR" {
		t.Errorf("language = %q, want pt-BR", cfg.Language)
	}
	if cfg.Modules.GitHub.Enabled {
		t.Error("github module should be disabled")
	}
	if !cfg.Modules.Username.Enabled || cfg.Modules.Username.MaxConcurrency != 12 {
		t.Errorf("unspecified module settings should keep defaults: %+v", cfg.Modules.Username)
	}
	if !cfg.Sources.Web.Brave || cfg.Sources.Web.MaxResults != 7 || !cfg.Sources.Web.DuckDuckGo {
		t.Errorf("web source overrides wrong: %+v", cfg.Sources.Web)
	}
	if cfg.APIKeys.GitHub != "ghp_env_secret_123456" {
		t.Errorf("env token was not applied")
	}
	masked := Masked(cfg)
	if strings.Contains(masked.APIKeys.GitHub, "ghp_env") || masked.APIKeys.GitHub != "******** (set)" {
		t.Errorf("secret not masked: %q", masked.APIKeys.GitHub)
	}
	if got, ok := GetValue(cfg, "workers"); !ok || got != "9" {
		t.Errorf("GetValue workers = %q, %v", got, ok)
	}
	if got, ok := GetValue(cfg, "api_keys.github"); !ok || strings.Contains(got, "ghp_env") {
		t.Errorf("GetValue secret leaked or missing: %q, %v", got, ok)
	}
	if got, ok := GetValue(cfg, "modules.github.enabled"); !ok || got != "false" {
		t.Errorf("GetValue modules.github.enabled = %q, %v", got, ok)
	}
	if _, ok := GetValue(cfg, "does.not.exist"); ok {
		t.Error("unknown key should not resolve")
	}
}

func TestLoadRejectsUnknownAndInvalid(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	cases := map[string]string{
		"unknown":            "version: 1\nunknown_key: true\n",
		"bad language":       "version: 1\nlanguage: fr\n",
		"workers low":        "version: 1\nworkers: 0\n",
		"workers high":       "version: 1\nworkers: 99\n",
		"correlation off":    "version: 1\nmodules:\n  correlation:\n    enabled: false\n",
		"timeout too large":  "version: 1\ninvestigation_timeout: 3h\ntimeout: 30s\n",
		"bad searx url":      "version: 1\nsources:\n  web:\n    searxng_url: ftp://example.com\n",
		"bad cache ttl":      "version: 1\ncache:\n  ttl: 0s\n",
		"empty reports dir":  "version: 1\nreports_dir: ''\n",
		"bad module concur":  "version: 1\nmodules:\n  web:\n    max_concurrency: 0\n",
		"malformed duration": "version: 1\ntimeout: forever\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".yaml")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Errorf("expected error for %s", name)
			}
		})
	}
}

func TestInitFileAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.yaml")
	if err := InitFile(path, false); err != nil {
		t.Fatalf("InitFile: %v", err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", st.Mode().Perm())
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load initialized config: %v", err)
	}
	if cfg.Workers != 8 {
		t.Errorf("initialized workers = %d", cfg.Workers)
	}
	if err := InitFile(path, false); err == nil {
		t.Error("InitFile without overwrite should fail on existing file")
	}
	if err := InitFile(path, true); err != nil {
		t.Errorf("InitFile overwrite: %v", err)
	}
}

func TestSetKeyPersistenceValidationAndEnvIsolation(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	t.Setenv("HIBP_API_KEY", "hibp_env_secret_value")

	if err := SetKey(path, "workers", "12"); err != nil {
		t.Fatalf("SetKey workers: %v", err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Workers != 12 {
		t.Errorf("workers = %d, want 12", cfg.Workers)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "hibp_env_secret_value") {
		t.Error("environment secret was persisted into config file")
	}
	if !strings.Contains(string(raw), "api_keys:") {
		t.Error("seeded config should contain api_keys section")
	}
	if err := SetKey(path, "api_keys.github", `"ghp_file_secret_987654"`); err != nil {
		t.Fatalf("SetKey token: %v", err)
	}
	raw2, _ := os.ReadFile(path)
	if !strings.Contains(string(raw2), "ghp_file_secret_987654") {
		t.Error("explicitly set API key was not persisted")
	}
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode after SetKey = %o, want 600", st.Mode().Perm())
	}

	// Invalid value must leave the file unchanged.
	before, _ := os.ReadFile(path)
	if err := SetKey(path, "workers", "0"); err == nil {
		t.Error("expected validation error for workers=0")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Error("invalid SetKey modified the config file")
	}
	if err := SetKey(path, "nope.unknown", "x"); err == nil {
		t.Error("expected unknown key rejection")
	}
	if err := SetKey(path, "modules.correlation.enabled", "false"); err == nil {
		t.Error("expected correlation disable rejection")
	}
	if err := SetKey(path, "sources.web.searxng_url", "https://search.example/?token=abc"); err != nil {
		t.Fatalf("SetKey searxng url: %v", err)
	}
	cfg, _ = Load(path)
	if !strings.Contains(Masked(cfg).Sources.Web.SearxngURL, "REDACTED") {
		t.Errorf("searxng token not masked: %q", Masked(cfg).Sources.Web.SearxngURL)
	}
}

func TestDurationIntegerSecondsAndResolvePath(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte("version: 1\ntimeout: 30\ninvestigation_timeout: 90\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Timeout.Std() != 30*time.Second || cfg.InvestigationTimeout.Std() != 90*time.Second {
		t.Errorf("integer seconds not parsed: %v %v", cfg.Timeout, cfg.InvestigationTimeout)
	}
	t.Setenv("ANON_CONFIG", path)
	if got := DefaultConfigPath(); got != path {
		t.Errorf("DefaultConfigPath with env = %q, want %q", got, path)
	}
	home, _ := os.UserHomeDir()
	if got := ResolvePath("~/x/y"); got != filepath.Join(home, "x", "y") {
		t.Errorf("ResolvePath ~ = %q", got)
	}
	if got := ResolvePath("/abs/path"); got != "/abs/path" {
		t.Errorf("ResolvePath abs = %q", got)
	}
}

func TestExampleConfigFileIsValid(t *testing.T) {
	clearEnv(t)
	cfg, err := Load("../../configs/config.example.yaml")
	if err != nil {
		t.Fatalf("example config invalid: %v", err)
	}
	if cfg.Workers != 8 || cfg.Sources.Username.IncludeNSFW || cfg.Sources.Web.DuckDuckGo != true {
		t.Errorf("example defaults unexpected: %+v", cfg)
	}
}

func TestRedactError(t *testing.T) {
	cfg := Default()
	cfg.APIKeys.GitHub = "ghp_supersecret"
	cfg.APIKeys.Brave = "brave_secret_key"
	err := errorsNew("request failed with ghp_supersecret and brave_secret_key")
	red := cfg.RedactError(err)
	if strings.Contains(red, "supersecret") || strings.Contains(red, "brave_secret") || !strings.Contains(red, "REDACTED") {
		t.Errorf("RedactError = %q", red)
	}
}

func errorsNew(s string) error { return &simpleError{s: s} }

type simpleError struct{ s string }

func (e *simpleError) Error() string { return e.s }
