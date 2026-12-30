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
		SchemaVersion: models.SchemaVersion, ID: "inv_20261230t120000_abc123", ANONVersion: "1.0.0",
		Kind: "user", Query: `luna<script>alert(1)</script>`, StartedAt: now, CompletedAt: now.Add(2 * time.Second), DurationMS: 2000,
		Targets: []models.Target{{Type: models.TargetUsername, Value: "luna", Origin: models.OriginPrimary, Parent: "luna"}},
		Evidence: []models.Evidence{
			{
				ID: "ev_1", Module: "github", Source: "github", Kind: "profile", Label: "GitHub [profile] <b>",
				Value: "luna", URL: "https://github.com/luna", CollectedAt: now, HTTPStatus: 200,
				Snippet: "bio <script>evil()</script>", Confidence: models.ConfidenceHigh,
				Reasons: []string{"REST API returned an account"}, Notes: "API verified; <unsafe>", Attributes: models.EvidenceAttributes{Username: "luna"},
			},
			{
				ID: "ev_2", Module: "web", Source: "searxng", Kind: "mention", Label: "SearXNG result", Value: "Unsafe URL",
				URL: "javascript:alert(1)", CollectedAt: now, Confidence: models.ConfidenceLow, Reasons: []string{"bad scheme"},
			},
			{
				ID: "ev_3", Module: "person", Source: "wikipedia", Kind: "mention", Label: "Wikipedia article", Value: "Luna",
				URL: "https://en.wikipedia.org/wiki/Luna", CollectedAt: now, Confidence: models.ConfidenceMedium,
			},
		},
		Relationships: []models.Relationship{
			{
				ID: "rel_1", From: models.Entity{Type: "target", Value: "username:luna", Label: "Target"},
				To:   models.Entity{Type: "profile", Value: "https://github.com/luna", Label: "GitHub (@luna)"},
				Kind: "username_match", Status: models.RelationPotential, Confidence: models.ConfidenceMedium, Score: 55,
				Factors:     []models.Factor{{Code: "username_exact", Description: "Profile handle equals searched username", Weight: 40}, {Code: "api_verified_source", Description: "Structured API", Weight: 15}},
				EvidenceIDs: []string{"ev_1"}, Limitations: []string{"Shared usernames are common."},
			},
			{
				ID: "rel_2", From: models.Entity{Type: "target", Value: "email:user@example.com", Label: "Target (email)"},
				To:   models.Entity{Type: "profile", Value: "https://gravatar.com/x", Label: "Gravatar"},
				Kind: "email_match", Status: models.RelationVerified, Confidence: models.ConfidenceHigh, Score: 85,
				Factors:     []models.Factor{{Code: "gravatar_hash_resolved", Description: "Gravatar hash", Weight: 70}, {Code: "api_verified_source", Description: "Structured API", Weight: 15}},
				EvidenceIDs: []string{"ev_1"}, Limitations: []string{"Self-declared profile."},
			},
		},
		ModuleRuns: []models.ModuleRun{{Module: "github", Target: models.Target{Type: models.TargetUsername, Value: "luna"}, Status: "completed", StartedAt: now, FinishedAt: now.Add(2 * time.Second), DurationMS: 2000, SourcesChecked: 3, Results: 1, Notes: []string{"ok"}}},
		Summary:    models.Summary{Evidence: 3, UniqueProfiles: 1, SourcesChecked: 3, ModulesRun: 1, Relationships: 2, Verified: 1, Potential: 1},
	}
}

