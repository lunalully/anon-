// Package config loads, validates and persists ANON configuration.
//
// The effective configuration is built from built-in defaults, then the YAML
// file at ~/.config/anon/config.yaml (or $ANON_CONFIG), then supported
// environment variables. Secrets are never logged or exported.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration is a time.Duration that marshals as a human-readable string.
type Duration time.Duration

func (d Duration) Std() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

// MarshalYAML renders durations like "20s".
func (d Duration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// UnmarshalYAML accepts Go duration strings ("20s", "2m") or integer seconds.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode && (node.Tag == "!!int" || node.Tag == "!!float") {
		var n int64
		if err := node.Decode(&n); err != nil {
			return fmt.Errorf("duration must be a string like \"20s\" or integer seconds")
		}
		if n <= 0 {
			return errors.New("duration must be positive")
		}
		*d = Duration(time.Duration(n) * time.Second)
		return nil
	}
	var s string
	if err := node.Decode(&s); err != nil {
		return fmt.Errorf("duration must be a string like \"20s\" or integer seconds")
	}
	if s == "" {
		return errors.New("duration cannot be empty")
	}
	v, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(v)
	return nil
}

// Config is the complete ANON configuration.
type Config struct {
	Version              int           `yaml:"version"`
	Language             string        `yaml:"language"`
	Workers              int           `yaml:"workers"`
	Timeout              Duration      `yaml:"timeout"`
	InvestigationTimeout Duration      `yaml:"investigation_timeout"`
	Cache                CacheConfig   `yaml:"cache"`
	Storage              StorageConfig `yaml:"storage"`
	ReportsDir           string        `yaml:"reports_dir"`
	APIKeys              APIKeys       `yaml:"api_keys"`
	Modules              ModulesConfig `yaml:"modules"`
	Sources              SourcesConfig `yaml:"sources"`
	UI                   UIConfig      `yaml:"ui"`
}

type CacheConfig struct {
	Enabled    bool     `yaml:"enabled"`
	TTL        Duration `yaml:"ttl"`
	MaxEntries int      `yaml:"max_entries"`
}

type StorageConfig struct {
	Database   string `yaml:"database"`
	ResultsDir string `yaml:"results_dir"`
}

// APIKeys holds optional credentials for official or contracted APIs.
// Environment variables override these values; values are never written to
// the database, logs, caches or reports.
type APIKeys struct {
	GitHub string `yaml:"github"`
	HIBP   string `yaml:"hibp"`
	Brave  string `yaml:"brave"`
	Serper string `yaml:"serper"`
}

type ModuleSetting struct {
	Enabled        bool `yaml:"enabled"`
	MaxConcurrency int  `yaml:"max_concurrency"`
}

type ModulesConfig struct {
	Username    ModuleSetting `yaml:"username"`
	Person      ModuleSetting `yaml:"person"`
	Email       ModuleSetting `yaml:"email"`
	Social      ModuleSetting `yaml:"social"`
	GitHub      ModuleSetting `yaml:"github"`
	Web         ModuleSetting `yaml:"web"`
	Correlation ModuleSetting `yaml:"correlation"`
}

type SourcesConfig struct {
	Username UsernameSources `yaml:"username"`
	Person   PersonSources   `yaml:"person"`
	Email    EmailSources    `yaml:"email"`
	Social   SocialSources   `yaml:"social"`
	GitHub   GitHubSources   `yaml:"github"`
	Web      WebSources      `yaml:"web"`
}

type UsernameSources struct {
	// DatasetPath optionally points to a custom Sherlock-format site manifest.
	// When empty, the embedded, attributed snapshot is used.
	DatasetPath string `yaml:"dataset_path"`
	IncludeNSFW bool   `yaml:"include_nsfw"`
	MaxSites    int    `yaml:"max_sites"`
}

type PersonSources struct {
	Wikipedia     bool   `yaml:"wikipedia"`
	Wikidata      bool   `yaml:"wikidata"`
	GitHubUsers   bool   `yaml:"github_users"`
	WikipediaLang string `yaml:"wikipedia_lang"`
	MaxCandidates int    `yaml:"max_candidates"`
	MaxSearchHits int    `yaml:"max_search_hits"`
}

type EmailSources struct {
	Gravatar      bool `yaml:"gravatar"`
	HIBP          bool `yaml:"hibp"`
	GitHubCommits bool `yaml:"github_commits"`
	MaxCommits    int  `yaml:"max_commits"`
}

type SocialSources struct {
	HackerNews bool `yaml:"hackernews"`
	GitLab     bool `yaml:"gitlab"`
	Keybase    bool `yaml:"keybase"`
}

