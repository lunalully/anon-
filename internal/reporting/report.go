// Package reporting renders simple, list-style reports (HTML, JSON, TXT, CSV)
// containing only where each finding was found and its link. The complete
// portable investigation export is written separately by ExportJSON for
// `anon analyze` and programmatic use.
package reporting

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Formats lists every supported report format.
var Formats = []string{"html", "json", "txt", "csv"}

var errNilInvestigation = errors.New("reporting: nil investigation")

// ParseFormats parses "html,json", "all" or an empty string (all formats).
func ParseFormats(raw string) ([]string, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" || raw == "all" {
		return append([]string(nil), Formats...), nil
	}
	allowed := map[string]bool{"html": true, "json": true, "txt": true, "csv": true}
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "text" {
			part = "txt"
		}
		if part == "" {
			continue
		}
		if !allowed[part] {
			return nil, fmt.Errorf("unknown report format %q (supported: html, json, txt, csv)", part)
		}
		seen[part] = true
	}
	if len(seen) == 0 {
		return nil, errors.New("no report formats selected")
	}
	ordered := make([]string, 0, len(seen))
	for _, f := range Formats {
		if seen[f] {
			ordered = append(ordered, f)
		}
	}
	return ordered, nil
}

// SimpleFinding is one line in a report: where the target was found and the
// original public link.
type SimpleFinding struct {
	Name string `json:"name"`
	Link string `json:"link"`
}

// SimpleReport is the JSON report shape.
type SimpleReport struct {
	Target  string          `json:"target"`
	Results []SimpleFinding `json:"results"`
}

// SimpleFindings extracts a clean, deduplicated list of "where found + link"
// entries from an investigation. It keeps profile, mention, commit and breach
// findings that have a valid http(s) link. Repository/activity/organization
// entries and DNS rows (which have no profile link) are intentionally omitted;
// the full data remains available in the portable results export.
func SimpleFindings(inv *models.Investigation) []SimpleFinding {
	out := make([]SimpleFinding, 0)
	if inv == nil {
		return out
	}
	seenLinks := map[string]struct{}{}
	for _, e := range inv.Evidence {
		if !simpleReportKind(e.Kind) {
			continue
		}
		raw := strings.TrimSpace(e.URL)
		if raw == "" {
			raw = strings.TrimSpace(e.Attributes.ProfileURL)
		}
		abs, ok := helpers.AbsoluteHTTPURL(raw)
		if !ok {
			continue
		}
		key := simpleLinkKey(abs)
		if _, dup := seenLinks[key]; dup {
			continue
		}
		seenLinks[key] = struct{}{}
		out = append(out, SimpleFinding{Name: simpleFindingName(e), Link: abs})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ni, nj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		return out[i].Link < out[j].Link
	})
	return out
}

func simpleReportKind(kind string) bool {
	switch kind {
	case "profile", "profile_candidate", "mention", "commit", "breach":
		return true
	}
	return false
}

func simpleFindingName(e models.Evidence) string {
	label := strings.TrimSpace(e.Label)
	if label == "" {
		label = strings.TrimSpace(e.Source)
	}
	if label == "" {
		label = "source"
	}
	value := helpers.Truncate(strings.TrimSpace(e.Value), 110)
	switch e.Kind {
	case "profile", "profile_candidate":
		return label
	default:
		if value != "" && !strings.EqualFold(value, label) {
			return label + ": " + value
		}
		return label
	}
}

func simpleLinkKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	u.Path = strings.TrimRight(u.Path, "/")
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func reportBaseName(inv *models.Investigation) string {
	id := helpers.SafeFileName(inv.ID)
	if id == "" || id == "anon" {
		id = helpers.ShortHash(inv.Query+"|"+inv.StartedAt.String(), 12)
	}
	return id
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".anon-report-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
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
	return os.Rename(name, path)
}

