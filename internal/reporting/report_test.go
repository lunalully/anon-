package reporting

import (
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lunalully/anon-/pkg/models"
)

func reportFixture() *models.Investigation {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	return &models.Investigation{
		SchemaVersion: models.SchemaVersion, ID: "inv_20261230t120000_abc123", ANONVersion: "1.0.1",
		Kind: "user", Query: `luna<script>alert(1)</script>`, StartedAt: now, CompletedAt: now.Add(2 * time.Second), DurationMS: 2000,
		Targets: []models.Target{{Type: models.TargetUsername, Value: "luna", Origin: models.OriginPrimary, Parent: "luna"}},
		Evidence: []models.Evidence{
			{
				ID: "ev_github", Module: "github", Source: "github", Kind: "profile", Label: "GitHub",
				Value: "luna", URL: "https://github.com/luna", CollectedAt: now, HTTPStatus: 200,
				Snippet: "bio <script>evil()</script>", Confidence: models.ConfidenceHigh,
				Reasons: []string{"REST API returned an account"}, Notes: "API verified",
				Attributes: models.EvidenceAttributes{Username: "luna"},
			},
			{
				ID: "ev_github_dup", Module: "username", Source: "github-mirror", Kind: "profile", Label: "GitHub mirror",
				Value: "luna", URL: "https://github.com/luna/", CollectedAt: now, Confidence: models.ConfidenceLow,
			},
			{
				ID: "ev_reddit", Module: "username", Source: "reddit", Kind: "profile", Label: "Reddit",
				Value: "luna", URL: "https://www.reddit.com/user/luna", CollectedAt: now, Confidence: models.ConfidenceMedium,
			},
			{
				ID: "ev_repo", Module: "github", Source: "github", Kind: "repository", Label: "GitHub repository",
				Value: "luna/private-tools", URL: "https://github.com/luna/private-tools", CollectedAt: now, Confidence: models.ConfidenceHigh,
			},
			{
				ID: "ev_dns", Module: "email", Source: "dns", Kind: "dns", Label: "MX records",
				Value: "10 mx.example.com", CollectedAt: now, Confidence: models.ConfidenceHigh,
			},
			{
				ID: "ev_wiki", Module: "person", Source: "wikipedia", Kind: "mention", Label: "Wikipedia article",
				Value: "Luna (singer)", URL: "https://en.wikipedia.org/wiki/Luna_(singer)", CollectedAt: now, Confidence: models.ConfidenceMedium,
			},
			{
				ID: "ev_hn", Module: "web", Source: "hackernews", Kind: "mention", Label: "Hacker News mention",
				Value: "Story <b>title</b>", URL: "https://news.ycombinator.com/item?id=1", CollectedAt: now, Confidence: models.ConfidenceLow,
			},
			{
				ID: "ev_bad_url", Module: "web", Source: "searxng", Kind: "mention", Label: "SearXNG result",
				Value: "Unsafe", URL: "javascript:alert(1)", CollectedAt: now, Confidence: models.ConfidenceLow,
			},
			{
				ID: "ev_commit", Module: "email", Source: "github", Kind: "commit", Label: "GitHub public commit",
				Value: "alice/repo@1234567", URL: "https://github.com/alice/repo/commit/1234567", CollectedAt: now, Confidence: models.ConfidenceHigh,
			},
			{
				ID: "ev_breach", Module: "email", Source: "hibp", Kind: "breach", Label: "Have I Been Pwned breach",
				Value: "Adobe", URL: "https://haveibeenpwned.com/PwnedWebsites#Adobe", CollectedAt: now, Confidence: models.ConfidenceHigh,
			},
		},
		Relationships: []models.Relationship{
			{
				ID: "rel_1", From: models.Entity{Type: "target", Value: "username:luna", Label: "Target"},
				To:   models.Entity{Type: "profile", Value: "https://github.com/luna", Label: "GitHub (@luna)"},
				Kind: "username_match", Status: models.RelationPotential, Confidence: models.ConfidenceMedium, Score: 55,
				Factors:     []models.Factor{{Code: "username_exact", Description: "Profile handle equals searched username", Weight: 40}},
				EvidenceIDs: []string{"ev_github"}, Limitations: []string{"Shared usernames are common."},
			},
		},
		ModuleRuns: []models.ModuleRun{{Module: "github", Target: models.Target{Type: models.TargetUsername, Value: "luna"}, Status: "completed", StartedAt: now, FinishedAt: now.Add(2 * time.Second), DurationMS: 2000, SourcesChecked: 3, Results: 1, Notes: []string{"ok"}}},
		Summary:    models.Summary{Evidence: 10, UniqueProfiles: 2, SourcesChecked: 3, ModulesRun: 1, Relationships: 1, Potential: 1},
	}
}

