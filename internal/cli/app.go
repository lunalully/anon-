// Package cli wires ANON's modules, engine, configuration, persistence,
// reporting and terminal UI into the `anon` command-line application.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/lunalully/anon-/internal/collectors"
	"github.com/lunalully/anon-/internal/config"
	"github.com/lunalully/anon-/internal/core"
	"github.com/lunalully/anon-/internal/database"
	"github.com/lunalully/anon-/internal/engine"
	"github.com/lunalully/anon-/internal/modules/correlation"
	"github.com/lunalully/anon-/internal/modules/email"
	"github.com/lunalully/anon-/internal/modules/github"
	"github.com/lunalully/anon-/internal/modules/person"
	"github.com/lunalully/anon-/internal/modules/social"
	"github.com/lunalully/anon-/internal/modules/username"
	"github.com/lunalully/anon-/internal/modules/web"
	"github.com/lunalully/anon-/internal/terminal"
)

// Version is the ANON release version reported by the binary.
const Version = "1.0.3"

// ExitError carries a process exit code and an optional user-facing error.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

func (e *ExitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// App holds one CLI process's state. Configuration and the database are
// opened lazily so `anon config` and `anon update` work even if storage is
// temporarily unavailable.
type App struct {
	version string
	out     io.Writer
	errOut  io.Writer

	configPath string
	noColor    bool

	interactive bool

	cfg      *config.Config
	db       *database.DB
	client   *collectors.Client
	registry *core.Registry
	analyzer *correlation.Engine
	engine   *engine.Engine
	ui       *terminal.UI

	// sessionReader is shared across nested interactive prompts.
	sessionReader *interactiveSession
}

// New creates the ANON CLI application.
func New(version string) *App {
	if version == "" {
		version = Version
	}
	return &App{version: version, out: os.Stdout, errOut: os.Stderr}
}

func (a *App) effectiveConfigPath() string {
	if strings.TrimSpace(a.configPath) != "" {
		return config.ResolvePath(a.configPath)
	}
	return config.DefaultConfigPath()
}

func (a *App) newUI() *terminal.UI {
	if a.cfg == nil {
		return terminal.NewUI(a.out, a.errOut, terminal.Options{Color: false, Animations: false, Spinner: false, Language: "en"})
	}
	return terminal.NewUI(a.out, a.errOut, terminal.Options{
		Color:       a.cfg.UI.Color && !a.noColor,
		Animations:  a.cfg.UI.Animations,
		Spinner:     a.cfg.UI.Spinner,
		Compact:     a.cfg.UI.Compact,
		Language:    a.cfg.Language,
		Interactive: a.interactive,
	})
}

// ensureInit lazily loads configuration, opens SQLite, builds the module
// registry and engine, and prepares the terminal UI.
func (a *App) ensureInit() error {
	if a.engine != nil {
		return nil
	}
	cfg, err := config.Load(a.effectiveConfigPath())
	if err != nil {
		return err
	}
	db, err := database.Open(cfg.Storage.Database)
	if err != nil {
		return err
	}
	cleanupDB := true
	defer func() {
		if cleanupDB {
			_ = db.Close()
		}
	}()

	var cache collectors.CacheStore
	if cfg.Cache.Enabled {
		cache = db
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = db.PruneCache(ctx, cfg.Cache.MaxEntries)
		cancel()
	}
	client := collectors.NewClient(cache, cfg.Cache.TTL.Std(), cfg.Timeout.Std())

	reg := core.NewRegistry()
	usernameMod, err := username.New(cfg, client)
	if err != nil {
		return err
	}
	personMod, err := person.New(cfg, client)
	if err != nil {
		return err
	}
	emailMod, err := email.New(cfg, client)
	if err != nil {
		return err
	}
	socialMod, err := social.New(cfg, client)
	if err != nil {
		return err
	}
	githubMod, err := github.New(cfg, client)
	if err != nil {
		return err
	}
	webMod, err := web.New(cfg, client)
	if err != nil {
		return err
	}
	for _, c := range []core.Collector{usernameMod, personMod, emailMod, socialMod, githubMod, webMod} {
		if err := reg.RegisterCollector(c); err != nil {
			return err
		}
	}
	corr := correlation.New(cfg)
	if err := reg.RegisterAnalyzer(corr); err != nil {
		return err
	}
	eng := engine.New(cfg, reg, corr, a.version)
	ui := terminal.NewUI(a.out, a.errOut, terminal.Options{
		Color:       cfg.UI.Color && !a.noColor,
		Animations:  cfg.UI.Animations,
		Spinner:     cfg.UI.Spinner,
		Compact:     cfg.UI.Compact,
		Language:    cfg.Language,
		Interactive: a.interactive,
	})

	a.cfg, a.db, a.client, a.registry, a.analyzer, a.engine, a.ui = cfg, db, client, reg, corr, eng, ui
	cleanupDB = false
	return nil
}

// reload re-reads configuration and rebuilds runtime objects (used after
// interactive module toggles).
func (a *App) reload() error {
	if a.db != nil {
		_ = a.db.Close()
	}
	a.cfg, a.db, a.client, a.registry, a.analyzer, a.engine, a.ui = nil, nil, nil, nil, nil, nil, nil
	return a.ensureInit()
}

// Close releases the database handle.
func (a *App) Close() {
	if a.db != nil {
		_ = a.db.Close()
		a.db = nil
	}
}

func (a *App) printErrorTo(w io.Writer, err error) {
	if err == nil {
		return
	}
	msg := err.Error()
	if a.cfg != nil {
		msg = a.cfg.RedactError(err)
	}
	if a.ui != nil && a.ui.Color {
		fmt.Fprintf(w, "%s %s %s\n", "\x1b[38;2;77;255;136m!", "\x1b[1merror\x1b[0m", "\x1b[38;2;216;245;226m"+msg+"\x1b[0m")
		return
	}
	fmt.Fprintf(w, "anon: %s\n", msg)
}

// Execute runs the CLI with args and returns a process exit code.
func (a *App) Execute(args []string) int {
	root := a.newRootCommand()
	root.SetArgs(args)
	root.SetOut(a.out)
	root.SetErr(a.errOut)
	err := root.Execute()
	a.Close()
	if err == nil {
		return 0
	}
	var ee *ExitError
	if errors.As(err, &ee) {
		if ee.Err != nil {
			a.printErrorTo(a.errOut, ee.Err)
		}
		if ee.Code == 0 {
			return 1
		}
		return ee.Code
	}
	a.printErrorTo(a.errOut, err)
	return 1
}

// loadConfigLight loads configuration without opening the database or building
// modules. Used by config/update commands.
func (a *App) loadConfigLight() (*config.Config, error) {
	return config.Load(a.effectiveConfigPath())
}
