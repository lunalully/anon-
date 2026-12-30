package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/internal/modules/correlation"
	"github.com/lunalully/anon-/pkg/models"
)

type fakeCollector struct {
	info models.ModuleInfo
	fn   func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error)
}

func (f *fakeCollector) Info() models.ModuleInfo { return f.info }
func (f *fakeCollector) Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
	if f.fn == nil {
		return &models.ModuleResult{}, nil
	}
	return f.fn(ctx, target, opts)
}

type catalogCollector struct {
	fakeCollector
	sites map[string]bool
}

func (c *catalogCollector) KnowsSite(name string) bool {
	for k := range c.sites {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func nilResultCollector(id string) core.Collector {
	return &fakeCollector{info: models.ModuleInfo{ID: id, Name: id, Enabled: true}}
}

func testRegistry() *core.Registry {
	reg := core.NewRegistry()
	cat := &catalogCollector{
		fakeCollector: fakeCollector{info: models.ModuleInfo{ID: "username", Name: "Username", Enabled: true}},
		sites:         map[string]bool{"reddit": true, "github": true},
	}
	_ = reg.RegisterCollector(cat)
	for _, id := range []string{"person", "email", "social", "github", "web"} {
		_ = reg.RegisterCollector(nilResultCollector(id))
	}
	return reg
}

func TestBuildPlanUsernameModes(t *testing.T) {
	cfg := config.Default()
	reg := testRegistry()

	p, err := buildPlan(cfg, reg, Request{Kind: "user", Query: "@Luna"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindUser || p.Query != "luna" {
		t.Errorf("plan header = %s %q", p.Kind, p.Query)
	}
	if got := taskModules(p.Tasks); got != "username,github,social" {
		t.Errorf("default user tasks = %s", got)
	}

	// Operator aliases are added as explicit targets with their own tasks.
	p, err = buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Also: []string{"luna_dev,lunax"}, Deep: false}})
	if err != nil {
		t.Fatal(err)
	}
	if got := taskModules(p.Tasks); got != "username,github,social,username,github,social,username,github,social" {
		t.Errorf("alias tasks = %s", got)
	}
	if len(p.Targets) != 3 || p.Targets[1].Origin != models.OriginOperator || p.Targets[1].Value != "luna_dev" || p.Targets[2].Value != "lunax" {
		t.Errorf("alias targets = %+v", p.Targets)
	}

	// Deep username: 1 primary * 4 modules + variations * (username + github).
	p, err = buildPlan(cfg, reg, Request{Kind: "user", Query: "luna_dev", Options: models.RunOptions{Deep: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Tasks) != 10 {
		t.Fatalf("deep user tasks = %d, want 10: %s", len(p.Tasks), taskModules(p.Tasks))
	}
	variations := 0
	for _, tk := range p.Tasks {
		if tk.Target.Origin == models.OriginVariation {
			variations++
			if tk.Options.Deep {
				t.Errorf("generated variation task should not be deep: %+v", tk)
			}
			if tk.Module != "username" && tk.Module != "github" {
				t.Errorf("unexpected variation module: %+v", tk)
			}
		}
		if tk.Target.Origin == models.OriginPrimary && !tk.Options.Deep {
			t.Errorf("primary deep task not deep: %+v", tk)
		}
	}
	if variations != 6 {
		t.Errorf("variation tasks = %d, want 6", variations)
	}
	if len(p.Notes) == 0 {
		t.Error("deep plan should include a scope note")
	}

	// Site filter: native aliases and manifest sites are partitioned.
	p, err = buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Sites: []string{"github"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := taskModules(p.Tasks); got != "github" || p.Tasks[0].Options.Sites != nil {
		t.Errorf("--site github tasks = %s %+v", got, p.Tasks)
	}
	p, err = buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Sites: []string{"gitlab,reddit"}, Deep: true}})
	if err != nil {
		t.Fatal(err)
	}
	if got := taskModules(p.Tasks); got != "social,username" {
		t.Errorf("--site gitlab,reddit tasks = %s", got)
	}
	if strings.Join(p.Tasks[0].Options.Sites, ",") != "gitlab" || strings.Join(p.Tasks[1].Options.Sites, ",") != "reddit" {
		t.Errorf("site partition wrong: %+v", p.Tasks)
	}
	if len(p.Targets) != 1 {
		t.Errorf("deep --site should not generate orthographic variations: %+v", p.Targets)
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Sites: []string{"nope"}}}); err == nil || !strings.Contains(err.Error(), "unknown site") {
		t.Errorf("unknown site err = %v", err)
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Also: []string{"bad!"}}}); err == nil {
		t.Errorf("invalid alias should fail")
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Workers: 65}}); err == nil {
		t.Errorf("workers > 64 should fail")
	}
}