func TestSimpleFindingsListDedupeAndFiltering(t *testing.T) {
	findings := SimpleFindings(reportFixture())
	wantNames := []string{
		"GitHub",
		"GitHub public commit: alice/repo@1234567",
		"Hacker News mention: Story <b>title</b>",
		"Have I Been Pwned breach: Adobe",
		"Reddit",
		"Wikipedia article: Luna (singer)",
	}
	if len(findings) != len(wantNames) {
		t.Fatalf("findings = %d, want %d: %+v", len(findings), len(wantNames), findings)
	}
	for i, want := range wantNames {
		if findings[i].Name != want {
			t.Errorf("findings[%d].Name = %q, want %q", i, findings[i].Name, want)
		}
	}
	// Repository, DNS and unsafe URL evidence must not appear; duplicate URL kept once.
	if findings[0].Name != "GitHub" || findings[0].Link != "https://github.com/luna" {
		t.Errorf("dedupe/sort first finding = %+v", findings[0])
	}
	joined := ""
	for _, f := range findings {
		joined += f.Name + " " + f.Link + "\n"
	}
	for _, forbidden := range []string{"private-tools", "MX records", "javascript:", "GitHub mirror"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("simple findings should not contain %q:\n%s", forbidden, joined)
		}
	}
	if got := SimpleFindings(nil); got == nil || len(got) != 0 {
		t.Errorf("SimpleFindings(nil) = %#v, want empty non-nil slice", got)
	}
}

func TestRenderSimpleHTML(t *testing.T) {
	out, err := RenderHTML(reportFixture())
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	for _, want := range []string{
		"<!DOCTYPE html>", "<title>ANON — luna&lt;script&gt;alert(1)&lt;/script&gt;</title>",
		`<a href="https://github.com/luna" target="_blank" rel="noopener noreferrer nofollow">https://github.com/luna</a>`,
		`<span class="name">GitHub</span>`, "Wikipedia article: Luna (singer)", "Have I Been Pwned breach: Adobe",
		"Hacker News mention: Story &lt;b&gt;title&lt;/b&gt;", "2026-12-30 12:00 UTC",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML report missing %q", want)
		}
	}
	for _, forbidden := range []string{"<script", "javascript:alert", "private-tools", "GitHub mirror", "MX records", "username_exact", "Shared usernames", "correlation", "MODULE EXECUTION", "API verified"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("simple HTML report should not contain %q", forbidden)
		}
	}
	if strings.Count(html, `<li>`) != 6 {
		t.Errorf("HTML list items = %d, want 6", strings.Count(html, `<li>`))
	}
	if strings.Contains(html, "ZgotmplZ") {
		t.Error("HTML contains ZgotmplZ")
	}
	// Empty investigation renders the friendly empty state.
	emptyOut, err := RenderHTML(&models.Investigation{Query: "nada"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(emptyOut), "Nenhum resultado com link.") || strings.Contains(string(emptyOut), "<li>") {
		t.Errorf("empty HTML report unexpected:\n%s", emptyOut)
	}
	if _, err := RenderHTML(nil); err == nil {
		t.Error("RenderHTML(nil) should fail")
	}
}

func TestRenderSimpleText(t *testing.T) {
	txt := string(RenderText(reportFixture()))
	lines := strings.Split(strings.TrimRight(txt, "\n"), "\n")
	if len(lines) != 3+6 {
		t.Fatalf("text lines = %d, want 9:\n%s", len(lines), txt)
	}
	wantFirst := []string{
		"ANON // luna<script>alert(1)</script>",
		"2026-12-30 12:00 UTC",
		"",
		"GitHub — https://github.com/luna",
		"GitHub public commit: alice/repo@1234567 — https://github.com/alice/repo/commit/1234567",
		"Hacker News mention: Story <b>title</b> — https://news.ycombinator.com/item?id=1",
		"Have I Been Pwned breach: Adobe — https://haveibeenpwned.com/PwnedWebsites#Adobe",
		"Reddit — https://www.reddit.com/user/luna",
		"Wikipedia article: Luna (singer) — https://en.wikipedia.org/wiki/Luna_(singer)",
	}
	for i, want := range wantFirst {
		if lines[i] != want {
			t.Errorf("text line %d = %q, want %q", i, lines[i], want)
		}
	}
	for _, forbidden := range []string{"correlation", "factor", "MODULE EXECUTION", "private-tools", "MX records", "API verified"} {
		if strings.Contains(txt, forbidden) {
			t.Errorf("text report should not contain %q", forbidden)
		}
	}
	if got := string(RenderText(&models.Investigation{Query: "nada"})); !strings.Contains(got, "Nenhum resultado com link.") {
		t.Errorf("empty text report = %q", got)
	}
}

