package engine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/internal/normalizer"
	"github.com/lunalully/anon-/pkg/helpers"
	"github.com/lunalully/anon-/pkg/models"
)

// Investigation kinds. Deep investigations record their auto-detected type so
// correlation can use the right root semantics while preserving intent.
const (
	KindUser       = "user"
	KindPerson     = "person"
	KindEmail      = "email"
	KindSocial     = "social"
	KindGitHub     = "github"
	KindDeepUser   = "deep_user"
	KindDeepPerson = "deep_person"
	KindDeepEmail  = "deep_email"
)

// Request is one operator investigation request.
type Request struct {
	Kind    string
	Query   string
	Options models.RunOptions
}

type plannedTask struct {
	Module  string
	Target  models.Target
	Options models.RunOptions
}

type plan struct {
	Kind    string
	Query   string
	Targets []models.Target
	Tasks   []plannedTask
	Options models.RunOptions
	Notes   []string
}

var nativeSiteAliases = map[string]string{
	"github": "github", "gitlab": "gitlab", "hackernews": "hackernews", "hacker news": "hackernews",
	"hacker-news": "hackernews", "keybase": "keybase",
}

type sitePartition struct {
	Requested bool
	GitHub    bool
	Social    []string
	Dataset   []string
}

func (p *plan) addTask(reg *core.Registry, module string, target models.Target, opts models.RunOptions) {
	c, ok := reg.Collector(module)
	if !ok || !c.Info().Enabled {
		return
	}
	// Defensive copy of site slices and a unique task key.
	opts.Sites = append([]string(nil), opts.Sites...)
	p.Tasks = append(p.Tasks, plannedTask{Module: module, Target: target, Options: opts})
}

func (p *plan) addTarget(t models.Target, seen map[string]bool) {
	key := string(t.Type) + "|" + strings.ToLower(t.Value) + "|" + t.Origin
	if seen[key] {
		return
	}
	seen[key] = true
	p.Targets = append(p.Targets, t)
}