type GitHubSources struct {
	IncludeForks bool `yaml:"include_forks"`
	MaxRepos     int  `yaml:"max_repos"`
	MaxOrgs      int  `yaml:"max_orgs"`
}

type WebSources struct {
	DuckDuckGo bool   `yaml:"duckduckgo"`
	HackerNews bool   `yaml:"hackernews"`
	Brave      bool   `yaml:"brave"`
	Serper     bool   `yaml:"serper"`
	SearxngURL string `yaml:"searxng_url"`
	MaxResults int    `yaml:"max_results"`
}

type UIConfig struct {
	Color      bool `yaml:"color"`
	Animations bool `yaml:"animations"`
	Spinner    bool `yaml:"spinner"`
	Compact    bool `yaml:"compact"`
}

// Default returns a complete configuration with safe defaults.
func Default() *Config {
	return &Config{
		Version:              1,
		Language:             "en",
		Workers:              8,
		Timeout:              Duration(20 * time.Second),
		InvestigationTimeout: Duration(5 * time.Minute),
		Cache: CacheConfig{
			Enabled:    true,
			TTL:        Duration(24 * time.Hour),
			MaxEntries: 5000,
		},
		Storage: StorageConfig{
			Database:   "~/.local/share/anon/anon.db",
			ResultsDir: "./results",
		},
		ReportsDir: "./reports",
		Modules: ModulesConfig{
			Username:    ModuleSetting{Enabled: true, MaxConcurrency: 12},
			Person:      ModuleSetting{Enabled: true, MaxConcurrency: 3},
			Email:       ModuleSetting{Enabled: true, MaxConcurrency: 4},
			Social:      ModuleSetting{Enabled: true, MaxConcurrency: 4},
			GitHub:      ModuleSetting{Enabled: true, MaxConcurrency: 2},
			Web:         ModuleSetting{Enabled: true, MaxConcurrency: 3},
			Correlation: ModuleSetting{Enabled: true, MaxConcurrency: 1},
		},
		Sources: SourcesConfig{
			Username: UsernameSources{MaxSites: 0},
			Person: PersonSources{
				Wikipedia: true, Wikidata: true, GitHubUsers: true,
				WikipediaLang: "en", MaxCandidates: 5, MaxSearchHits: 10,
			},
			Email:  EmailSources{Gravatar: true, HIBP: true, GitHubCommits: true, MaxCommits: 10},
			Social: SocialSources{HackerNews: true, GitLab: true, Keybase: true},
			GitHub: GitHubSources{IncludeForks: false, MaxRepos: 20, MaxOrgs: 10},
			Web: WebSources{
				DuckDuckGo: true, HackerNews: true, Brave: false, Serper: false,
				MaxResults: 10,
			},
		},
		UI: UIConfig{Color: true, Animations: true, Spinner: true, Compact: false},
	}
}

// DefaultConfigPath resolves $ANON_CONFIG or the XDG config location.
func DefaultConfigPath() string {
	if p := strings.TrimSpace(os.Getenv("ANON_CONFIG")); p != "" {
		return ResolvePath(p)
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "anon", "config.yaml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "anon", "config.yaml")
}

// ResolvePath expands a leading "~" to the user's home directory.
func ResolvePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return p
	}
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// Load loads the effective configuration. path may be empty for the default.
// A missing file is not an error: defaults and environment overrides apply.
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read config %s: %w", path, err)
		}
	} else if len(bytes.TrimSpace(data)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", path, err)
		}
	}
	applyEnv(cfg)
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", path, err)
	}
	return cfg, nil
}

// LoadBytes validates YAML content without reading a file.
func LoadBytes(data []byte, source string) (*Config, error) {
	cfg := Default()
	if len(bytes.TrimSpace(data)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(cfg); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", source, err)
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", source, err)
	}
	return cfg, nil
}

func envFirst(names ...string) string {
	for _, n := range names {
		if v := strings.TrimSpace(os.Getenv(n)); v != "" {
			return v
		}
	}
	return ""
}

func applyEnv(cfg *Config) {
	if v := envFirst("ANON_GITHUB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"); v != "" {
		cfg.APIKeys.GitHub = v
	}
	if v := envFirst("ANON_HIBP_API_KEY", "HIBP_API_KEY"); v != "" {
		cfg.APIKeys.HIBP = v
	}
	if v := envFirst("ANON_BRAVE_API_KEY", "BRAVE_API_KEY"); v != "" {
		cfg.APIKeys.Brave = v
	}
	if v := envFirst("ANON_SERPER_API_KEY", "SERPER_API_KEY"); v != "" {
		cfg.APIKeys.Serper = v
	}
	if v := envFirst("ANON_SEARXNG_URL"); v != "" {
		cfg.Sources.Web.SearxngURL = v
	}
}