func TestBuildPlanPersonEmailDeepAndDisabledModules(t *testing.T) {
	cfg := config.Default()
	reg := testRegistry()

	p, err := buildPlan(cfg, reg, Request{Kind: "person", Query: `"Luna Example"`})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindPerson || p.Query != "Luna Example" || taskModules(p.Tasks) != "person,web" {
		t.Errorf("normal person plan = %+v modules=%s", p, taskModules(p.Tasks))
	}
	p, err = buildPlan(cfg, reg, Request{Kind: "person", Query: "Luna Example", Options: models.RunOptions{Deep: true}})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindDeepPerson {
		t.Errorf("deep person kind = %s", p.Kind)
	}
	counts := map[string]int{}
	for _, tk := range p.Tasks {
		counts[tk.Module]++
		if tk.Target.Origin == models.OriginNameDerived && tk.Target.Type != models.TargetUsername {
			t.Errorf("derived handle target type = %s", tk.Target.Type)
		}
		if tk.Target.Origin == models.OriginNameDerived && tk.Options.Deep {
			t.Errorf("derived handle probing should use curated/non-deep mode: %+v", tk)
		}
	}
	if counts["person"] != 4 || counts["web"] != 4 || counts["github"] != 8 || counts["username"] != 8 {
		t.Errorf("deep person task counts = %v (total %d)", counts, len(p.Tasks))
	}
	if len(p.Targets) != 1+3+8 {
		t.Errorf("deep person targets = %d, want 12", len(p.Targets))
	}

	// Deep auto-detection.
	for query, wantKind := range map[string]string{
		"Luna Example":     KindDeepPerson,
		"luna_example":     KindDeepUser,
		"User@Example.com": KindDeepEmail,
	} {
		var opts models.RunOptions
		if query == "luna_example" {
			opts.Sites = []string{"github"}
		}
		dp, err := buildPlan(cfg, reg, Request{Kind: "deep", Query: query, Options: opts})
		if err != nil {
			t.Errorf("deep %q error: %v", query, err)
			continue
		}
		if dp.Kind != wantKind {
			t.Errorf("deep %q kind = %s, want %s", query, dp.Kind, wantKind)
		}
	}
	if dp, _ := buildPlan(cfg, reg, Request{Kind: "deep", Query: "User@Example.com"}); dp.Query != "user@example.com" || taskModules(dp.Tasks) != "email,web" {
		t.Errorf("deep email plan = %q %s", dp.Query, taskModules(dp.Tasks))
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "deep", Query: "Luna Example", Options: models.RunOptions{Sites: []string{"github"}}}); err == nil {
		t.Error("--site with person target should fail")
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "deep", Query: "luna", Options: models.RunOptions{Also: []string{"other"}}}); err == nil {
		t.Error("--also on auto-deep should fail with guidance")
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "person", Query: "Luna Example", Options: models.RunOptions{Also: []string{"x"}}}); err == nil {
		t.Error("--also on person should fail")
	}
	if _, err := buildPlan(cfg, reg, Request{Kind: "email", Query: "not-an-email"}); err == nil {
		t.Error("invalid email should fail")
	}

	// Dedicated commands require their module. Toggle the fake collector that
	// the registry actually holds (real modules read the live config pointer).
	cfg.Modules.GitHub.Enabled = false
	ghCollector, _ := reg.Collector("github")
	ghCollector.(*fakeCollector).info.Enabled = false
	if p, err := buildPlan(cfg, reg, Request{Kind: "github", Query: "luna"}); err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("github disabled error = %v (plan %+v)", err, p)
	}
	if p, err := buildPlan(cfg, reg, Request{Kind: "user", Query: "luna"}); err != nil {
		t.Errorf("user without github should still plan: %v", err)
	} else if got := taskModules(p.Tasks); got != "username,social" {
		t.Errorf("disabled github still planned: %s", got)
	}
	if p, err := buildPlan(cfg, reg, Request{Kind: "user", Query: "luna", Options: models.RunOptions{Sites: []string{"github"}}}); err == nil {
		t.Errorf("user with only disabled github site should have no tasks: %s", taskModules(p.Tasks))
	}
	if p, err := buildPlan(cfg, reg, Request{Kind: "deep", Query: "luna", Options: models.RunOptions{Sites: []string{"github"}}}); err == nil {
		t.Errorf("deep with only disabled github site should have no tasks: %s", taskModules(p.Tasks))
	}
}