func TestRenderHTMLSelfContainedAndEscaped(t *testing.T) {
	inv := reportFixture()
	out, err := RenderHTML(inv)
	if err != nil {
		t.Fatal(err)
	}
	html := string(out)
	for _, want := range []string{"<!DOCTYPE html>", "ANON", "INTELLIGENCE REPORT", "GitHub Intelligence", "Web &amp; Digital Footprint", "Identity correlation", "VERIFIED", "POTENTIAL", "username_exact", "Shared usernames are common.", "luna&lt;script&gt;alert(1)&lt;/script&gt;"} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML missing %q", want)
		}
	}
	for _, forbidden := range []string{"<script>alert(1)</script>", "<script>evil()</script>", `href="javascript:alert(1)"`, "ZgotmplZ"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("HTML contains unsafe/unescaped content %q", forbidden)
		}
	}
	if strings.Contains(html, "<script") {
		t.Error("report must not include script tags")
	}
	if !strings.Contains(html, `href="https://github.com/luna"`) {
		t.Error("safe http(s) links should be rendered as anchors")
	}
	if !strings.Contains(html, "rel=\"noopener noreferrer nofollow\"") {
		t.Error("external links should use rel protection")
	}
	// Styles must be inline; no external stylesheet/script dependencies.
	for _, forbidden := range []string{"<link ", "<script src", "http://cdn", "https://cdn"} {
		if strings.Contains(html, forbidden) {
			t.Errorf("HTML should be self-contained, found %q", forbidden)
		}
	}
}

func TestRenderJSONAndLoad(t *testing.T) {
	inv := reportFixture()
	data, err := RenderJSON(inv)
	if err != nil {
		t.Fatal(err)
	}
	var decoded models.Investigation
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ID != inv.ID || len(decoded.Evidence) != 3 || len(decoded.Relationships) != 2 {
		t.Errorf("roundtrip mismatch: %+v", decoded)
	}
	path := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadInvestigationFile(path)
	if err != nil || loaded.ID != inv.ID || loaded.SchemaVersion != models.SchemaVersion {
		t.Fatalf("LoadInvestigationFile: %+v %v", loaded, err)
	}
	// Unsupported schema and missing ID are rejected.
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"id":"x","schema_version":"2.0"}`), 0o600)
	if _, err := LoadInvestigationFile(bad); err == nil {
		t.Error("expected schema rejection")
	}
	_ = os.WriteFile(bad, []byte(`{"schema_version":"1.0"}`), 0o600)
	if _, err := LoadInvestigationFile(bad); err == nil {
		t.Error("expected missing-id rejection")
	}
	_ = os.WriteFile(bad, []byte(`not json`), 0o600)
	if _, err := LoadInvestigationFile(bad); err == nil {
		t.Error("expected invalid JSON rejection")
	}
}

func TestRenderTextAndCSV(t *testing.T) {
	inv := reportFixture()
	txt := string(RenderText(inv))
	for _, want := range []string{"ANON // INTELLIGENCE REPORT", "Target        : luna<script>alert(1)</script>", "Evidence: 3", "Relationships: 2 (verified: 1, potential: 1, unverified: 0)", "IDENTITY CORRELATION", "+40  Profile handle equals searched username", "MODULE EXECUTION", "Public-source OSINT only"} {
		if !strings.Contains(txt, want) {
			t.Errorf("text report missing %q", want)
		}
	}
	csvBytes, err := RenderCSV(inv)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(string(csvBytes))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1+3+2 {
		t.Fatalf("CSV rows = %d, want 6", len(rows))
	}
	for i, row := range rows {
		if len(row) != 14 {
			t.Errorf("CSV row %d has %d columns, want 14", i, len(row))
		}
	}
	if rows[0][0] != "record_type" || rows[1][0] != "evidence" || rows[4][0] != "relationship" {
		t.Errorf("CSV record types wrong: %v %v %v", rows[0][0], rows[1][0], rows[4][0])
	}
	if rows[1][1] != "ev_1" || rows[1][2] != "github" || rows[1][8] != "HIGH" {
		t.Errorf("first evidence row = %v", rows[1])
	}
	if !strings.Contains(rows[4][13], "username_exact(+40)") || !strings.Contains(rows[4][13], "limitations:") {
		t.Errorf("relationship details missing factors/limits: %q", rows[4][13])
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

func TestWriteReportFilesAndExportJSON(t *testing.T) {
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
	resultsDir := filepath.Join(t.TempDir(), "results")
	exportPath, err := ExportJSON(resultsDir, inv)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exportPath) != "inv_20261230t120000_abc123.json" {
		t.Errorf("export path = %s", exportPath)
	}
	loaded, err := LoadInvestigationFile(exportPath)
	if err != nil || loaded.ID != inv.ID {
		t.Errorf("loaded export = %+v, %v", loaded, err)
	}
}
