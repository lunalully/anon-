package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/engine"
	"github.com/lunalully/anon-/internal/reporting"
	"github.com/lunalully/anon-/pkg/models"
)

// runInvestigation executes a request with live progress, saves it to SQLite,
// exports portable JSON to the results directory and renders human or JSON
// output. It returns ExitError for cancellation (130) or fatal runtime issues.
func (a *App) runInvestigation(req engine.Request, jsonMode bool) error {
	if err := a.ensureInit(); err != nil {
		return err
	}
	if err := a.engine.Validate(req); err != nil {
		return err
	}
	ui := a.ui
	if !jsonMode {
		ui.CompactHeader(kindTitle(req.Kind), req.Query)
	}

	sigCtx, stopSig := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSig()

	var progress func(models.ProgressEvent)
	live := ui.NewLive(ui.T("Initializing investigation...", "Inicializando investigação..."))
	if !jsonMode {
		live.Start()
		progress = live.Update
	}
	inv, runErr := a.engine.Run(sigCtx, req, progress)
	if !jsonMode {
		live.Stop()
	}
	if inv == nil {
		if runErr == nil {
			runErr = errors.New("investigation failed without details")
		}
		return runErr
	}

	// Persist and export even partial results from cancelled/timed-out runs.
	var saveIssues []string
	dbSaved, exported := false, false
	saveCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := a.db.SaveInvestigation(saveCtx, inv); err != nil {
		saveIssues = append(saveIssues, "database save failed: "+a.cfg.RedactError(err))
	} else {
		dbSaved = true
	}
	resultsDir := config.ResolvePath(a.cfg.Storage.ResultsDir)
	resultsPath, exportErr := reporting.ExportJSON(resultsDir, inv)
	if exportErr != nil {
		saveIssues = append(saveIssues, "results export failed: "+a.cfg.RedactError(exportErr))
	} else {
		exported = true
	}

	if jsonMode {
		if err := writeJSON(a.out, inv); err != nil {
			return err
		}
		for _, issue := range saveIssues {
			fmt.Fprintf(a.errOut, "anon: warning: %s\n", issue)
		}
	} else {
		switch {
		case runErr == nil:
			ui.Success(ui.T("DONE", "CONCLUÍDO"), "%s", ui.T("Investigation completed.", "Investigação concluída."))
		case errors.Is(runErr, context.Canceled):
			ui.Warn(ui.T("CANCELLED", "CANCELADO"), "%s", ui.T("Investigation cancelled by operator — partial results were kept.", "Investigação cancelada pelo operador — resultados parciais foram mantidos."))
		default:
			ui.Warn(ui.T("STOPPED", "INTERROMPIDO"), "%s", ui.T("Investigation stopped before completion — partial results were kept.", "Investigação interrompida antes do fim — resultados parciais foram mantidos."))
		}
		printInvestigationDetail(ui, inv, 80)
		printRunNotes(ui, inv, 3)
		ui.Section(ui.T("OUTPUT", "SAÍDA"))
		if exported {
			ui.Info(ui.T("Results file", "Arquivo de resultados"), "%s", resultsPath)
		}
		if dbSaved {
			ui.Info(ui.T("Database", "Banco de dados"), "%s", config.ResolvePath(a.cfg.Storage.Database))
		}
		for _, issue := range saveIssues {
			ui.Warn(ui.T("SAVE WARNING", "AVISO"), "%s", issue)
		}
		if runErr == nil {
			ui.Info(ui.T("Next", "Próximo passo"), "%s", ui.T(
				fmt.Sprintf("anon report %s   # generate HTML, JSON, TXT and CSV", inv.ID),
				fmt.Sprintf("anon report %s   # gerar HTML, JSON, TXT e CSV", inv.ID)))
		}
	}

	if runErr != nil {
		if errors.Is(runErr, context.Canceled) {
			return &ExitError{Code: 130}
		}
		return &ExitError{Code: 1, Err: fmt.Errorf("investigation incomplete: %w", runErr)}
	}
	if !dbSaved && !exported {
		return &ExitError{Code: 1, Err: errors.New(strings.Join(saveIssues, "; "))}
	}
	return nil
}
