# Development Guide

## Prerequisites

- **Go 1.26+** (module declares `go 1.26.0`; developed/verified with Go 1.27.5).
- `make`, `git`; `jq`, `curl` only for optional scripts (`scripts/update_sherlock_data.sh`).
- No C compiler, Python runtime or external OSINT tools are required. SQLite is
  pure Go (`modernc.org/sqlite`).

## Repository layout

See [`ARCHITECTURE.md`](ARCHITECTURE.md) and the tree in the README.

## Build and quality commands

```bash
make build        # CGO_ENABLED=0 go build -trimpath -ldflags ... -o bin/anon ./cmd/anon
make test         # go test ./...
make race         # go test -race ./...
make vet          # go vet ./...
make fmt          # gofmt -w cmd internal pkg data tests
make check        # fmt + vet + test
make smoke        # build + scripts/smoke_test.sh (offline CLI checks)
make bench        # correlation benchmark with allocations
make install      # go install into GOBIN/GOPATH/bin
make clean
```

CI (`.github/workflows/ci.yml`) checks `gofmt -l`, `go vet`, `go test -race`,
a reproducible-flagged build and the smoke script.

### Version injection

`cmd/anon/main.go` declares `var version = cli.Version` (`1.0.2`). `Makefile`
injects `-X main.version=$(VERSION)`; override with `make build VERSION=1.0.1`.
`anon version` and `--version` report the injected value. Keep `CHANGELOG.md`
and the README/LDFLAGS version aligned on release.

## Testing strategy

- **Unit tests** per package (normalizer, config, helpers, parser, fingerprint,
  collectors, each module, analyzer, database, reporting, terminal).
- **Fake-server tests**: `httptest` servers cover GitHub API, search providers,
  Wikipedia/Wikidata, Hacker News/GitLab/Keybase, Gravatar, HIBP, commit search
  and username rule evaluation including WAF/redirect/negative-control paths.
  No network is required for `go test ./...`.
- **Engine tests**: planner branches, site partition, invalid inputs, disabled
  modules, partial failures, progress events, cancellation, timeout and panic
  recovery, deterministic plan-order aggregation.
- **Black-box integration tests** (`tests/integration_test.go`): build the real
  binary, run `config`, `modules`, `analyze`, `report`, interactive mode and
  invalid-input checks against temporary storage with fixtures.
- **Smoke script** (`scripts/smoke_test.sh`): quick sanity check for a compiled
  binary.

When adding tests:

- Prefer deterministic synchronization (channels) over sleeps; the few timing
  tests use short bounded durations.
- Never use real API keys or live network calls in tests.
- Use `t.TempDir()`, `t.Setenv()` and clear relevant env vars when testing config.

## Adding a collector module

1. Create `internal/modules/<id>/` with `Module` implementing `core.Collector`:
   - `Info() models.ModuleInfo` reads `Enabled` from the shared config pointer
     (so module toggles work without engine changes);
   - `Collect(ctx, target, opts)` validates target type, honors `ctx`, bounds
     fan-out using `cfg.Modules.<X>.MaxConcurrency`, emits progress via
     `core.EmitProgress`, and returns `ModuleResult{Evidence, Sources, Notes}`.
     Per-source failures belong in `SourceRun`; only task-level failures are
     returned as `error`.
2. Put shared HTTP/API logic in `internal/collectors` (use the shared `Client` so
   cache, rate limits, timeouts, headers and error sanitization apply). Never add
   auth headers to cacheable requests; the client detects sensitive headers.
3. Add config fields in `internal/config/config.go` with defaults, validation and
   `configs/config.example.yaml`; update `docs/CONFIGURATION.md`.
4. Register the collector in `internal/cli/app.go` (`ensureInit`), and add
   planning rules in `internal/engine/planner.go` if it needs a new workflow or
   flag. Optional `core.SiteCatalog` lets the planner validate site names.
5. Emit `models.Evidence` with stable fields, confidence, reasons, limitations in
   notes and structured `Attributes` needed by correlation.
