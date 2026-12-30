// Package engine orchestrates ANON investigations: planning, concurrent module
// execution with bounded per-module concurrency, deduplication, correlation
// and summary computation.
package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	collectanalyzer "github.com/lunalully/anon-/internal/analyzer"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Engine runs investigations against a module registry and analyzer.
type Engine struct {
	cfg      *config.Config
	registry *core.Registry
	analyzer core.Analyzer
	version  string
}

// New constructs an investigation engine.
func New(cfg *config.Config, registry *core.Registry, analyzer core.Analyzer, version string) *Engine {
	if cfg == nil {
		cfg = config.Default()
	}
	if registry == nil {
		registry = core.NewRegistry()
	}
	if version == "" {
		version = "1.0.2"
	}
	return &Engine{cfg: cfg, registry: registry, analyzer: analyzer, version: version}
}

type taskOutcome struct {
	attempted bool
	run       models.ModuleRun
	evidence  []models.Evidence
}

// Validate checks a request and its module availability without performing
// network requests or opening an investigation.
func (e *Engine) Validate(req Request) error {
	_, err := buildPlan(e.cfg, e.registry, req)
	return err
}

// Run executes one investigation. Fatal validation errors return (nil, err).
// If the operator cancels or the investigation timeout fires, Run returns the
// partial investigation together with the context error so callers can persist
// and display what was collected. Per-module failures are recorded in the
// investigation without aborting independent modules.
func (e *Engine) Run(ctx context.Context, req Request, progress func(models.ProgressEvent)) (*models.Investigation, error) {
	p, err := buildPlan(e.cfg, e.registry, req)
	if err != nil {
		return nil, err
	}
	started := time.Now().UTC()
	inv := &models.Investigation{
		SchemaVersion: models.SchemaVersion,
		ID:            helpers.NewID("inv"),
		ANONVersion:   e.version,
		Kind:          p.Kind,
		Query:         p.Query,
		Targets:       p.Targets,
		Options:       p.Options,
		StartedAt:     started,
		Notes:         append([]string(nil), p.Notes...),
	}

	runCtx, cancel := context.WithTimeout(ctx, e.cfg.InvestigationTimeout.Std())
	defer cancel()

	var progressMu sync.Mutex
	emit := func(ev models.ProgressEvent) {
		if progress == nil {
			return
		}
		progressMu.Lock()
		defer progressMu.Unlock()
		progress(ev)
	}

	total := len(p.Tasks)
	emit(models.ProgressEvent{Type: "planned", Completed: 0, Total: total, Message: fmt.Sprintf("%d task(s) planned", total)})

	workers := p.Options.Workers
	if workers < 1 {
		workers = e.cfg.Workers
	}
	if workers > total {
		workers = total
	}
	if workers < 1 {
		workers = 1
	}

	outcomes := make([]taskOutcome, total)
	jobs := make(chan int)
	var wg sync.WaitGroup
	var completed atomic.Int64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				// Once the investigation is cancelled or times out, drain
				// queued jobs without starting new module tasks.
				if runCtx.Err() != nil {
					continue
				}
				outcomes[idx] = e.runTask(runCtx, inv.ID, p.Tasks[idx], emit, &completed, total)
			}
		}()
	}
feed:
	for i := range p.Tasks {
		if runCtx.Err() != nil {
			break
		}
		select {
		case jobs <- i:
		case <-runCtx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()

	attempted := 0
	for _, oc := range outcomes {
		if !oc.attempted {
			continue
		}
		attempted++
		inv.ModuleRuns = append(inv.ModuleRuns, oc.run)
		inv.Evidence = append(inv.Evidence, oc.evidence...)
		for _, er := range oc.run.Errors {
			inv.Errors = append(inv.Errors, fmt.Sprintf("%s @ %s: %s", oc.run.Module, oc.run.Target.Value, er))
		}
	}
	inv.CompletedAt = time.Now().UTC()
	if skipped := total - attempted; skipped > 0 {
		inv.Errors = append(inv.Errors, fmt.Sprintf("%d task(s) were not started because the investigation was cancelled or timed out", skipped))
	}

	// Assign IDs, deduplicate evidence and compute preliminary summary.
	collectanalyzer.Annotate(inv)
	if e.analyzer != nil {
		inv.Relationships = e.analyzer.Analyze(inv)
	}
	inv.Summary = collectanalyzer.Summarize(inv)

	var finalErr error
	switch {
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		inv.Errors = append(inv.Errors, fmt.Sprintf("Investigation timed out after %s.", helpers.HumanDuration(e.cfg.InvestigationTimeout.Std())))
		finalErr = ctx.Err()
	case ctx.Err() != nil:
		inv.Errors = append(inv.Errors, "Investigation cancelled by operator (Ctrl+C).")
		finalErr = ctx.Err()
	case runCtx.Err() != nil:
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			inv.Errors = append(inv.Errors, fmt.Sprintf("Investigation timed out after %s.", helpers.HumanDuration(e.cfg.InvestigationTimeout.Std())))
		} else {
			inv.Errors = append(inv.Errors, "Investigation cancelled.")
		}
		finalErr = runCtx.Err()
	}
	inv.Summary = collectanalyzer.Summarize(inv)
	return inv, finalErr
}