func taskModules(tasks []plannedTask) string {
	ids := make([]string, 0, len(tasks))
	for _, t := range tasks {
		ids = append(ids, t.Module)
	}
	return strings.Join(ids, ",")
}

func TestEngineRunPartialFailureCorrelationAndProgress(t *testing.T) {
	cfg := config.Default()
	cfg.Workers = 4
	reg := core.NewRegistry()
	mkProfile := func(handle, source, url string) models.Evidence {
		return models.Evidence{
			Module: "username", Source: source, Kind: "profile", Label: source, Value: handle, URL: url,
			Confidence: models.ConfidenceHigh,
			Attributes: models.EvidenceAttributes{Query: handle, QueryOrigin: models.OriginPrimary, Username: handle, ProfileURL: url, Verification: "api"},
		}
	}
	usernameMod := &fakeCollector{
		info: models.ModuleInfo{ID: "username", Name: "Username", Enabled: true},
		fn: func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
			time.Sleep(15 * time.Millisecond)
			return &models.ModuleResult{
				Evidence: []models.Evidence{mkProfile(target.Value, "alpha", "https://alpha.example/"+target.Value)},
				Sources: []models.SourceRun{
					{Source: "alpha", Status: "ok", Results: 1},
					{Source: "beta", Status: "not_found"},
					{Source: "blocked", Status: "blocked", Note: "WAF"},
					{Source: "skip", Status: "skipped"},
				},
				Notes: []string{"username note"},
			}, nil
		},
	}
	githubMod := &fakeCollector{
		info: models.ModuleInfo{ID: "github", Name: "GitHub", Enabled: true},
		fn: func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
			time.Sleep(5 * time.Millisecond)
			return nil, errors.New("github API unavailable")
		},
	}
	socialMod := &fakeCollector{
		info: models.ModuleInfo{ID: "social", Name: "Social", Enabled: true},
		fn: func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
			return &models.ModuleResult{
				Evidence: []models.Evidence{mkProfile(target.Value, "socialapi", "https://social.example/"+target.Value)},
				Sources:  []models.SourceRun{{Source: "socialapi", Status: "ok", Results: 1}},
			}, nil
		},
	}
	_ = reg.RegisterCollector(usernameMod)
	_ = reg.RegisterCollector(githubMod)
	_ = reg.RegisterCollector(socialMod)
	// Also test that disabled modules are never executed.
	ranDisabled := atomic.Bool{}
	disabled := &fakeCollector{info: models.ModuleInfo{ID: "web", Name: "Web", Enabled: false}, fn: func(ctx context.Context, t models.Target, o models.RunOptions) (*models.ModuleResult, error) {
		ranDisabled.Store(true)
		return nil, nil
	}}
	_ = reg.RegisterCollector(disabled)
	// And panic recovery for a task that is only planned in deep mode via web?
	eng := New(cfg, reg, correlation.New(cfg), "test-version")

	var mu sync.Mutex
	var events []models.ProgressEvent
	inv, err := eng.Run(context.Background(), Request{Kind: "user", Query: "Luna"}, func(ev models.ProgressEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if inv == nil || inv.ANONVersion != "test-version" || inv.Kind != KindUser || inv.Query != "luna" {
		t.Fatalf("investigation header = %+v", inv)
	}
	if ranDisabled.Load() {
		t.Error("disabled module was executed")
	}
	if len(inv.ModuleRuns) != 3 {
		t.Fatalf("module runs = %d, want 3", len(inv.ModuleRuns))
	}
	// Plan order is username, github, social regardless of completion order.
	if inv.ModuleRuns[0].Module != "username" || inv.ModuleRuns[1].Module != "github" || inv.ModuleRuns[2].Module != "social" {
		t.Errorf("module run order = %s,%s,%s", inv.ModuleRuns[0].Module, inv.ModuleRuns[1].Module, inv.ModuleRuns[2].Module)
	}
	if inv.ModuleRuns[0].Status != "partial" || inv.ModuleRuns[0].SourcesChecked != 3 || inv.ModuleRuns[0].Results != 1 {
		t.Errorf("username run = %+v", inv.ModuleRuns[0])
	}
	if inv.ModuleRuns[1].Status != "failed" || len(inv.ModuleRuns[1].Errors) != 1 || !strings.Contains(inv.ModuleRuns[1].Errors[0], "unavailable") {
		t.Errorf("github run = %+v", inv.ModuleRuns[1])
	}
	if inv.ModuleRuns[2].Status != "completed" || inv.ModuleRuns[2].Results != 1 {
		t.Errorf("social run = %+v", inv.ModuleRuns[2])
	}
	if len(inv.Errors) != 1 || !strings.Contains(inv.Errors[0], "github") {
		t.Errorf("inv errors = %v", inv.Errors)
	}
	if len(inv.Evidence) != 2 || inv.Summary.Evidence != 2 || inv.Summary.UniqueProfiles != 2 || inv.Summary.SourcesChecked != 4 {
		t.Errorf("evidence/summary = %d %+v", len(inv.Evidence), inv.Summary)
	}
	for _, e := range inv.Evidence {
		if e.ID == "" || e.Investigation != inv.ID || e.Target != "luna" || e.CollectedAt.IsZero() {
			t.Errorf("evidence not annotated: %+v", e)
		}
	}
	if len(inv.Relationships) != 2 || inv.Summary.Potential != 2 || inv.Summary.Verified != 0 {
		t.Errorf("relationships = %+v summary=%+v", inv.Relationships, inv.Summary)
	}
	for _, r := range inv.Relationships {
		if r.Score != 55 || r.Status != models.RelationPotential {
			t.Errorf("relationship = %+v", r)
		}
	}
	// Progress: one planned, 3 started, 3 finished, in total order.
	planned, started, finished := 0, 0, 0
	for _, ev := range events {
		switch ev.Type {
		case "planned":
			planned++
			if ev.Total != 3 {
				t.Errorf("planned total = %d", ev.Total)
			}
		case "task_started":
			started++
		case "task_finished":
			finished++
			if ev.Completed < 1 || ev.Completed > 3 || ev.Total != 3 {
				t.Errorf("task_finished progress = %+v", ev)
			}
		}
	}
	if planned != 1 || started != 3 || finished != 3 {
		t.Errorf("events planned=%d started=%d finished=%d (total events %d)", planned, started, finished, len(events))
	}
}

func TestEngineCancellationAndTimeoutReturnPartial(t *testing.T) {
	cfg := config.Default()
	cfg.Workers = 1
	cfg.Modules.Username.MaxConcurrency = 1
	reg := core.NewRegistry()
	started := make(chan struct{})
	blocking := &fakeCollector{
		info: models.ModuleInfo{ID: "username", Name: "Username", Enabled: true},
		fn: func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
			close(started)
			<-ctx.Done()
			return &models.ModuleResult{Notes: []string{"interrupted"}}, ctx.Err()
		},
	}
	_ = reg.RegisterCollector(blocking)
	_ = reg.RegisterCollector(nilResultCollector("github"))
	_ = reg.RegisterCollector(nilResultCollector("social"))
	eng := New(cfg, reg, correlation.New(cfg), "test")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var inv *models.Investigation
	var err error
	go func() {
		inv, err = eng.Run(ctx, Request{Kind: "user", Query: "luna"}, nil)
		close(done)
	}()
	<-started
	cancel()
	<-done
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel err = %v", err)
	}
	if inv == nil {
		t.Fatal("cancelled run should return partial investigation")
	}
	if len(inv.ModuleRuns) != 1 || inv.ModuleRuns[0].Status != "cancelled" || len(inv.Errors) == 0 {
		t.Errorf("cancelled partial = %+v", inv.ModuleRuns)
	}
	joined := strings.Join(inv.Errors, " | ")
	if !strings.Contains(joined, "not started") || !strings.Contains(joined, "cancelled") {
		t.Errorf("cancellation errors = %v", inv.Errors)
	}

	// Timeout path: the module blocks until the investigation timeout fires.
	cfg2 := config.Default()
	cfg2.InvestigationTimeout = config.Duration(25 * time.Millisecond)
	cfg2.Timeout = config.Duration(10 * time.Millisecond)
	cfg2.Workers = 1
	reg2 := core.NewRegistry()
	slow := &fakeCollector{
		info: models.ModuleInfo{ID: "username", Name: "Username", Enabled: true},
		fn: func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
			<-ctx.Done()
			return &models.ModuleResult{}, ctx.Err()
		},
	}
	_ = reg2.RegisterCollector(slow)
	_ = reg2.RegisterCollector(nilResultCollector("github"))
	_ = reg2.RegisterCollector(nilResultCollector("social"))
	eng2 := New(cfg2, reg2, correlation.New(cfg2), "test")
	start := time.Now()
	inv, err = eng2.Run(context.Background(), Request{Kind: "user", Query: "luna"}, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("timeout took too long: %v", time.Since(start))
	}
	if inv == nil || len(inv.ModuleRuns) != 1 || inv.ModuleRuns[0].Status != "timeout" {
		t.Errorf("timeout partial = %+v", inv)
	}
	if !strings.Contains(strings.Join(inv.Errors, " "), "timed out") {
		t.Errorf("timeout errors = %v", inv.Errors)
	}
}

func TestSafeCollectRecoversPanic(t *testing.T) {
	panicking := &fakeCollector{
		info: models.ModuleInfo{ID: "boom", Name: "Boom", Enabled: true},
		fn: func(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error) {
			panic("kaboom")
		},
	}
	res, err := safeCollect(context.Background(), panicking, models.Target{Type: models.TargetUsername, Value: "x"}, models.RunOptions{})
	if err == nil || !strings.Contains(err.Error(), "panicked") || res != nil {
		t.Errorf("panic recovery = %+v %v", res, err)
	}
}

func TestEngineValidate(t *testing.T) {
	cfg := config.Default()
	eng := New(cfg, testRegistry(), correlation.New(cfg), "test")
	if err := eng.Validate(Request{Kind: "user", Query: "luna"}); err != nil {
		t.Errorf("valid request rejected: %v", err)
	}
	if err := eng.Validate(Request{Kind: "user", Query: "luna", Options: models.RunOptions{Sites: []string{"unknown-site"}}}); err == nil {
		t.Error("unknown site accepted")
	}
	if err := eng.Validate(Request{Kind: "email", Query: "bad"}); err == nil {
		t.Error("invalid email accepted")
	}
}
