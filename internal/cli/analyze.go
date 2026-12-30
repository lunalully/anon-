package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lunalully/anon-/internal/analyzer"
	"github.com/lunalully/anon-/internal/database"
	"github.com/lunalully/anon-/internal/reporting"
	"github.com/lunalully/anon-/internal/terminal"
	"github.com/lunalully/anon-/pkg/models"
)

type analyzeResult struct {
	Mode           string                  `json:"mode"`
	Investigations []*models.Investigation `json:"investigations"`
	Comparisons    []analyzer.DiffResult   `json:"comparisons"`
	Warnings       []string                `json:"warnings,omitempty"`
}

func (a *App) newAnalyzeCommand() *cobra.Command {
	var compareRef string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "analyze <file|directory|investigation-id|target>",
		Short: "Re-correlate and compare previously collected results",
		Long:  "Loads exported investigation JSON files from a file or directory, or stored\ninvestigations from SQLite by ID/target. Correlations are recomputed with the\ncurrent engine; multi-run directories and repeated targets are compared to\nhighlight new and removed evidence and correlation changes.",
		Example: `  anon analyze ./results/
  anon analyze ./results/inv_20261230T120000_ab12cd34ef.json
  anon analyze luna
  anon analyze inv_20261230T120000_ab12cd34ef --compare inv_20261229T090000_ff00aa11bb
  anon analyze luna --compare ./results/previous.json --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runAnalyze(args[0], compareRef, jsonOut)
		},
	}
	cmd.Flags().StringVar(&compareRef, "compare", "", "older investigation reference (ID, target or JSON file) to compare against")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit the analysis result as JSON")
	return cmd
}

func sortInvestigationsAsc(invs []*models.Investigation) {
	sort.SliceStable(invs, func(i, j int) bool {
		if !invs[i].CompletedAt.Equal(invs[j].CompletedAt) {
			return invs[i].CompletedAt.Before(invs[j].CompletedAt)
		}
		return invs[i].ID < invs[j].ID
	})
}

func (a *App) loadExportDir(dir string) ([]*models.Investigation, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("read results directory: %w", err)
	}
	var invs []*models.Investigation
	var warnings []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(ent.Name()), ".json") {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		inv, err := reporting.LoadInvestigationFile(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("skipped %s: %v", ent.Name(), err))
			continue
		}
		invs = append(invs, inv)
	}
	if len(invs) == 0 {
		return nil, warnings, fmt.Errorf("no valid investigation JSON exports found in %s", dir)
	}
	return invs, warnings, nil
}

func (a *App) loadSingleReference(ref string) (*models.Investigation, error) {
	if st, err := os.Stat(ref); err == nil {
		if st.IsDir() {
			return nil, fmt.Errorf("%q is a directory; --compare requires a single investigation ID or JSON file", ref)
		}
		return reporting.LoadInvestigationFile(ref)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return a.resolveInvestigation(ref)
}

func (a *App) loadPreviousSameGroup(inv *models.Investigation) (*models.Investigation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	prev, err := a.db.RecentForQuery(ctx, inv.Query, "", 10)
	if err != nil {
		return nil, err
	}
	group := analyzer.GroupByTargetKey(inv)
	for _, p := range prev {
		if p.ID == inv.ID {
			continue
		}
		if analyzer.GroupByTargetKey(p) != group {
			continue
		}
		if p.CompletedAt.Before(inv.CompletedAt) || (p.CompletedAt.Equal(inv.CompletedAt) && p.ID < inv.ID) {
			return p, nil
		}
	}
	return nil, database.ErrNotFound
}

// loadAnalysisInputs resolves the positional reference into investigations.
func (a *App) loadAnalysisInputs(ref string) (mode string, invs []*models.Investigation, warnings []string, err error) {
	if st, statErr := os.Stat(ref); statErr == nil {
		if st.IsDir() {
			invs, warnings, err = a.loadExportDir(ref)
			return "directory", invs, warnings, err
		}
		inv, err := reporting.LoadInvestigationFile(ref)
		if err != nil {
			return "file", nil, nil, err
		}
		return "file", []*models.Investigation{inv}, nil, nil
	} else if !os.IsNotExist(statErr) {
		return "", nil, nil, statErr
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if inv, err := a.resolveStoredInvestigation(ctx, ref); err == nil {
		invs = append(invs, inv)
		if prev, perr := a.loadPreviousSameGroup(inv); perr == nil && prev != nil {
			invs = append(invs, prev)
		}
		return "database", invs, nil, nil
	} else if !errors.Is(err, database.ErrNotFound) {
		return "", nil, nil, err
	}
	recent, err := a.db.RecentForQuery(ctx, ref, "", 10)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return "", nil, nil, fmt.Errorf("no file, directory, stored investigation ID or target matches %q", ref)
		}
		return "", nil, nil, err
	}
	if len(recent) == 0 {
		return "", nil, nil, fmt.Errorf("no file, directory, stored investigation ID or target matches %q", ref)
	}
	return "database", recent, nil, nil
}

func (a *App) runAnalyze(ref, compareRef string, jsonOut bool) error {
	if err := a.ensureInit(); err != nil {
		return err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return errors.New("analysis reference is empty")
	}
	mode, invs, warnings, err := a.loadAnalysisInputs(ref)
	if err != nil {
		return err
	}
	if len(invs) == 0 {
		return fmt.Errorf("no investigations could be loaded for %q", ref)
	}
	for _, inv := range invs {
		a.refreshInvestigation(inv)
	}
	sortInvestigationsAsc(invs)
	comparisons := []analyzer.DiffResult{}

	if strings.TrimSpace(compareRef) != "" {
		cmp, err := a.loadSingleReference(strings.TrimSpace(compareRef))
		if err != nil {
			return fmt.Errorf("load --compare investigation: %w", err)
		}
		a.refreshInvestigation(cmp)
		base := invs[len(invs)-1]
		if cmp.ID == base.ID {
			return errors.New("cannot compare an investigation with itself")
		}
		older, newer := cmp, base
		if cmp.CompletedAt.After(base.CompletedAt) {
			older, newer = base, cmp
		}
		comparisons = append(comparisons, analyzer.Diff(older, newer))
		found := false
		for _, inv := range invs {
			if inv.ID == cmp.ID {
				found = true
				break
			}
		}
		if !found {
			invs = append(invs, cmp)
			sortInvestigationsAsc(invs)
		}
	} else {
		groups := map[string][]*models.Investigation{}
		var order []string
		for _, inv := range invs {
			key := analyzer.GroupByTargetKey(inv)
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], inv)
		}
		sort.Strings(order)
		for _, key := range order {
			g := groups[key]
			if len(g) < 2 {
				continue
			}
			older := g[len(g)-2]
			newer := g[len(g)-1]
			comparisons = append(comparisons, analyzer.Diff(older, newer))
		}
	}

	if jsonOut {
		return writeJSON(a.out, analyzeResult{Mode: mode, Investigations: invs, Comparisons: comparisons, Warnings: warnings})
	}
	ui := a.ui
	ui.CompactHeader("ANALYSIS", ref)
	for _, w := range warnings {
		ui.Warn(ui.T("SKIPPED", "IGNORADO"), "%s", w)
	}
	ui.Section(ui.T("INVESTIGATIONS ANALYZED", "INVESTIGAÇÕES ANALISADAS"))
	desc := append([]*models.Investigation(nil), invs...)
	sort.SliceStable(desc, func(i, j int) bool { return desc[i].CompletedAt.After(desc[j].CompletedAt) })
	rows := make([][]string, 0, len(desc))
	for _, inv := range desc {
		rows = append(rows, []string{
			inv.ID, inv.Query, inv.Kind, inv.CompletedAt.UTC().Format("2006-01-02 15:04"),
			fmt.Sprintf("%d", inv.Summary.Evidence), fmt.Sprintf("%d", inv.Summary.UniqueProfiles),
			fmt.Sprintf("%d", inv.Summary.Relationships), fmt.Sprintf("%d", inv.Summary.Verified),
		})
	}
	ui.Table([]string{
		ui.T("INVESTIGATION", "INVESTIGAÇÃO"), ui.T("TARGET", "ALVO"), ui.T("KIND", "TIPO"),
		ui.T("COMPLETED (UTC)", "CONCLUÍDA (UTC)"), ui.T("EVID", "EVID"), ui.T("PROFILES", "PERFIS"),
		ui.T("RELS", "RELAÇÕES"), ui.T("VERIFIED", "VERIFICADAS"),
	}, rows)

	for _, diff := range comparisons {
		printDiff(ui, diff)
	}
	if len(comparisons) == 0 {
		ui.Info(ui.T("Comparison", "Comparação"), "%s", ui.T("no previous run of the same target was found; use --compare <older-ref> to compare explicitly", "nenhuma execução anterior do mesmo alvo foi encontrada; use --compare <ref-antiga> para comparar explicitamente"))
	}

	newest := invs[len(invs)-1]
	ui.Section(ui.T("LATEST INVESTIGATION", "INVESTIGAÇÃO MAIS RECENTE") + "  ·  " + newest.ID)
	printInvestigationDetail(ui, newest, 60)
	return nil
}

func shortID(id string) string {
	if len(id) <= 28 {
		return id
	}
	return id[:25] + "…"
}

func printDiff(ui *terminal.UI, diff analyzer.DiffResult) {
	ui.Section(fmt.Sprintf("%s  ·  %s → %s", ui.T("COMPARISON", "COMPARAÇÃO"), shortID(diff.OlderID), shortID(diff.NewerID)))
	added, removed := len(diff.Evidence.Added), len(diff.Evidence.Removed)
	relChanges := len(diff.AddedRelationships) + len(diff.RemovedRelationships) + len(diff.ChangedRelationships)
	if added == 0 && removed == 0 && relChanges == 0 {
		ui.Info(ui.T("No changes", "Sem mudanças"), "%s", ui.T("no evidence or correlation changes between these runs", "nenhuma mudança de evidência ou correlação entre estas execuções"))
		return
	}
	ui.KV(ui.T("New evidence", "Novas evidências"), ui.Neon(fmt.Sprintf("%d", added)))
	ui.KV(ui.T("Removed evidence", "Evidências removidas"), ui.Text(fmt.Sprintf("%d", removed)))
	ui.KV(ui.T("Unchanged evidence", "Evidências mantidas"), ui.Text(fmt.Sprintf("%d", diff.Evidence.Common)))

	if added > 0 {
		ui.Printf("\n  %s\n", ui.Bright(ui.T("NEW OBSERVATIONS", "NOVAS OBSERVAÇÕES")))
		const limit = 30
		shown := diff.Evidence.Added
		if len(shown) > limit {
			shown = shown[:limit]
		}
		rows := make([][]string, 0, len(shown))
		for _, e := range shown {
			rows = append(rows, []string{moduleShort(e.Module), e.Label, e.Value, string(e.Confidence), e.URL})
		}
		ui.Table([]string{ui.T("MODULE", "MÓDULO"), ui.T("SOURCE", "FONTE"), ui.T("VALUE", "VALOR"), ui.T("CONF", "CONF"), ui.T("URL", "URL")}, rows)
		if len(diff.Evidence.Added) > limit {
			ui.Info(ui.T("Truncated", "Truncado"), "%s", ui.T(
				fmt.Sprintf("showing %d of %d new evidence items", limit, len(diff.Evidence.Added)),
				fmt.Sprintf("exibindo %d de %d novas evidências", limit, len(diff.Evidence.Added))))
		}
	}
	if removed > 0 {
		ui.Printf("\n  %s\n", ui.Bright(ui.T("REMOVED OBSERVATIONS", "OBSERVAÇÕES REMOVIDAS")))
		const limit = 15
		shown := diff.Evidence.Removed
		if len(shown) > limit {
			shown = shown[:limit]
		}
		rows := make([][]string, 0, len(shown))
		for _, e := range shown {
			rows = append(rows, []string{moduleShort(e.Module), e.Label, e.Value, string(e.Confidence), e.URL})
		}
		ui.Table([]string{ui.T("MODULE", "MÓDULO"), ui.T("SOURCE", "FONTE"), ui.T("VALUE", "VALOR"), ui.T("CONF", "CONF"), ui.T("URL", "URL")}, rows)
		if removed > limit {
			ui.Info(ui.T("Truncated", "Truncado"), "%s", ui.T(
				fmt.Sprintf("showing %d of %d removed evidence items", limit, removed),
				fmt.Sprintf("exibindo %d de %d evidências removidas", limit, removed)))
		}
	}
	if relChanges > 0 {
		ui.Printf("\n  %s\n", ui.Bright(ui.T("RELATIONSHIP CHANGES", "MUDANÇAS DE RELAÇÃO")))
		for _, r := range diff.AddedRelationships {
			ui.Printf("    %s %s %s  %s → %s\n", ui.Neon("+"), ui.StatusBadge(r.Status), ui.Text(fmt.Sprintf("%d/100 %s", r.Score, r.Kind)), ui.Bright(r.From.Label), ui.Bright(r.To.Label))
		}
		for _, r := range diff.RemovedRelationships {
			ui.Printf("    %s %s %s  %s → %s\n", ui.Mid("-"), ui.Muted(string(r.Status)), ui.Text(fmt.Sprintf("%d/100 %s", r.Score, r.Kind)), ui.Bright(r.From.Label), ui.Bright(r.To.Label))
		}
		for _, c := range diff.ChangedRelationships {
			ui.Printf("    %s %s  %s → %s  (%s: %d → %d, %s → %s)\n", ui.Mid("~"), ui.Text(c.Kind), ui.Bright(c.From.Label), ui.Bright(c.To.Label), ui.T("score", "score"), c.OldScore, c.NewScore, c.OldStatus, c.NewStatus)
		}
	} else {
		ui.Info(ui.T("Relationships", "Relações"), "%s", ui.T("no correlation changes between these runs", "nenhuma mudança de correlação entre estas execuções"))
	}
}