// ExportJSON writes the complete portable investigation JSON to dir/<id>.json
// and returns the path. This is the file consumed by "anon analyze <dir>" and
// intentionally contains the full evidence/correlation model.
func ExportJSON(dir string, inv *models.Investigation) (string, error) {
	if inv == nil {
		return "", errors.New("nil investigation")
	}
	data, err := RenderPortableJSON(inv)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, reportBaseName(inv)+".json")
	if err := writeAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// WriteReportFiles renders the requested simple report formats into dir.
func WriteReportFiles(inv *models.Investigation, dir string, formats []string) ([]string, error) {
	if inv == nil {
		return nil, errors.New("nil investigation")
	}
	var paths []string
	for _, f := range formats {
		var data []byte
		var err error
		switch f {
		case "html":
			data, err = RenderHTML(inv)
		case "json":
			data, err = RenderJSON(inv)
		case "txt":
			data = RenderText(inv)
		case "csv":
			data, err = RenderCSV(inv)
		default:
			err = fmt.Errorf("unsupported format %q", f)
		}
		if err != nil {
			return paths, err
		}
		path := filepath.Join(dir, reportBaseName(inv)+"."+f)
		if err := writeAtomic(path, data, 0o600); err != nil {
			return paths, err
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// RenderPortableJSON returns the complete portable investigation export
// (schema_version 1.x) used for storage interchange and analysis.
func RenderPortableJSON(inv *models.Investigation) ([]byte, error) {
	b, err := json.MarshalIndent(inv, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderJSON returns the simple report JSON:
//
//	{"target": "...", "results": [{"name": "...", "link": "https://..."}]}
func RenderJSON(inv *models.Investigation) ([]byte, error) {
	if inv == nil {
		return nil, errNilInvestigation
	}
	report := SimpleReport{Target: inv.Query, Results: SimpleFindings(inv)}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderText returns a plain-text list: one finding per line as "Name — link".
func RenderText(inv *models.Investigation) []byte {
	var b strings.Builder
	if inv == nil {
		return nil
	}
	b.WriteString("ANON // " + inv.Query + "\n")
	if date := reportDate(inv); date != "" {
		b.WriteString(date + "\n")
	}
	b.WriteString("\n")
	findings := SimpleFindings(inv)
	if len(findings) == 0 {
		b.WriteString("Nenhum resultado com link.\n")
		return []byte(b.String())
	}
	for _, f := range findings {
		b.WriteString(f.Name + " — " + f.Link + "\n")
	}
	return []byte(b.String())
}

// RenderCSV returns a two-column CSV with header "name,link".
func RenderCSV(inv *models.Investigation) ([]byte, error) {
	if inv == nil {
		return nil, errors.New("nil investigation")
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"name", "link"}); err != nil {
		return nil, err
	}
	for _, f := range SimpleFindings(inv) {
		if err := w.Write([]string{f.Name, f.Link}); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func reportDate(inv *models.Investigation) string {
	if inv == nil || inv.CompletedAt.IsZero() {
		return ""
	}
	return inv.CompletedAt.UTC().Format("2006-01-02 15:04 UTC")
}

// LoadInvestigationFile reads a portable investigation JSON export produced by
// ExportJSON (not a simple report JSON file).
func LoadInvestigationFile(path string) (*models.Investigation, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var inv models.Investigation
	if err := json.Unmarshal(data, &inv); err != nil {
		return nil, fmt.Errorf("%s: invalid investigation JSON: %w", path, err)
	}
	if inv.ID == "" {
		return nil, fmt.Errorf("%s: investigation has no id", path)
	}
	if inv.SchemaVersion == "" {
		inv.SchemaVersion = models.SchemaVersion
	}
	if !strings.HasPrefix(inv.SchemaVersion, "1.") {
		return nil, fmt.Errorf("%s: unsupported schema_version %q", path, inv.SchemaVersion)
	}
	if inv.Evidence == nil {
		inv.Evidence = []models.Evidence{}
	}
	if inv.Relationships == nil {
		inv.Relationships = []models.Relationship{}
	}
	return &inv, nil
}
