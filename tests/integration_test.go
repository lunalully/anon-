// Package tests contains black-box integration tests that build the real
// `anon` binary and exercise CLI, persistence, analysis and reporting without
// external network access.
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunalully/anon-/internal/analyzer"
	"github.com/lunalully/anon-/internal/database"
	"github.com/lunalully/anon-/internal/reporting"
	"github.com/lunalully/anon-/pkg/models"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(wd)
}

func buildAnon(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "anon")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/anon")
	cmd.Dir = repoRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	return bin
}

func baseEnv(t *testing.T) []string {
	t.Helper()
	drop := map[string]bool{
		"ANON_CONFIG": true, "ANON_GITHUB_TOKEN": true, "GITHUB_TOKEN": true, "GH_TOKEN": true,
		"ANON_HIBP_API_KEY": true, "HIBP_API_KEY": true, "ANON_BRAVE_API_KEY": true, "BRAVE_API_KEY": true,
		"ANON_SERPER_API_KEY": true, "SERPER_API_KEY": true, "ANON_SEARXNG_URL": true,
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			env = append(env, kv)
		}
	}
	return append(env, "NO_COLOR=1")
}

type cmdResult struct {
	stdout string
	stderr string
	code   int
}

func runAnon(t *testing.T, bin string, env []string, stdin string, args ...string) cmdResult {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = env
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run anon %v: %v", args, err)
		}
	}
	return cmdResult{stdout: out.String(), stderr: errb.String(), code: code}
}

func mustOK(t *testing.T, r cmdResult, ctx string) {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("%s failed (exit %d)\nstdout:\n%s\nstderr:\n%s", ctx, r.code, r.stdout, r.stderr)
	}
}

func setupConfig(t *testing.T, bin string) (cfg string, env []string) {
	t.Helper()
	dir := t.TempDir()
	cfg = filepath.Join(dir, "config.yaml")
	env = baseEnv(t)
	mustOK(t, runAnon(t, bin, env, "", "config", "init", "--config", cfg), "config init")
	for k, v := range map[string]string{
		"storage.database":    filepath.Join(dir, "anon.db"),
		"storage.results_dir": filepath.Join(dir, "results"),
		"reports_dir":         filepath.Join(dir, "reports"),
		"language":            "en",
		"cache.enabled":       "false",
	} {
		mustOK(t, runAnon(t, bin, env, "", "config", "set", k, v, "--config", cfg), "config set "+k)
	}
	return cfg, env
}