func normalizeSiteList(raw []string) []string {
	var out []string
	for _, group := range raw {
		for _, part := range strings.Split(group, ",") {
			part = strings.ToLower(strings.TrimSpace(part))
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return helpers.UniqueStrings(out)
}

func partitionSites(raw []string, reg *core.Registry) (sitePartition, error) {
	sites := normalizeSiteList(raw)
	if len(sites) == 0 {
		return sitePartition{}, nil
	}
	part := sitePartition{Requested: true}
	catalog, _ := reg.Collector("username")
	cat, _ := catalog.(core.SiteCatalog)
	for _, s := range sites {
		if canonical, ok := nativeSiteAliases[s]; ok {
			switch canonical {
			case "github":
				part.GitHub = true
			default:
				part.Social = append(part.Social, canonical)
			}
			continue
		}
		if cat != nil && cat.KnowsSite(s) {
			part.Dataset = append(part.Dataset, s)
			continue
		}
		return sitePartition{}, fmt.Errorf("unknown site %q (use a Sherlock-manifest site name, or github, gitlab, hackernews, keybase)", s)
	}
	part.Social = helpers.UniqueStrings(part.Social)
	part.Dataset = helpers.UniqueStrings(part.Dataset)
	return part, nil
}

func enabledCollector(reg *core.Registry, id string) bool {
	c, ok := reg.Collector(id)
	return ok && c.Info().Enabled
}

func requireCollector(reg *core.Registry, id, label string) error {
	c, ok := reg.Collector(id)
	if !ok || !c.Info().Enabled {
		return fmt.Errorf("%s module is disabled or unavailable; enable it with: anon modules enable %s", label, id)
	}
	return nil
}

func normalizeRunOptions(cfg *config.Config, opts models.RunOptions) (models.RunOptions, error) {
	opts.Sites = normalizeSiteList(opts.Sites)
	also, err := normalizer.ParseAlso(opts.Also)
	if err != nil {
		return opts, err
	}
	opts.Also = also
	if opts.Workers == 0 {
		opts.Workers = cfg.Workers
	}
	if opts.Workers < 1 || opts.Workers > 64 {
		return opts, errors.New("workers must be between 1 and 64")
	}
	return opts, nil
}

// buildPlan validates the request and constructs an ordered task plan. The
// planner never performs network requests.
func buildPlan(cfg *config.Config, reg *core.Registry, req Request) (*plan, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	query := strings.TrimSpace(req.Query)
	if kind == "" {
		return nil, errors.New("investigation kind is required")
	}
	if query == "" {
		return nil, errors.New("target is required")
	}
	opts, err := normalizeRunOptions(cfg, req.Options)
	if err != nil {
		return nil, err
	}
	p := &plan{Options: opts}
	seenTargets := map[string]bool{}
	seenTasks := map[string]bool{}
	addTask := func(module string, target models.Target, taskOpts models.RunOptions) {
		key := module + "|" + string(target.Type) + "|" + strings.ToLower(target.Value) + "|" + fmt.Sprint(taskOpts.Deep) + "|" + strings.Join(taskOpts.Sites, ",")
		if seenTasks[key] {
			return
		}
		seenTasks[key] = true
		p.addTask(reg, module, target, taskOpts)
	}

	switch kind {
	case KindUser:
		p.Kind = KindUser
		if err := planUsernameTargets(cfg, reg, p, query, opts, addTask, seenTargets); err != nil {
			return nil, err
		}
	case KindGitHub:
		if len(opts.Sites) > 0 {
			return nil, errors.New("--site is only supported for username and deep investigations")
		}
		if len(opts.Also) > 0 {
			return nil, errors.New("--also is only supported for username investigations")
		}
		if err := requireCollector(reg, "github", "GitHub"); err != nil {
			return nil, err
		}
		u, err := normalizer.NormalizeUsername(query)
		if err != nil {
			return nil, err
		}
		p.Kind, p.Query = KindGitHub, u
		t := models.Target{Type: models.TargetUsername, Value: u, Origin: models.OriginPrimary, Parent: u}
		p.addTarget(t, seenTargets)
		addTask("github", t, models.RunOptions{Deep: opts.Deep, Workers: opts.Workers})
	case KindSocial:
		if len(opts.Sites) > 0 {
			return nil, errors.New("--site is only supported for username and deep investigations")
		}
		if len(opts.Also) > 0 {
			return nil, errors.New("--also is only supported for username investigations")
		}
		if err := requireCollector(reg, "social", "Social"); err != nil {
			return nil, err
		}
		u, err := normalizer.NormalizeUsername(query)
		if err != nil {
			return nil, err
		}
		p.Kind, p.Query = KindSocial, u
		t := models.Target{Type: models.TargetUsername, Value: u, Origin: models.OriginPrimary, Parent: u}
		p.addTarget(t, seenTargets)
		addTask("social", t, models.RunOptions{Deep: opts.Deep, Workers: opts.Workers})
	case KindPerson:
		if err := planPerson(cfg, reg, p, query, opts.Deep, opts, addTask, seenTargets); err != nil {
			return nil, err
		}
	case KindEmail:
		if err := planEmail(cfg, reg, p, query, opts.Deep, opts, addTask, seenTargets); err != nil {
			return nil, err
		}
	case "deep":
		if len(opts.Sites) > 0 {
			// Site filters are only meaningful for username-shaped deep targets.
			if _, e := normalizer.NormalizeEmail(query); e == nil {
				return nil, errors.New("--site is not supported for email targets")
			}
			if looksLikePersonName(query) {
				return nil, errors.New("--site is not supported for person targets; use anon user --deep --site ... instead")
			}
		}
		switch {
		case isEmail(query):
			if err := planEmail(cfg, reg, p, query, true, opts, addTask, seenTargets); err != nil {
				return nil, err
			}
		case looksLikePersonName(query):
			if err := planPerson(cfg, reg, p, query, true, opts, addTask, seenTargets); err != nil {
				return nil, err
			}
		default:
			if len(opts.Also) > 0 {
				return nil, errors.New("--also is not supported with an auto-detected deep username; use: anon user <name> --deep --also ...")
			}
			if err := planUsernameTargets(cfg, reg, p, query, opts, addTask, seenTargets); err != nil {
				return nil, err
			}
			p.Kind = KindDeepUser
		}
	case "deep_user":
		if err := planUsernameTargets(cfg, reg, p, query, opts, addTask, seenTargets); err != nil {
			return nil, err
		}
		p.Kind = KindDeepUser
	case "deep_person":
		if err := planPerson(cfg, reg, p, query, true, opts, addTask, seenTargets); err != nil {
			return nil, err
		}
	case "deep_email":
		if err := planEmail(cfg, reg, p, query, true, opts, addTask, seenTargets); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown investigation kind %q", req.Kind)
	}

	if len(p.Tasks) == 0 {
		return nil, errors.New("no enabled collection modules match this request; check `anon modules` and your configuration")
	}
	return p, nil
}

func isEmail(q string) bool {
	_, err := normalizer.NormalizeEmail(q)
	return err == nil
}

func looksLikePersonName(q string) bool {
	if strings.HasPrefix(strings.TrimSpace(q), "@") {
		return false
	}
	clean := normalizer.CleanPersonName(q)
	if strings.ContainsAny(clean, " \t") {
		return len(normalizer.NameTokens(clean)) >= 2
	}
	return false
}

func planUsernameTargets(cfg *config.Config, reg *core.Registry, p *plan, query string, opts models.RunOptions, addTask func(string, models.Target, models.RunOptions), seenTargets map[string]bool) error {
	primary, err := normalizer.NormalizeUsername(query)
	if err != nil {
		return err
	}
	if len(opts.Also) > 10 {
		return errors.New("too many alternate usernames (maximum 10)")
	}
	aliases := make([]string, 0, len(opts.Also))
	for _, a := range opts.Also {
		if a != primary {
			aliases = append(aliases, a)
		}
	}
	part, err := partitionSites(opts.Sites, reg)
	if err != nil {
		return err
	}
	p.Query = primary

	type userTarget struct {
		target models.Target
		deep   bool
	}
	targets := []userTarget{{target: models.Target{Type: models.TargetUsername, Value: primary, Origin: models.OriginPrimary, Parent: primary}, deep: opts.Deep}}
	for _, a := range aliases {
		targets = append(targets, userTarget{target: models.Target{Type: models.TargetUsername, Value: a, Origin: models.OriginOperator, Parent: primary}, deep: opts.Deep})
	}
	// Orthographic variations are generated only in unrestricted deep mode.
	// They probe the curated/API surface, not every deep site, to bound volume.
	if opts.Deep && !part.Requested {
		generated := 0
		for _, v := range normalizer.UsernameVariations(primary, 8) {
			if v == primary || generated >= 4 {
				continue
			}
			dup := false
			for _, a := range aliases {
				if a == v {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
			generated++
			targets = append(targets, userTarget{target: models.Target{Type: models.TargetUsername, Value: v, Origin: models.OriginVariation, Parent: primary}, deep: false})
		}
	}

	for i, ut := range targets {
		t := ut.target
		p.addTarget(t, seenTargets)
		deep := ut.deep
		isGenerated := t.Origin == models.OriginVariation
		if part.Requested {
			if part.GitHub {
				addTask("github", t, models.RunOptions{Deep: deep, Workers: opts.Workers})
			}
			if len(part.Social) > 0 {
				addTask("social", t, models.RunOptions{Deep: deep, Sites: part.Social, Workers: opts.Workers})
			}
			if len(part.Dataset) > 0 {
				addTask("username", t, models.RunOptions{Deep: deep, Sites: part.Dataset, Workers: opts.Workers})
			}
			continue
		}
		addTask("username", t, models.RunOptions{Deep: deep, Workers: opts.Workers})
		if isGenerated {
			addTask("github", t, models.RunOptions{Deep: false, Workers: opts.Workers})
			continue
		}
		addTask("github", t, models.RunOptions{Deep: deep, Workers: opts.Workers})
		if i == 0 || t.Origin == models.OriginOperator {
			addTask("social", t, models.RunOptions{Deep: deep, Workers: opts.Workers})
			if opts.Deep {
				addTask("web", t, models.RunOptions{Deep: true, Workers: opts.Workers})
			}
		}
	}
	if !part.Requested && opts.Deep {
		p.Notes = append(p.Notes, "Deep username mode: all compatible manifest sites for explicit handles; generated orthographic variations use curated web sites, GitHub and social APIs where applicable. Web search applies to explicit handles.")
	} else if opts.Deep {
		p.Notes = append(p.Notes, "Deep mode with --site: only the selected site(s) were probed; orthographic variations and web search were not generated.")
	}
	return nil
}

func planPerson(cfg *config.Config, reg *core.Registry, p *plan, query string, deep bool, opts models.RunOptions, addTask func(string, models.Target, models.RunOptions), seenTargets map[string]bool) error {
	if len(opts.Sites) > 0 {
		return errors.New("--site is only supported for username investigations (use `anon user <name> --deep --site ...`)")
	}
	if len(opts.Also) > 0 {
		return errors.New("--also is only supported for username investigations")
	}
	name := normalizer.CleanPersonName(query)
	if name == "" || len(normalizer.NameTokens(name)) == 0 {
		return errors.New("person name is empty")
	}
	if err := requireCollector(reg, "person", "Person"); err != nil {
		return err
	}
	if deep {
		p.Kind = KindDeepPerson
	} else {
		p.Kind = KindPerson
	}
	p.Query = name
	primary := models.Target{Type: models.TargetPerson, Value: name, Origin: models.OriginPrimary, Parent: name}
	p.addTarget(primary, seenTargets)
	addTask("person", primary, models.RunOptions{Deep: deep, Workers: opts.Workers})
	addTask("web", primary, models.RunOptions{Deep: deep, Workers: opts.Workers})
	if !deep {
		return nil
	}

	variants := normalizer.NameVariations(name, true)
	if len(variants) > 5 {
		variants = variants[:5]
	}
	for _, v := range variants {
		t := models.Target{Type: models.TargetPerson, Value: v.Value, Origin: models.OriginNameVariant, Parent: name}
		p.addTarget(t, seenTargets)
		addTask("person", t, models.RunOptions{Deep: true, Workers: opts.Workers})
		addTask("web", t, models.RunOptions{Deep: true, Workers: opts.Workers})
	}
	handles := normalizer.DeriveHandles(name, true)
	if len(handles) > 8 {
		handles = handles[:8]
	}
	for _, h := range handles {
		t := models.Target{Type: models.TargetUsername, Value: h, Origin: models.OriginNameDerived, Parent: name}
		p.addTarget(t, seenTargets)
		addTask("github", t, models.RunOptions{Deep: false, Workers: opts.Workers})
		// Only curated dataset sites, never all 500+ sites, for derived handles.
		addTask("username", t, models.RunOptions{Deep: false, Workers: opts.Workers})
	}
	p.Notes = append(p.Notes,
		fmt.Sprintf("Deep person mode: %d name variant(s) and %d name-derived handle candidate(s) added as exploratory pivots.", len(variants), len(handles)),
		"Name-derived handles are heuristics and may belong to unrelated people; correlations apply explicit penalties and limitations.",
	)
	return nil
}

func planEmail(cfg *config.Config, reg *core.Registry, p *plan, query string, deep bool, opts models.RunOptions, addTask func(string, models.Target, models.RunOptions), seenTargets map[string]bool) error {
	if len(opts.Sites) > 0 {
		return errors.New("--site is only supported for username investigations")
	}
	if len(opts.Also) > 0 {
		return errors.New("--also is only supported for username investigations")
	}
	parts, err := normalizer.NormalizeEmail(query)
	if err != nil {
		return err
	}
	if err := requireCollector(reg, "email", "Email"); err != nil {
		return err
	}
	if deep {
		p.Kind = KindDeepEmail
	} else {
		p.Kind = KindEmail
	}
	p.Query = parts.Normalized
	t := models.Target{Type: models.TargetEmail, Value: parts.Normalized, Origin: models.OriginPrimary, Parent: parts.Normalized}
	p.addTarget(t, seenTargets)
	addTask("email", t, models.RunOptions{Deep: deep, Workers: opts.Workers})
	addTask("web", t, models.RunOptions{Deep: deep, Workers: opts.Workers})
	if deep {
		p.Notes = append(p.Notes, "Deep email mode uses the same non-invasive public sources; email account enumeration is intentionally never performed.")
	}
	return nil
}