6. Add fake-server unit tests (success, empty/not-found, blocked/rate-limited,
   error mapping, target validation, cancellation) and update docs.

No changes to `internal/engine/engine.go` are needed for a new collector.

## Adding an analyzer or changing correlation

- Implement `core.Analyzer` and register it in the composition root; the engine
  calls the registered analyzer after evidence annotation. v1.0.x uses the
  correlation engine as the analyzer.
- Factor changes require updating the constants and `factorTable` in
  `internal/modules/correlation/engine.go`, `TestPublishedFactorWeights`,
  `docs/CONFIDENCE.md`, and `CHANGELOG.md` (analytical behavior change).
- Keep scoring deterministic and evidence IDs stable. Edges below 25 are dropped;
  `VERIFIED` requires score ≥ 75 and a direct factor.

## Refreshing the embedded manifest

```bash
./scripts/update_sherlock_data.sh
# review diff, update data/SNAPSHOT.md and README counts if changed
go test ./...
```

The script resolves the latest commit touching
`sherlock_project/resources/data.json`, downloads that exact revision and the
license, validates JSON/site count and updates `data/embed.go` constants. Commit
the data, license and metadata together. Never fetch a live manifest at runtime.

## Interactive/free-form testing

`App.runInteractive` reads from a single `bufio.Reader` shared with nested
prompts. Free-form commands are executed by constructing a fresh Cobra tree bound
to the same `App`. When changing commands, test both one-shot and free-form paths
(or run the interactive integration test). Non-TTY prompt output adds a newline
after reading so piped transcripts remain readable.

## Reporting changes

- Reports are intentionally a **simple list**: `SimpleFindings` produces
  `{name, link}` entries (filtered, deduplicated, sorted) and all four report
  formats render only that list. Do not add summaries, correlations, factors or
  audit sections to `RenderHTML`/`RenderText`/`RenderCSV`/`RenderJSON`.
- HTML uses `html/template` autoescaping and `simpleHTMLFuncs.safeURL`; never
  switch to raw string concatenation for report content.
- Keep HTML self-contained (no external fonts/scripts/CDNs/JS).
- JSON report shape: `{"target": "...", "results": [{"name": "...", "link": "..."}]}`.
- CSV has exactly two columns: `name,link`.
- The full portable investigation (`RenderPortableJSON` / `ExportJSON`) is
  separate and must stay compatible with `LoadInvestigationFile` and `analyze`.
- Reports/exports must be atomic, `0600`, directories `0700`.

## Database migrations

`PRAGMA user_version` currently is `1` (schema in `internal/database/database.go`).
For a schema change, increment the version, add an idempotent migration path in
`migrate`, and add round-trip tests for old/new shapes. `Open` rejects databases
newer than the binary supports. The v1 evidence table uses composite primary key
`(investigation_id, id)` so deterministic evidence IDs can repeat across runs.

## Release checklist

1. Update `cli.Version` (`internal/cli/app.go`), the `VERSION` default in
   `Makefile`, and `CHANGELOG.md`.
2. `make check && make race && make smoke && make build`.
3. `go mod tidy && go mod verify`; review `go.sum`/third-party notices.
4. Optionally cross-build binaries, e.g.
   `GOOS=linux GOARCH=amd64 make build`, `GOOS=darwin GOARCH=arm64 ...`,
   `GOOS=windows GOARCH=amd64 ...`; checksums.
5. Tag (`v1.0.x`), push, create a GitHub Release with assets. `anon update`
   reads `/releases/latest`; private repositories require a token for the check.
6. Verify clean checkout build and `scripts/smoke_test.sh`.

## Out of scope for v1.0.x

Explicitly not implemented (do not present as functional):

- PDF report output, GUI/web dashboard, Maltego/SpiderFoot export adapters.
- Automatic binary self-update.
- Account enumeration/password recovery/credential lookup.
- Automatic browser automation, CAPTCHA solving, proxy rotation or scraping.
- Repository cloning/secret scanning.
- Bulk multi-target scheduling beyond `--also`/derived names.
- Compact-mode renderer implementation (the `ui.compact` setting is parsed and
  validated but currently reserved).
