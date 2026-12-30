// Package reporting renders ANON investigations as self-contained HTML,
// portable JSON, plain text and CSV. Reports never include API keys or HTTP
// request headers.
package reporting

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Formats lists every supported report format.
var Formats = []string{"html", "json", "txt", "csv"}

// ParseFormats parses "html,json", "all" or an empty string (all formats).
func ParseFormats(raw string) ([]string, error) {
	raw = strings.TrimSpace(strings.ToLower(raw))
	if raw == "" || raw == "all" {
		return append([]string(nil), Formats...), nil
	}
	allowed := map[string]bool{"html": true, "json": true, "txt": true, "csv": true}
	seen := map[string]bool{}
	var out []string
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
		if !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no report formats selected")
	}
	// Keep canonical order.
	ordered := make([]string, 0, len(out))
	for _, f := range Formats {
		if seen[f] {
			ordered = append(ordered, f)
		}
	}
	return ordered, nil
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

// ExportJSON writes the portable investigation JSON to dir/<id>.json and
// returns the path. This is the file consumed by "anon analyze <dir>".
func ExportJSON(dir string, inv *models.Investigation) (string, error) {
	if inv == nil {
		return "", errors.New("nil investigation")
	}
	data, err := RenderJSON(inv)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, reportBaseName(inv)+".json")
	if err := writeAtomic(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// WriteReportFiles renders the requested formats into dir.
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

// LoadInvestigationFile reads a portable investigation JSON export.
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

// RenderJSON returns the indented portable JSON export.
func RenderJSON(inv *models.Investigation) ([]byte, error) {
	b, err := json.MarshalIndent(inv, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RenderText returns a structured plain-text report.
func RenderText(inv *models.Investigation) []byte {
	var b strings.Builder
	line := strings.Repeat("=", 78)
	b.WriteString(line + "\n")
	b.WriteString("  ANON // INTELLIGENCE REPORT\n")
	b.WriteString(line + "\n")
	fmt.Fprintf(&b, "Target        : %s\n", inv.Query)
	fmt.Fprintf(&b, "Investigation : %s\n", inv.ID)
	fmt.Fprintf(&b, "Kind          : %s\n", inv.Kind)
	fmt.Fprintf(&b, "Started (UTC) : %s\n", inv.StartedAt.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "Duration      : %s\n", helpers.HumanDuration(time.Duration(inv.DurationMS)*time.Millisecond))
	fmt.Fprintf(&b, "ANON version  : %s\n", inv.ANONVersion)
	b.WriteString(line + "\n")
	fmt.Fprintf(&b, "Evidence: %d | Unique profiles: %d | Sources checked: %d | Modules: %d\n",
		inv.Summary.Evidence, inv.Summary.UniqueProfiles, inv.Summary.SourcesChecked, inv.Summary.ModulesRun)
	fmt.Fprintf(&b, "Relationships: %d (verified: %d, potential: %d, unverified: %d)\n",
		inv.Summary.Relationships, inv.Summary.Verified, inv.Summary.Potential, inv.Summary.Unverified)
	b.WriteString("\nASSESSMENT\n")
	b.WriteString("  Correlations are evidence-weighted possibilities, not proof of identity.\n")
	b.WriteString("  VERIFIED means a direct public cross-reference exists between artifacts;\n")
	b.WriteString("  it does not prove that one person controls all accounts.\n")

	b.WriteString("\n" + line + "\n  EVIDENCE\n" + line + "\n")
	if len(inv.Evidence) == 0 {
		b.WriteString("  No evidence was collected.\n")
	}
	groups := groupEvidenceByModule(inv.Evidence)
	for _, g := range groups {
		fmt.Fprintf(&b, "\n[%s] %d item(s)\n", strings.ToUpper(g.Module), len(g.Items))
		for _, e := range g.Items {
			fmt.Fprintf(&b, "  [%s] %s — %s\n", e.Confidence, e.Label, helpers.Truncate(e.Value, 100))
			if e.URL != "" {
				fmt.Fprintf(&b, "      URL: %s\n", e.URL)
			}
			if e.HTTPStatus > 0 {
				fmt.Fprintf(&b, "      HTTP %d | source: %s | kind: %s\n", e.HTTPStatus, e.Source, e.Kind)
			} else {
				fmt.Fprintf(&b, "      source: %s | kind: %s\n", e.Source, e.Kind)
			}
			if e.Snippet != "" {
				fmt.Fprintf(&b, "      Snippet: %s\n", helpers.Truncate(e.Snippet, 220))
			}
			for _, r := range e.Reasons {
				fmt.Fprintf(&b, "      Why: %s\n", r)
			}
			if e.Notes != "" {
				fmt.Fprintf(&b, "      Note: %s\n", e.Notes)
			}
		}
	}

	b.WriteString("\n" + line + "\n  IDENTITY CORRELATION\n" + line + "\n")
	if len(inv.Relationships) == 0 {
		b.WriteString("  No scored relationships met the reporting threshold.\n")
	}
	for i, r := range inv.Relationships {
		fmt.Fprintf(&b, "\n%d. [%s] %s (%d/100, %s)\n", i+1, r.Status, r.Kind, r.Score, r.Confidence)
		fmt.Fprintf(&b, "   %s -> %s\n", entityText(r.From), entityText(r.To))
		b.WriteString("   Factors:\n")
		for _, f := range r.Factors {
			fmt.Fprintf(&b, "     %+d  %s (%s)\n", f.Weight, f.Description, f.Code)
		}
		if len(r.EvidenceIDs) > 0 {
			fmt.Fprintf(&b, "   Evidence: %s\n", strings.Join(r.EvidenceIDs, ", "))
		}
		if len(r.Limitations) > 0 {
			b.WriteString("   Limitations:\n")
			for _, l := range r.Limitations {
				fmt.Fprintf(&b, "     - %s\n", l)
			}
		}
	}

	b.WriteString("\n" + line + "\n  MODULE EXECUTION\n" + line + "\n")
	for _, m := range inv.ModuleRuns {
		fmt.Fprintf(&b, "  %-22s %-10s results=%-4d sources=%-4d %s\n", m.Module+" @ "+m.Target.Value, m.Status, m.Results, m.SourcesChecked, helpers.HumanDuration(time.Duration(m.DurationMS)*time.Millisecond))
		for _, n := range m.Notes {
			fmt.Fprintf(&b, "      note: %s\n", n)
		}
		for _, er := range m.Errors {
			fmt.Fprintf(&b, "      error: %s\n", er)
		}
	}
	if len(inv.Errors) > 0 {
		b.WriteString("\nRUN ERRORS\n")
		for _, e := range inv.Errors {
			fmt.Fprintf(&b, "  - %s\n", e)
		}
	}
	b.WriteString("\n" + line + "\n")
	b.WriteString("  Public-source OSINT only. Respect applicable law, platform terms and privacy.\n")
	fmt.Fprintf(&b, "  Generated by ANON %s at %s\n", inv.ANONVersion, time.Now().UTC().Format(time.RFC3339))
	b.WriteString(line + "\n")
	return []byte(b.String())
}

// RenderCSV returns a unified CSV with evidence and relationship records.
func RenderCSV(inv *models.Investigation) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{"record_type", "id", "module", "source", "kind", "label", "value", "url", "confidence", "score", "status", "collected_at", "http_status", "details"}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, e := range inv.Evidence {
		details := strings.Join(e.Reasons, " | ")
		if e.Snippet != "" {
			details = strings.TrimSpace(details + " | " + helpers.Truncate(e.Snippet, 200))
		}
		if e.Notes != "" {
			details = strings.TrimSpace(details + " | note: " + e.Notes)
		}
		row := []string{
			"evidence", e.ID, e.Module, e.Source, e.Kind, e.Label, e.Value, e.URL,
			string(e.Confidence), "", "", e.CollectedAt.UTC().Format(time.RFC3339),
			fmt.Sprintf("%d", e.HTTPStatus), details,
		}
		if e.HTTPStatus == 0 {
			row[12] = ""
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	for _, r := range inv.Relationships {
		var factors []string
		for _, f := range r.Factors {
			factors = append(factors, fmt.Sprintf("%s(%+d)", f.Code, f.Weight))
		}
		details := "factors: " + strings.Join(factors, ", ")
		if len(r.Limitations) > 0 {
			details += " | limitations: " + strings.Join(r.Limitations, " | ")
		}
		row := []string{
			"relationship", r.ID, "", r.From.Type, r.Kind, r.From.Label + " -> " + r.To.Label,
			r.From.Value + " -> " + r.To.Value, "", string(r.Confidence), fmt.Sprintf("%d", r.Score),
			string(r.Status), "", "", details,
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

type evidenceGroup struct {
	Module string
	Items  []models.Evidence
}

func groupEvidenceByModule(ev []models.Evidence) []evidenceGroup {
	order := []string{"username", "github", "social", "person", "web", "email"}
	by := map[string][]models.Evidence{}
	var extra []string
	for _, e := range ev {
		if _, ok := by[e.Module]; !ok {
			found := false
			for _, m := range order {
				if m == e.Module {
					found = true
					break
				}
			}
			if !found {
				extra = append(extra, e.Module)
			}
		}
		by[e.Module] = append(by[e.Module], e)
	}
	sort.Strings(extra)
	order = append(order, extra...)
	out := make([]evidenceGroup, 0, len(by))
	for _, m := range order {
		items := by[m]
		if len(items) == 0 {
			continue
		}
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].Source != items[j].Source {
				return items[i].Source < items[j].Source
			}
			if items[i].Label != items[j].Label {
				return items[i].Label < items[j].Label
			}
			return items[i].URL < items[j].URL
		})
		out = append(out, evidenceGroup{Module: m, Items: items})
	}
	return out
}

// moduleDisplayName maps module IDs to display names for reports.
func moduleDisplayName(id string) string {
	switch id {
	case "username":
		return "Username Intelligence"
	case "github":
		return "GitHub Intelligence"
	case "social":
		return "Social Intelligence"
	case "person":
		return "Person Intelligence"
	case "web":
		return "Web & Digital Footprint"
	case "email":
		return "Email Intelligence"
	case "correlation":
		return "Correlation Engine"
	default:
		return id
	}
}

func entityText(e models.Entity) string {
	label := e.Label
	if label == "" {
		label = e.Value
	}
	return fmt.Sprintf("%s [%s]", label, e.Type)
}

func statusClass(s models.RelationshipStatus) string {
	switch s {
	case models.RelationVerified:
		return "verified"
	case models.RelationPotential:
		return "potential"
	default:
		return "unverified"
	}
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format("2006-01-02 15:04:05 UTC")
}

func fmtDuration(ms int64) string {
	return helpers.HumanDuration(time.Duration(ms) * time.Millisecond)
}
