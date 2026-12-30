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

// resolveInvestigation finds an investigation by exact ID first, then by
// exact target query (latest run).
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
	inv, err := a.db.GetInvestigation(ctx, ref)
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
	ui.Info(ui.T("Tip", "Dica"), "%s", ui.T("the HTML report is a simple clickable list of where each finding was found; full evidence stays in results/<id>.json", "o relatório HTML é uma lista simples e clicável de onde cada achado foi encontrado; as evidências completas ficam em results/<id>.json"))
	return nil
}