// Validate checks semantic constraints and normalizes a few enum-like fields.
func (c *Config) Validate() error {
	var errs []string
	if c.Version != 1 {
		errs = append(errs, fmt.Sprintf("version must be 1 (got %d)", c.Version))
	}
	switch strings.ToLower(strings.TrimSpace(c.Language)) {
	case "en", "en-us", "en-gb":
		c.Language = "en"
	case "pt", "pt-br":
		c.Language = "pt-BR"
	default:
		errs = append(errs, fmt.Sprintf("language must be en or pt-BR (got %q)", c.Language))
	}
	if c.Workers < 1 || c.Workers > 64 {
		errs = append(errs, "workers must be between 1 and 64")
	}
	if c.Timeout <= 0 || c.Timeout > Duration(5*time.Minute) {
		errs = append(errs, "timeout must be between 1s and 5m")
	}
	if c.InvestigationTimeout < c.Timeout || c.InvestigationTimeout > Duration(2*time.Hour) {
		errs = append(errs, "investigation_timeout must be >= timeout and <= 2h")
	}
	if c.Cache.TTL <= 0 {
		errs = append(errs, "cache.ttl must be positive")
	}
	if c.Cache.MaxEntries < 0 {
		errs = append(errs, "cache.max_entries cannot be negative")
	}
	if strings.TrimSpace(c.Storage.Database) == "" {
		errs = append(errs, "storage.database cannot be empty")
	}
	if strings.TrimSpace(c.Storage.ResultsDir) == "" {
		errs = append(errs, "storage.results_dir cannot be empty")
	}
	if strings.TrimSpace(c.ReportsDir) == "" {
		errs = append(errs, "reports_dir cannot be empty")
	}
	if !c.Modules.Correlation.Enabled {
		errs = append(errs, "modules.correlation cannot be disabled")
	}
	for name, m := range map[string]ModuleSetting{
		"username": c.Modules.Username, "person": c.Modules.Person, "email": c.Modules.Email,
		"social": c.Modules.Social, "github": c.Modules.GitHub, "web": c.Modules.Web,
		"correlation": c.Modules.Correlation,
	} {
		if m.MaxConcurrency < 1 || m.MaxConcurrency > 64 {
			errs = append(errs, fmt.Sprintf("modules.%s.max_concurrency must be between 1 and 64", name))
		}
	}
	if c.Sources.Username.MaxSites < 0 {
		errs = append(errs, "sources.username.max_sites cannot be negative")
	}
	if c.Sources.Person.MaxCandidates < 1 || c.Sources.Person.MaxCandidates > 25 {
		errs = append(errs, "sources.person.max_candidates must be between 1 and 25")
	}
	if c.Sources.Person.MaxSearchHits < 1 || c.Sources.Person.MaxSearchHits > 50 {
		errs = append(errs, "sources.person.max_search_hits must be between 1 and 50")
	}
	if c.Sources.Person.WikipediaLang == "" {
		errs = append(errs, "sources.person.wikipedia_lang cannot be empty")
	}
	if c.Sources.Email.MaxCommits < 1 || c.Sources.Email.MaxCommits > 50 {
		errs = append(errs, "sources.email.max_commits must be between 1 and 50")
	}
	if c.Sources.GitHub.MaxRepos < 1 || c.Sources.GitHub.MaxRepos > 100 {
		errs = append(errs, "sources.github.max_repos must be between 1 and 100")
	}
	if c.Sources.GitHub.MaxOrgs < 0 || c.Sources.GitHub.MaxOrgs > 100 {
		errs = append(errs, "sources.github.max_orgs must be between 0 and 100")
	}
	if c.Sources.Web.MaxResults < 1 || c.Sources.Web.MaxResults > 50 {
		errs = append(errs, "sources.web.max_results must be between 1 and 50")
	}
	if c.Sources.Web.SearxngURL != "" {
		if !strings.HasPrefix(c.Sources.Web.SearxngURL, "http://") && !strings.HasPrefix(c.Sources.Web.SearxngURL, "https://") {
			errs = append(errs, "sources.web.searxng_url must start with http:// or https://")
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// Header is prepended to generated configuration files.
const Header = "# ANON configuration — https://github.com/lunalully/anon-\n# API keys may also be supplied through environment variables; environment\n# values are never written to this file by `anon config set`.\n"

// MarshaDefault returns a full configuration document with defaults.
func MarshalDefault() ([]byte, error) {
	cfg := Default()
	body, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	return append([]byte(Header), body...), nil
}

// InitFile writes a full default configuration with 0600 permissions.
// If the file already exists and overwrite is false, it returns an error.
func InitFile(path string, overwrite bool) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	if !overwrite {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("config already exists at %s (use --force to overwrite)", path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	data, err := MarshalDefault()
	if err != nil {
		return err
	}
	return writeFileSecure(path, data)
}

func writeFileSecure(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".anon-config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// SetKey updates one dotted YAML key in the config file. It modifies only the
// file's raw content (defaults are inserted when the file is absent), so
// environment-provided secrets are never persisted.
func SetKey(path, dotted, rawValue string) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultConfigPath()
	}
	dotted = strings.TrimSpace(dotted)
	if dotted == "" {
		return errors.New("config key is empty")
	}
	root := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil && len(bytes.TrimSpace(data)) > 0:
		if err := yaml.Unmarshal(data, &root); err != nil {
			return fmt.Errorf("parse config %s: %w", path, err)
		}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("read config %s: %w", path, err)
	default:
		// Seed with defaults so the resulting file is self-contained.
		b, _ := yaml.Marshal(Default())
		if err := yaml.Unmarshal(b, &root); err != nil {
			return err
		}
	}
	var value any
	if err := yaml.Unmarshal([]byte(rawValue), &value); err != nil {
		return fmt.Errorf("invalid value %q: %w", rawValue, err)
	}
	parts := strings.Split(dotted, ".")
	if err := setNested(root, parts, value); err != nil {
		return err
	}
	body, err := yaml.Marshal(root)
	if err != nil {
		return err
	}
	full := append([]byte(Header), body...)
	if _, err := LoadBytes(full, "new config"); err != nil {
		return err
	}
	return writeFileSecure(path, full)
}

func setNested(root map[string]any, parts []string, value any) error {
	cur := root
	for i, part := range parts {
		if part == "" {
			return errors.New("config key contains an empty segment")
		}
		if i == len(parts)-1 {
			cur[part] = value
			return nil
		}
		next, ok := cur[part]
		if !ok || next == nil {
			nm := map[string]any{}
			cur[part] = nm
			cur = nm
			continue
		}
		nm, ok := next.(map[string]any)
		if !ok {
			return fmt.Errorf("config key %q is not a section", strings.Join(parts[:i+1], "."))
		}
		cur = nm
	}
	return nil
}

// Masked returns a copy of the configuration safe for display.
func Masked(c *Config) *Config {
	cp := *c
	cp.APIKeys.GitHub = maskSecret(cp.APIKeys.GitHub)
	cp.APIKeys.HIBP = maskSecret(cp.APIKeys.HIBP)
	cp.APIKeys.Brave = maskSecret(cp.APIKeys.Brave)
	cp.APIKeys.Serper = maskSecret(cp.APIKeys.Serper)
	if cp.Sources.Web.SearxngURL != "" {
		cp.Sources.Web.SearxngURL = maskURLSecret(cp.Sources.Web.SearxngURL)
	}
	return &cp
}

func maskSecret(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return "******** (set)"
}

func maskURLSecret(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "REDACTED"
	}
	if u.User != nil {
		u.User = url.User("REDACTED")
	}
	if u.RawQuery != "" || u.ForceQuery {
		u.RawQuery = "REDACTED"
		u.ForceQuery = false
	}
	u.Fragment = ""
	return u.String()
}

// GetValue resolves a dotted key in the effective configuration and returns
// its display value (secrets masked) and whether the key exists.
func GetValue(c *Config, dotted string) (string, bool) {
	v := reflect.ValueOf(Masked(c))
	for _, part := range strings.Split(dotted, ".") {
		for v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return "", false
		}
		found := false
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			tag := strings.Split(t.Field(i).Tag.Get("yaml"), ",")[0]
			if tag == part {
				v = v.Field(i)
				found = true
				break
			}
		}
		if !found {
			return "", false
		}
	}
	for v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if d, ok := v.Interface().(Duration); ok {
		return d.String(), true
	}
	switch v.Kind() {
	case reflect.String:
		return v.String(), true
	case reflect.Bool:
		return strconv.FormatBool(v.Bool()), true
	case reflect.Int, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10), true
	default:
		return "", false
	}
}

// RedactError removes configured secret values from an error string.
func (c *Config) RedactError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	for _, secret := range []string{c.APIKeys.GitHub, c.APIKeys.HIBP, c.APIKeys.Brave, c.APIKeys.Serper} {
		if len(secret) >= 6 {
			msg = strings.ReplaceAll(msg, secret, "REDACTED")
		}
	}
	return msg
}
