package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/lunalully/anon-/internal/terminal"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

func kindTitle(kind string) string {
	switch kind {
	case "user":
		return "USERNAME INTELLIGENCE"
	case "person":
		return "PERSON INTELLIGENCE"
	case "email":
		return "EMAIL INTELLIGENCE"
	case "social":
		return "SOCIAL INTELLIGENCE"
	case "github":
		return "GITHUB INTELLIGENCE"
	case "deep", "deep_user", "deep_person", "deep_email":
		return "DEEP INVESTIGATION"
	default:
		return strings.ToUpper(kind)
	}
}

func moduleShort(id string) string {
	switch id {
	case "username":
		return "Username"
	case "github":
		return "GitHub"
	case "social":
		return "Social"
	case "person":
		return "Person"
	case "web":
		return "Web"
	case "email":
		return "Email"
	case "correlation":
		return "Correlation"
	default:
		return id
	}
}

func evidenceModuleOrder(id string) int {
	switch id {
	case "username":
		return 0
	case "github":
		return 1
	case "social":
		return 2
	case "person":
		return 3
	case "web":
		return 4
	case "email":
		return 5
	default:
		return 9
	}
}

func writeJSON(w io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func printOverview(ui *terminal.UI, inv *models.Investigation) {
	ui.Section(ui.T("INVESTIGATION OVERVIEW", "VISÃO GERAL DA INVESTIGAÇÃO"))
	ui.KV(ui.T("Investigation", "Investigação"), ui.Bright(inv.ID))
	ui.KV(ui.T("Target", "Alvo"), ui.Text(fmt.Sprintf("%s  (%s)", inv.Query, inv.Kind)))
	ui.KV(ui.T("Duration", "Duração"), ui.Text(terminal.Duration(inv.DurationMS)))
	ui.KV(ui.T("Evidence", "Evidências"), ui.Neon(fmt.Sprintf("%d", inv.Summary.Evidence)))
	ui.KV(ui.T("Unique profiles", "Perfis únicos"), ui.Neon(fmt.Sprintf("%d", inv.Summary.UniqueProfiles)))
	ui.KV(ui.T("Sources checked", "Fontes consultadas"), ui.Text(fmt.Sprintf("%d  (%d %s)", inv.Summary.SourcesChecked, inv.Summary.ModulesRun, ui.T("module task(s)", "tarefa(s) de módulo"))))
	rel := fmt.Sprintf("%d  (%s %d · %s %d · %s %d)",
		inv.Summary.Relationships,
		ui.T("verified", "verificadas"), inv.Summary.Verified,
		ui.T("potential", "potenciais"), inv.Summary.Potential,
		ui.T("unverified", "não verificadas"), inv.Summary.Unverified)
	ui.KV(ui.T("Correlations", "Correlações"), ui.Neon(rel))
}

func printEvidenceTable(ui *terminal.UI, inv *models.Investigation, limit int) {
	title := ui.T("EVIDENCE", "EVIDÊNCIAS")
	if len(inv.Evidence) > 0 {
		title += fmt.Sprintf("  (%d)", len(inv.Evidence))
	}
	ui.Section(title)
	if len(inv.Evidence) == 0 {
		ui.Info(ui.T("No evidence", "Sem evidências"), "%s", ui.T("no public evidence was collected for this investigation", "nenhuma evidência pública foi coletada nesta investigação"))
		return
	}
	items := append([]models.Evidence(nil), inv.Evidence...)
	sort.SliceStable(items, func(i, j int) bool {
		oi, oj := evidenceModuleOrder(items[i].Module), evidenceModuleOrder(items[j].Module)
		if oi != oj {
			return oi < oj
		}
		if items[i].Source != items[j].Source {
			return items[i].Source < items[j].Source
		}
		if items[i].Label != items[j].Label {
			return items[i].Label < items[j].Label
		}
		return items[i].URL < items[j].URL
	})
	shown := items
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	rows := make([][]string, 0, len(shown))
	for _, e := range shown {
		value := e.Value
		if e.Kind == "dns" && len(value) > 60 {
			value = helpers.Truncate(value, 60)
		}
		url := e.URL
		if url == "" && e.Attributes.ProfileURL != "" {
			url = e.Attributes.ProfileURL
		}
		rows = append(rows, []string{moduleShort(e.Module), e.Label, value, string(e.Confidence), url})
	}
	ui.Table([]string{
		ui.T("MODULE", "MÓDULO"), ui.T("SOURCE", "FONTE"), ui.T("VALUE", "VALOR"),
		ui.T("CONF", "CONF"), ui.T("URL", "URL"),
	}, rows)
	if len(shown) < len(items) {
		ui.Info(ui.T("Truncated", "Truncado"), "%s", ui.T(
			fmt.Sprintf("showing %d of %d evidence items; use `anon report` for the complete list", len(shown), len(items)),
			fmt.Sprintf("exibindo %d de %d evidências; use `anon report` para a lista completa", len(shown), len(items))))
	}
}

func printRelationships(ui *terminal.UI, inv *models.Investigation, limit int) {
	ui.Section(ui.T("IDENTITY CORRELATION", "CORRELAÇÃO DE IDENTIDADE"))
	if len(inv.Relationships) == 0 {
		ui.Info(ui.T("No scored relationships", "Nenhuma relação pontuada"), "%s", ui.T("no relationship reached the minimum threshold (25/100)", "nenhuma relação atingiu o limiar mínimo (25/100)"))
		return
	}
	rels := inv.Relationships
	if limit > 0 && len(rels) > limit {
		rels = rels[:limit]
	}
	for i, r := range rels {
		ui.Printf("  %s %s  %s  %s\n",
			ui.StatusBadge(r.Status),
			ui.Bright(fmt.Sprintf("%3d/100", r.Score)),
			ui.Muted(fmt.Sprintf("(%-6s)", r.Confidence)),
			ui.Deep(r.Kind))
		ui.Printf("      %s %s %s %s\n", ui.Deep("[from]"), ui.Bright(r.From.Label), ui.Deep("→"), ui.Bright(r.To.Label))
		parts := make([]string, 0, len(r.Factors))
		for _, f := range r.Factors {
			sign := ""
			if f.Weight > 0 {
				sign = "+"
			}
			colored := ui.Mid(fmt.Sprintf("%s%d", sign, f.Weight))
			parts = append(parts, colored+" "+ui.Text(f.Description))
		}
		ui.Printf("      %s\n", strings.Join(parts, ui.Deep("  ·  ")))
		for _, lim := range r.Limitations {
			ui.Printf("      %s %s\n", ui.Deep("limit:"), ui.Muted(lim))
		}
		if i < len(rels)-1 {
			ui.Printf("\n")
		}
	}
	if len(rels) < len(inv.Relationships) {
		ui.Info(ui.T("Truncated", "Truncado"), "%s", ui.T(
			fmt.Sprintf("showing %d of %d relationships; use `anon report` for the complete list", len(rels), len(inv.Relationships)),
			fmt.Sprintf("exibindo %d de %d relações; use `anon report` para a lista completa", len(rels), len(inv.Relationships))))
	}
}

func printInvestigationDetail(ui *terminal.UI, inv *models.Investigation, evidenceLimit int) {
	printOverview(ui, inv)
	printEvidenceTable(ui, inv, evidenceLimit)
	printRelationships(ui, inv, 40)
}

func printRunNotes(ui *terminal.UI, inv *models.Investigation, limit int) {
	// Show investigation-level notes plus LinkedIn refusal/limitation notes
	// collected inside module runs, so the operator understands why no
	// LinkedIn result appeared.
	notes := append([]string(nil), inv.Notes...)
	for _, run := range inv.ModuleRuns {
		for _, note := range run.Notes {
			if strings.HasPrefix(note, "LinkedIn:") {
				notes = append(notes, note)
			}
		}
	}
	notes = helpers.UniqueStrings(notes)
	shown := 0
	for _, note := range notes {
		if shown >= limit {
			break
		}
		ui.Info(ui.T("NOTE", "NOTA"), "%s", note)
		shown++
	}
	for _, e := range inv.Errors {
		if shown >= limit+8 {
			break
		}
		ui.Warn(ui.T("RUN ISSUE", "OCORRÊNCIA"), "%s", e)
		shown++
	}
}
