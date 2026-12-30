package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/lunalully/anon-/internal/analyzer"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/database"
	"github.com/lunalully/anon-/internal/reporting"
	"github.com/lunalully/anon-/pkg/models"
)

func (a *App) newReportCommand() *cobra.Command {
	var format, outDir string
	var jsonOut bool
	cmd := &cobra.Command{
		Use:   "report <target|investigation-id>",
		Short: "Generate simple name/link list reports from a stored investigation",
		Long:  "Resolves an investigation by ID or by exact target query (latest matching run)\nand writes simple list reports (where each finding was found + its link) to the\nconfigured reports directory (default ./reports). HTML, JSON, TXT and CSV share\nthe same clean name/link list.",
		Example: `  anon report luna
  anon report luna --format html,json
  anon report inv_20261230t120000_ab12cd34ef --format csv --out ./exports`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.runReport(args[0], format, outDir, jsonOut)
		},
	}
	cmd.Flags().StringVar(&format, "format", "txt", "comma-separated formats: html,json,txt,csv or all")
	cmd.Flags().StringVar(&outDir, "out", "", "output directory (default reports_dir from config)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "emit generated file paths as JSON")
	return cmd
}

// resolveIDPrefix resolves a unique investigation ID prefix (for example a
// truncated paste ending with `inv_...f95a3180c`). Exact IDs are handled by the
// caller; ambiguous prefixes return a helpful error instead of guessing.
func (a *App) resolveIDPrefix(ctx context.Context, ref string) (string, bool, error) {
	lower := strings.ToLower(strings.TrimSpace(ref))
	if !strings.HasPrefix(lower, "inv_") {
		return "", false, nil
	}
	matches, err := a.db.FindInvestigationIDsByPrefix(ctx, lower, 6)
	if err != nil {
		return "", false, err
	}
	switch len(matches) {
	case 0:
		return "", false, nil
	case 1:
		return matches[0], true, nil
	default:
		shown := matches
		suffix := ""
		if len(shown) > 5 {
			shown = shown[:5]
			suffix = ", …"
		}
		return "", false, fmt.Errorf("ambiguous investigation ID prefix %q matches %d investigations (%s%s); use the full ID", ref, len(matches), strings.Join(shown, ", "), suffix)
	}
}

// resolveStoredInvestigation resolves an exact ID or a unique ID prefix.
func (a *App) resolveStoredInvestigation(ctx context.Context, ref string) (*models.Investigation, error) {
	inv, err := a.db.GetInvestigation(ctx, ref)
	if err == nil {
		return inv, nil
	}
	if !errors.Is(err, database.ErrNotFound) {
		return nil, err
	}
	fullID, ok, prefixErr := a.resolveIDPrefix(ctx, ref)
	if prefixErr != nil {
		return nil, prefixErr
	}
	if !ok {
		return nil, database.ErrNotFound
	}
	return a.db.GetInvestigation(ctx, fullID)
}

// resolveInvestigation finds an investigation by exact ID first, then by unique
// ID prefix, then by exact target query (latest run).
func (a *App) resolveInvestigation(ref string) (*models.Investigation, error) {
	if a.db == nil {
		return nil, errors.New("database is not open")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, errors.New("empty investigation reference")
	}
	inv, err := a.resolveStoredInvestigation(ctx, ref)
	if err == nil {
		return inv, nil
	}
	if !errors.Is(err, database.ErrNotFound) {
		return nil, err
	}
	id, err := a.db.LatestForQuery(ctx, ref, "")
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return nil, fmt.Errorf("no stored investigation matches %q; run a search first or check the ID", ref)
		}
		return nil, err
	}
	return a.db.GetInvestigation(ctx, id)
}

func (a *App) refreshInvestigation(inv *models.Investigation) {
	if inv == nil {
		return
	}
	analyzer.Annotate(inv)
	if a.analyzer != nil {
		inv.Relationships = a.analyzer.Analyze(inv)
	}
	inv.Summary = analyzer.Summarize(inv)
}

func (a *App) runReport(ref, format, outDir string, jsonOut bool) error {
	if err := a.ensureInit(); err != nil {
		return err
	}
	inv, err := a.resolveInvestigation(ref)
	if err != nil {
		return err
	}
	formats, err := reporting.ParseFormats(format)
	if err != nil {
		return err
	}
	dir := strings.TrimSpace(outDir)
	if dir == "" {
		dir = a.cfg.ReportsDir
	}
	dir = config.ResolvePath(dir)
	paths, err := reporting.WriteReportFiles(inv, dir, formats)
	if err != nil {
		return err
	}
	if jsonOut {
		return writeJSON(a.out, map[string]any{
			"investigation_id": inv.ID,
			"query":            inv.Query,
			"kind":             inv.Kind,
			"files":            paths,
		})
	}
	ui := a.ui
	ui.CompactHeader("REPORT GENERATOR", inv.Query)
	ui.Section(ui.T("REPORTS GENERATED", "RELATÓRIOS GERADOS"))
	ui.KV(ui.T("Investigation", "Investigação"), ui.Bright(inv.ID))
	ui.KV(ui.T("Target", "Alvo"), ui.Text(fmt.Sprintf("%s (%s)", inv.Query, inv.Kind)))
	for _, p := range paths {
		ext := strings.TrimPrefix(strings.ToUpper(filepath.Ext(p)), ".")
		ui.Success(ext, "%s", p)
	}
	ui.Info(ui.T("Tip", "Dica"), "%s", ui.T("TXT is the default report format; use --format html for a clickable list. Full evidence stays in results/<id>.json.", "TXT é o formato padrão; use --format html para uma lista clicável. As evidências completas ficam em results/<id>.json."))
	return nil
}