func TestCLIConfigModulesAndHelp(t *testing.T) {
	bin := buildAnon(t)
	env := baseEnv(t)

	r := runAnon(t, bin, env, "", "version")
	mustOK(t, r, "version")
	if !strings.Contains(r.stdout, "anon 1.0.5") {
		t.Errorf("version output = %q", r.stdout)
	}
	r = runAnon(t, bin, env, "", "--help")
	mustOK(t, r, "help")
	for _, want := range []string{"user", "person", "email", "analyze", "report", "config", "modules", "update"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("help missing %q", want)
		}
	}

	cfg, env := setupConfig(t, bin)
	if st, err := os.Stat(cfg); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %v, err=%v", st.Mode().Perm(), err)
	}
	r = runAnon(t, bin, env, "", "config", "get", "workers", "--config", cfg)
	mustOK(t, r, "config get workers")
	if strings.TrimSpace(r.stdout) != "8" {
		t.Errorf("workers = %q", r.stdout)
	}
	r = runAnon(t, bin, env, "", "config", "set", "workers", "6", "--config", cfg)
	mustOK(t, r, "config set workers")
	r = runAnon(t, bin, env, "", "config", "show", "--config", cfg)
	mustOK(t, r, "config show")
	if !strings.Contains(r.stdout, "workers: 6") || strings.Contains(r.stdout, "language: en") == false {
		t.Errorf("config show unexpected:\n%s", r.stdout)
	}
	// Secrets from the environment are used but never printed or persisted.
	secretEnv := append(append([]string{}, env...), "GITHUB_TOKEN=ghp_integration_secret_123")
	r = runAnon(t, bin, secretEnv, "", "config", "show", "--config", cfg)
	mustOK(t, r, "config show with env secret")
	if strings.Contains(r.stdout, "ghp_integration_secret_123") || !strings.Contains(r.stdout, "******** (set)") {
		t.Errorf("env secret leaked or not masked:\n%s", r.stdout)
	}
	rawCfg, _ := os.ReadFile(cfg)
	if strings.Contains(string(rawCfg), "ghp_integration_secret_123") {
		t.Error("environment secret persisted to config file")
	}
	r = runAnon(t, bin, secretEnv, "", "config", "get", "api_keys.github", "--config", cfg)
	mustOK(t, r, "config get secret")
	if strings.Contains(r.stdout, "ghp_integration_secret_123") {
		t.Errorf("config get leaked secret: %q", r.stdout)
	}

	r = runAnon(t, bin, env, "", "modules", "--json", "--config", cfg)
	mustOK(t, r, "modules --json")
	var mods struct {
		Modules []models.ModuleInfo `json:"modules"`
		Count   int                 `json:"count"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &mods); err != nil {
		t.Fatalf("modules JSON invalid: %v\n%s", err, r.stdout)
	}
	if mods.Count != 7 || len(mods.Modules) != 7 {
		t.Fatalf("modules count = %d/%d", mods.Count, len(mods.Modules))
	}
	ids := map[string]bool{}
	for _, m := range mods.Modules {
		ids[m.ID] = m.Enabled
	}
	for _, id := range []string{"username", "person", "email", "social", "github", "web", "correlation"} {
		if !ids[id] {
			t.Errorf("module %s not enabled by default", id)
		}
	}
	r = runAnon(t, bin, env, "", "modules", "disable", "web", "--config", cfg)
	mustOK(t, r, "modules disable web")
	r = runAnon(t, bin, env, "", "modules", "list", "--json", "--config", cfg)
	mustOK(t, r, "modules list --json")
	_ = json.Unmarshal([]byte(r.stdout), &mods)
	for _, m := range mods.Modules {
		if m.ID == "web" && m.Enabled {
			t.Error("web module should be disabled")
		}
	}
	r = runAnon(t, bin, env, "", "modules", "disable", "correlation", "--config", cfg)
	if r.code == 0 || !strings.Contains(r.stderr, "cannot be disabled") {
		t.Errorf("disabling correlation should fail: code=%d stderr=%q", r.code, r.stderr)
	}
	r = runAnon(t, bin, env, "", "modules", "enable", "web", "--config", cfg)
	mustOK(t, r, "modules enable web")
	r = runAnon(t, bin, env, "", "modules", "enable", "doesnotexist", "--config", cfg)
	if r.code == 0 || !strings.Contains(r.stderr, "unknown module") {
		t.Errorf("unknown module should fail: %+v", r)
	}
}

func fixtureEvidence(module, source, kind, value, url string, conf models.Confidence) models.Evidence {
	return models.Evidence{
		Module: module, Source: source, Kind: kind, Label: strings.ToUpper(source) + " result",
		Value: value, URL: url, Confidence: conf, Reasons: []string{"fixture evidence"},
	}
}

func fixtureInv(id, kind, query string, completed time.Time, evs ...models.Evidence) *models.Investigation {
	inv := &models.Investigation{
		SchemaVersion: models.SchemaVersion, ID: id, ANONVersion: "1.0.0", Kind: kind, Query: query,
		Targets:   []models.Target{{Type: models.TargetUsername, Value: query, Origin: models.OriginPrimary, Parent: query}},
		StartedAt: completed.Add(-time.Second), CompletedAt: completed, DurationMS: 1000,
		Evidence: evs, ModuleRuns: []models.ModuleRun{{Module: "web", Target: models.Target{Type: models.TargetUsername, Value: query}, Status: "completed", StartedAt: completed.Add(-time.Second), FinishedAt: completed, DurationMS: 1000, SourcesChecked: 1, Results: len(evs)}},
	}
	analyzer.Annotate(inv)
	return inv
}

func TestCLIReportAnalyzeAndInteractive(t *testing.T) {
	bin := buildAnon(t)
	cfg, env := setupConfig(t, bin)
	dir := filepath.Dir(cfg)
	dbPath := filepath.Join(dir, "anon.db")
	resultsDir := filepath.Join(dir, "results")
	reportsDir := filepath.Join(dir, "reports")

	db, err := database.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	oldInv := fixtureInv("inv_old_fixture", "user", "luna", t0,
		fixtureEvidence("web", "duckduckgo", "mention", "Old A", "https://old-a.example/page", models.ConfidenceLow),
		fixtureEvidence("web", "hackernews", "mention", "Shared B", "https://shared-b.example/page", models.ConfidenceLow),
	)
	newInv := fixtureInv("inv_new_fixture", "user", "luna", t0.Add(time.Hour),
		fixtureEvidence("web", "hackernews", "mention", "Shared B", "https://shared-b.example/page", models.ConfidenceLow),
		fixtureEvidence("web", "duckduckgo", "mention", "New C", "https://new-c.example/page", models.ConfidenceLow),
	)
	ctx := context.Background()
	if err := db.SaveInvestigation(ctx, oldInv); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveInvestigation(ctx, newInv); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if _, err := reporting.ExportJSON(resultsDir, oldInv); err != nil {
		t.Fatal(err)
	}
	if _, err := reporting.ExportJSON(resultsDir, newInv); err != nil {
		t.Fatal(err)
	}

	// Report generation from SQLite by target, all formats, JSON stdout.
	r := runAnon(t, bin, env, "", "report", "luna", "--format", "all", "--json", "--config", cfg)
	mustOK(t, r, "report luna")
	var rep struct {
		InvestigationID string   `json:"investigation_id"`
		Query           string   `json:"query"`
		Files           []string `json:"files"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &rep); err != nil {
		t.Fatalf("report JSON invalid: %v\n%s", err, r.stdout)
	}
	if rep.InvestigationID != "inv_new_fixture" || rep.Query != "luna" || len(rep.Files) != 4 {
		t.Fatalf("report result = %+v", rep)
	}
	for _, f := range rep.Files {
		if filepath.Dir(f) != reportsDir {
			t.Errorf("report file %s not in configured reports dir %s", f, reportsDir)
		}
		st, err := os.Stat(f)
		if err != nil || st.Size() == 0 {
			t.Errorf("report file missing/empty: %s (%v)", f, err)
		}
	}
	htmlBytes, _ := os.ReadFile(filepath.Join(reportsDir, "inv_new_fixture.html"))
	if !strings.Contains(string(htmlBytes), "New C") || !strings.Contains(string(htmlBytes), "ANON") {
		t.Error("HTML report missing evidence/ANON header")
	}
	// Human report output.
	r = runAnon(t, bin, env, "", "report", "inv_old_fixture", "--format", "html,txt", "--out", filepath.Join(dir, "other-reports"), "--config", cfg)
	mustOK(t, r, "report old id")
	if !strings.Contains(r.stdout, "REPORTS GENERATED") || !strings.Contains(r.stdout, "HTML") || !strings.Contains(r.stdout, "TXT") {
		t.Errorf("human report output unexpected:\n%s", r.stdout)
	}

	// Default report generation (no --format) produces only the simple TXT file.
	defaultOut := filepath.Join(dir, "default-report")
	r = runAnon(t, bin, env, "", "report", "inv_new_fixture", "--out", defaultOut, "--json", "--config", cfg)
	mustOK(t, r, "report default txt")
	var defRep struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &defRep); err != nil {
		t.Fatalf("default report JSON invalid: %v\n%s", err, r.stdout)
	}
	if len(defRep.Files) != 1 || filepath.Ext(defRep.Files[0]) != ".txt" {
		t.Fatalf("default report should generate only .txt, got %v", defRep.Files)
	}
	txtBytes, err := os.ReadFile(defRep.Files[0])
	if err != nil {
		t.Fatal(err)
	}
	txt := string(txtBytes)
	if !strings.Contains(txt, "ANON // luna") || !strings.Contains(txt, "DUCKDUCKGO result: New C — https://new-c.example/page") || !strings.Contains(txt, "HACKERNEWS result: Shared B — https://shared-b.example/page") {
		t.Errorf("default TXT report content unexpected:\n%s", txt)
	}
	for _, forbidden := range []string{"correlation", "factors", "relationships", "MODULE EXECUTION"} {
		if strings.Contains(txt, forbidden) {
			t.Errorf("default TXT report should be a simple list, found %q", forbidden)
		}
	}

	// A truncated unique investigation ID (missing final characters) resolves.
	prefixOut := filepath.Join(dir, "prefix-report")
	r = runAnon(t, bin, env, "", "report", "inv_new_fixtur", "--out", prefixOut, "--json", "--config", cfg)
	mustOK(t, r, "report with unique ID prefix")
	defRep.Files = nil
	if err := json.Unmarshal([]byte(r.stdout), &defRep); err != nil {
		t.Fatalf("prefix report JSON invalid: %v\n%s", err, r.stdout)
	}
	if len(defRep.Files) != 1 || filepath.Base(defRep.Files[0]) != "inv_new_fixture.txt" {
		t.Errorf("truncated ID report files = %v, want inv_new_fixture.txt", defRep.Files)
	}
	// An ambiguous prefix is rejected with the matching IDs.
	r = runAnon(t, bin, env, "", "report", "inv_", "--out", prefixOut, "--config", cfg)
	if r.code == 0 || !strings.Contains(r.stderr, "ambiguous investigation ID prefix") || !strings.Contains(r.stderr, "inv_new_fixture") {
		t.Errorf("ambiguous ID prefix should fail clearly: code=%d stderr=%q", r.code, r.stderr)
	}

	// Analyze the exported directory: comparison identifies added C and removed A.
	r = runAnon(t, bin, env, "", "analyze", resultsDir, "--json", "--config", cfg)
	mustOK(t, r, "analyze dir --json")
	var ana struct {
		Mode           string                 `json:"mode"`
		Investigations []models.Investigation `json:"investigations"`
		Comparisons    []analyzer.DiffResult  `json:"comparisons"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &ana); err != nil {
		t.Fatalf("analyze JSON invalid: %v\n%s", err, r.stdout)
	}
	if ana.Mode != "directory" || len(ana.Investigations) != 2 || len(ana.Comparisons) != 1 {
		t.Fatalf("analyze JSON header = %+v", ana)
	}
	cmp := ana.Comparisons[0]
	if len(cmp.Evidence.Added) != 1 || cmp.Evidence.Added[0].Value != "New C" || len(cmp.Evidence.Removed) != 1 || cmp.Evidence.Removed[0].Value != "Old A" || cmp.Evidence.Common != 1 {
		t.Errorf("diff evidence = %+v", cmp.Evidence)
	}
	if cmp.OlderID != "inv_old_fixture" || cmp.NewerID != "inv_new_fixture" {
		t.Errorf("diff ids = %s -> %s", cmp.OlderID, cmp.NewerID)
	}

	// Human analyze output with comparison sections.
	r = runAnon(t, bin, env, "", "analyze", resultsDir, "--config", cfg)
	mustOK(t, r, "analyze dir")
	for _, want := range []string{"ANALYSIS", "COMPARISON", "NEW OBSERVATIONS", "New C", "REMOVED OBSERVATIONS", "Old A", "LATEST INVESTIGATION"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("analyze output missing %q:\n%s", want, r.stdout)
		}
	}
	// Analyze by DB ID with explicit --compare.
	r = runAnon(t, bin, env, "", "analyze", "inv_new_fixture", "--compare", "inv_old_fixture", "--json", "--config", cfg)
	mustOK(t, r, "analyze compare --json")
	ana = struct {
		Mode           string                 `json:"mode"`
		Investigations []models.Investigation `json:"investigations"`
		Comparisons    []analyzer.DiffResult  `json:"comparisons"`
	}{}
	if err := json.Unmarshal([]byte(r.stdout), &ana); err != nil {
		t.Fatalf("analyze compare JSON invalid: %v\n%s", err, r.stdout)
	}
	if len(ana.Investigations) != 2 || len(ana.Comparisons) != 1 || len(ana.Comparisons[0].Evidence.Added) != 1 {
		t.Errorf("analyze compare result = %+v", ana)
	}

	// Interactive menu: module manager nested loop, free-form command, exit.
	r = runAnon(t, bin, env, "9\nback\nmodules\n0\n", "--config", cfg, "--no-color")
	mustOK(t, r, "interactive session")
	for _, want := range []string{"A N O N", "ANON > DIGITAL INTELLIGENCE", "[1]  Username Search", "MODULE MANAGER", "MODULE MANAGER", "Session closed"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("interactive output missing %q:\n%s", want, r.stdout)
		}
	}
}

func TestCLIValidationErrors(t *testing.T) {
	bin := buildAnon(t)
	cfg, env := setupConfig(t, bin)
	cases := []struct {
		args       []string
		wantStderr string
	}{
		{[]string{"user", "bad name"}, "invalid username"},
		{[]string{"user", "luna", "--site", "definitely-not-a-site"}, "unknown site"},
		{[]string{"email", "not-an-email"}, "invalid email"},
		{[]string{"analyze", "does-not-exist"}, "matches"},
		{[]string{"report", "does-not-exist"}, "no stored investigation"},
		{[]string{"github", "luna", "--site", "github"}, "--site"},
		{[]string{"person", "Luna Example", "--also", "x"}, "--also"},
		{[]string{"config", "set", "workers", "0"}, "workers"},
		{[]string{"config", "set", "nope.key", "1"}, "field nope"},
	}
	for _, c := range cases {
		args := append(append([]string{}, c.args...), "--config", cfg)
		r := runAnon(t, bin, env, "", args...)
		if r.code == 0 {
			t.Errorf("args %v unexpectedly succeeded:\n%s", c.args, r.stdout)
			continue
		}
		if !strings.Contains(r.stderr, c.wantStderr) {
			t.Errorf("args %v stderr = %q, want substring %q", c.args, r.stderr, c.wantStderr)
		}
		if strings.Contains(r.stderr, "panic") {
			t.Errorf("args %v caused a panic: %s", c.args, r.stderr)
		}
		if len(c.args) > 0 && (c.args[0] == "user" || c.args[0] == "email") && strings.Contains(r.stdout, "▄▀█") {
			t.Errorf("invalid request should be validated before the header: %v\n%s", c.args, r.stdout)
		}
	}
	// CLI JSON mode error goes to stderr and leaves stdout clean.
	r := runAnon(t, bin, env, "", "email", "not-an-email", "--json", "--config", cfg)
	if r.code == 0 || r.stdout != "" || !strings.Contains(r.stderr, "invalid email") {
		t.Errorf("json validation error: code=%d stdout=%q stderr=%q", r.code, r.stdout, r.stderr)
	}
}