func (e *Engine) runTask(ctx context.Context, invID string, task plannedTask, emit func(models.ProgressEvent), completed *atomic.Int64, total int) (out taskOutcome) {
	collector, ok := e.registry.Collector(task.Module)
	if !ok || !collector.Info().Enabled {
		return out
	}
	out.attempted = true
	started := time.Now().UTC()
	emit(models.ProgressEvent{
		Type: "task_started", Module: task.Module, Target: task.Target.Value, Stage: "start",
		Completed: int(completed.Load()), Total: total,
	})

	cctx := core.WithProgress(ctx, func(ev models.ProgressEvent) {
		if ev.Type == "" {
			ev.Type = "source"
		}
		ev.Module = task.Module
		ev.Target = task.Target.Value
		emit(ev)
	})
	res, err := safeCollect(cctx, collector, task.Target, task.Options)
	finished := time.Now().UTC()
	run := models.ModuleRun{
		Module: task.Module, Target: task.Target, StartedAt: started, FinishedAt: finished,
		DurationMS: finished.Sub(started).Milliseconds(), Status: "completed",
	}
	if res != nil {
		for _, sr := range res.Sources {
			if sr.Source == "" {
				continue
			}
			run.Sources = append(run.Sources, sr)
			if sr.Status != "skipped" {
				run.SourcesChecked++
			}
			if sourceProblem(sr.Status) {
				run.Status = "partial"
			}
		}
		run.Notes = append(run.Notes, res.Notes...)
		for _, ev := range res.Evidence {
			if ev.Module == "" {
				ev.Module = task.Module
			}
			if ev.Investigation == "" {
				ev.Investigation = invID
			}
			if ev.Target == "" {
				ev.Target = task.Target.Value
			}
			if ev.CollectedAt.IsZero() {
				ev.CollectedAt = finished
			}
			out.evidence = append(out.evidence, ev)
			run.Results++
		}
	}
	if err != nil {
		errText := helpers.Truncate(e.cfg.RedactError(err), 300)
		run.Errors = append(run.Errors, errText)
		switch {
		case errors.Is(err, context.DeadlineExceeded) || (ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)):
			run.Status = "timeout"
		case errors.Is(err, context.Canceled) || ctx.Err() != nil:
			run.Status = "cancelled"
		default:
			run.Status = "failed"
		}
	}
	out.run = run
	done := int(completed.Add(1))
	msg := ""
	if len(run.Errors) > 0 {
		msg = run.Errors[0]
	}
	emit(models.ProgressEvent{
		Type: "task_finished", Module: task.Module, Target: task.Target.Value, Status: run.Status,
		Completed: done, Total: total, Results: run.Results, Sources: run.SourcesChecked,
		DurationMS: run.DurationMS, Message: msg,
	})
	return out
}

func sourceProblem(status string) bool {
	switch strings.ToLower(status) {
	case "error", "blocked", "rate_limited", "uncertain", "timeout":
		return true
	}
	return false
}

func safeCollect(ctx context.Context, collector core.Collector, target models.Target, opts models.RunOptions) (res *models.ModuleResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			res = nil
			err = fmt.Errorf("module panicked: %v", r)
		}
	}()
	return collector.Collect(ctx, target, opts)
}