func TestRenderSimpleCSV(t *testing.T) {
	data, err := RenderCSV(reportFixture())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1+6 {
		t.Fatalf("CSV rows = %d, want 7", len(rows))
	}
	for i, row := range rows {
		if len(row) != 2 {
			t.Errorf("CSV row %d has %d columns, want 2", i, len(row))
		}
	}
	if rows[0][0] != "name" || rows[0][1] != "link" || rows[1][0] != "GitHub" || rows[1][1] != "https://github.com/luna" {
		t.Errorf("CSV header/first row = %v / %v", rows[0], rows[1])
	}
	empty, err := RenderCSV(&models.Investigation{Query: "nada"})
	if err != nil || strings.TrimSpace(string(empty)) != "name,link" {
		t.Errorf("empty CSV = %q, err=%v", empty, err)
	}
}

func TestRenderSimpleJSONAndPortableExport(t *testing.T) {
	inv := reportFixture()
	data, err := RenderJSON(inv)
	if err != nil {
		t.Fatal(err)
	}
	var report SimpleReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.Target != inv.Query || len(report.Results) != 6 || report.Results[0].Name != "GitHub" || report.Results[0].Link != "https://github.com/luna" {
		t.Errorf("simple JSON = %+v", report)
	}
	for _, forbidden := range []string{`"evidence"`, `"relationships"`, `"attributes"`, `"score"`, `"factors"`} {
		if strings.Contains(string(data), forbidden) {
			t.Errorf("simple JSON should not contain %s:\n%s", forbidden, data)
		}
	}
	emptyJSON, _ := RenderJSON(&models.Investigation{Query: "nada"})
	if !strings.Contains(string(emptyJSON), `"results": []`) {
		t.Errorf("empty simple JSON should have empty array, got %s", emptyJSON)
	}

	// The portable export keeps the full model for analyze/automation.
	portable, err := RenderPortableJSON(inv)
	if err != nil {
		t.Fatal(err)
	}
	var decoded models.Investigation
	if err := json.Unmarshal(portable, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != inv.ID || len(decoded.Evidence) != len(inv.Evidence) || len(decoded.Relationships) != 1 {
		t.Errorf("portable export roundtrip mismatch: %+v", decoded)
	}
	dir := t.TempDir()
	exportPath, err := ExportJSON(dir, inv)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exportPath) != "inv_20261230t120000_abc123.json" {
		t.Errorf("export filename = %s", exportPath)
	}
	loaded, err := LoadInvestigationFile(exportPath)
	if err != nil || loaded.ID != inv.ID || len(loaded.Evidence) != len(inv.Evidence) {
		t.Errorf("LoadInvestigationFile = %+v, err=%v", loaded, err)
	}
	// A simple report JSON is not a portable investigation file.
	simplePath := filepath.Join(dir, "simple.json")
	if err := os.WriteFile(simplePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadInvestigationFile(simplePath); err == nil {
		t.Error("LoadInvestigationFile should reject simple report JSON")
	}
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"id":"x","schema_version":"2.0"}`), 0o600)
	if _, err := LoadInvestigationFile(bad); err == nil {
		t.Error("expected schema rejection")
	}
	_ = os.WriteFile(bad, []byte(`not json`), 0o600)
	if _, err := LoadInvestigationFile(bad); err == nil {
		t.Error("expected invalid JSON rejection")
	}
}

func TestParseFormats(t *testing.T) {
	cases := map[string][]string{
		"":               {"html", "json", "txt", "csv"},
		"all":            {"html", "json", "txt", "csv"},
		"json,html":      {"html", "json"},
		"text,csv,json":  {"json", "txt", "csv"},
		"HTML,html,json": {"html", "json"},
	}
	for in, want := range cases {
		got, err := ParseFormats(in)
		if err != nil {
			t.Errorf("ParseFormats(%q) error: %v", in, err)
			continue
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("ParseFormats(%q) = %v, want %v", in, got, want)
		}
	}
	for _, bad := range []string{"pdf", "html,exe", ","} {
		if _, err := ParseFormats(bad); err == nil {
			t.Errorf("ParseFormats(%q) should fail", bad)
		}
	}
}

func TestWriteReportFilesSimpleAndPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "reports")
	inv := reportFixture()
	formats, _ := ParseFormats("all")
	paths, err := WriteReportFiles(inv, dir, formats)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 4 {
		t.Fatalf("paths = %d", len(paths))
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing report %s: %v", p, err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %o, want 600", p, st.Mode().Perm())
		}
		if !strings.HasPrefix(filepath.Base(p), "inv_20261230t120000_abc123.") {
			t.Errorf("unexpected report filename %s", p)
		}
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("reports dir mode = %o, want 700", st.Mode().Perm())
	}
	// Report JSON is the simple report, not the full portable investigation.
	raw, _ := os.ReadFile(filepath.Join(dir, "inv_20261230t120000_abc123.json"))
	var rep SimpleReport
	if err := json.Unmarshal(raw, &rep); err != nil || len(rep.Results) != 6 {
		t.Errorf("report JSON is not simple report: %s (%v)", raw, err)
	}
	if strings.Contains(string(raw), `"relationships"`) {
		t.Error("report JSON should not contain relationships")
	}
}
