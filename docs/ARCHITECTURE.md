# Architecture

ANON is organized around a small core and pluggable collectors/analyzers. The core
never imports concrete modules; the CLI/app composition root registers modules in
`internal/cli/app.go`.

## 1. Layers

```text
cmd/anon/main.go
      │
internal/cli ────────────── terminal (palette, banner, table, Live)
      │
internal/engine ── core (Collector/Analyzer contracts, Registry, progress ctx)
      │        │
      │        ├── internal/modules/username  (native rule engine + negative controls)
      │        ├── internal/modules/person
      │        ├── internal/modules/email
      │        ├── internal/modules/social
      │        ├── internal/modules/github
      │        ├── internal/modules/web
      │        └── internal/modules/correlation (Analyzer)
      │
      ├── collectors (shared HTTP client, host limiter, cache adapter, GitHub + search clients)
      ├── config     (YAML + env + validation + secret masking)
      ├── database   (SQLite persistence + cache store)
      ├── analyzer   (dedupe, annotation, summary, diff)
      └── reporting  (HTML, JSON, TXT, CSV)

internal/normalizer, internal/fingerprint, internal/parser, pkg/models, pkg/helpers
```

| Package | Responsibility |
|---|---|
| `internal/core` | `Collector` and `Analyzer` interfaces, `Registry`, `SiteCatalog`, progress callback via context. No network/storage imports. |
| `internal/engine` | Planner (`planner.go`) and concurrent runner (`engine.go`). Owns task lifecycle, timeouts, panic recovery, partial results, annotation and analyzer invocation. |
| `internal/collectors` | Polite HTTP client (bounded bodies, timeouts, redirect policy, per-host limiter, cache), official GitHub REST client, permitted search API clients. |
| `internal/modules/*` | One package per module; each owns its source-specific parsing and evidence construction. |
| `internal/analyzer` | Post-collection deterministic helpers shared by engine, CLI and reports. |
| `internal/database` | SQLite schema/migrations, investigation persistence, cache store. |
| `internal/reporting` | Simple HTML/JSON/TXT/CSV list renderers plus portable export/loading. |
| `internal/cli` | Cobra command tree, lazy app initialization, interactive session, output rendering, update check. |
| `internal/terminal` | Green truecolor palette, custom ASCII banner, tables with width handling, spinner/progress `Live`, i18n helper (`en`/`pt-BR`). |
| `pkg/models` | Shared JSON/YAML-facing data contracts. |
| `pkg/helpers` | Small dependency-free utilities (IDs, hashing, redaction, truncation, URL helpers). |
| `data` | Embedded pinned Sherlock manifest + license/provenance. |

## 2. Module contracts

```go
type Collector interface {
    Info() models.ModuleInfo
    Collect(ctx context.Context, target models.Target, opts models.RunOptions) (*models.ModuleResult, error)
}
type Analyzer interface {
    Info() models.ModuleInfo
    Analyze(inv *models.Investigation) []models.Relationship
}
type SiteCatalog interface { KnowsSite(name string) bool } // optional, planner validation
```

- `ModuleInfo.Enabled` is read live from the shared `*config.Config`, so toggles
  take effect after reload.
- `Collect` receives one normalized target. It returns `ModuleResult{Evidence,
  Sources, Notes}`. Per-source failures are represented as `SourceRun` entries with
  statuses such as `error`, `blocked`, `rate_limited`, `uncertain`, `skipped`,
  `not_found`, `empty`, `ok`; only task-level problems are returned as `error`.
- Modules may emit progress through `core.EmitProgress(ctx, event)`. The engine
  injects the callback via context so the interface stays small.
- Adding a collector requires no engine changes: implement `core.Collector`,
  register it in the composition root, and add planning rules if it needs a new
  workflow.

## 3. Investigation lifecycle

1. **Plan** (`buildPlan`, no network I/O):
   - Validate/normalize selectors and options (`--also`, `--site`, workers).
   - Detect deep target type (email → person if it contains whitespace → username).
   - Partition site filters into native aliases (`github`, `gitlab`, `hackernews`,
     `keybase`) and manifest sites validated through `SiteCatalog`.
   - Build concrete `plannedTask{Module, Target, Options}` entries:
     - `user`: username + github + social per explicit target. `--site` restricts
       module tasks and passes site lists to modules. Deep (without `--site`) adds
       up to 4 generated orthographic variations (`username` curated + `github`)
       and `web` for explicit handles; deep primary/aliases use deep username mode.
     - `person`: person + web; deep adds up to 5 name variants (person + web) and up
       to 8 name-derived handle candidates (github + username curated; `Deep=false`).
     - `email`: email + web; deep uses the same non-invasive sources.
     - `github`/`social`: dedicated single-module tasks.
   - Planning never emits tasks for disabled modules; zero tasks is a validation
     error. `correlation` is never a task.
2. **Execute** (`Engine.Run`):
   - Create investigation metadata and a `context.WithTimeout(ctx,
     investigation_timeout)`.
   - Global worker pool sized by `options.Workers` (default `config.workers`).
   - Each worker pulls task indices; before starting it checks cancellation so
     queued tasks are not launched after Ctrl+C/timeout.
   - Per task: emit `task_started`, attach progress callback, call
     `Collector.Collect` through a panic-recovering wrapper, collect partial
     evidence even on context error, build `ModuleRun` (`completed`, `partial`,
     `failed`, `cancelled`, `timeout`), emit `task_finished`.
   - Per-source `blocked`, `rate_limited`, `uncertain`, `error` statuses make a run
     `partial` without stopping independent tasks.
3. **Aggregate**:
   - Outcomes are merged in plan order (deterministic regardless of completion
     order), `inv.Errors` receives task-level errors and cancellation/timeout notes.
   - `analyzer.Annotate` deduplicates evidence by stable observation key, assigns
     deterministic evidence IDs unique within the investigation, fills timestamps
     and computes a preliminary summary.
   - The registered analyzer (`correlation.Engine`) produces relationships from
     the evidence.
   - Summary is recomputed (evidence, unique profile URLs, sources checked
     excluding skipped, module runs, relationship counts by status, breakdowns).
   - If cancellation/timeout happened, the partial investigation is still returned
     with the context error; the CLI saves and exports it.
4. **Persist & present** (CLI):
   - Save to SQLite and export `results/<id>.json` with a fresh background context
     so partial runs survive cancellation.
   - Human mode renders overview, evidence table (capped), correlation list and
     notes; `--json` prints only the full investigation JSON. Simple list reports
     are generated on demand by `anon report`.

### Progress events

`planned` (total tasks), `task_started`, `source` (module fan-out progress:
completed/total within task, results, sources), `task_finished` (task-level
status, results, sources checked, duration, error message). `terminal.Live` turns
these into a spinner + progress bar + completion lines on TTYs and falls back to
plain completion lines when animations are unavailable. Events are serialized by
the engine's emit mutex.

## 4. Concurrency, limits and cancellation

- **Global worker pool:** at most `workers` module tasks run concurrently.
- **Per-module concurrency:** each module bounds its own fan-out
  (`modules.<id>.max_concurrency`):
  - username: bounded worker pool over selected sites;
  - person: Wikipedia/Wikidata/GitHub-search jobs; GitHub candidate profile fetches
    run sequentially within that source;
  - email: DNS/Gravatar/HIBP/GitHub-commit providers (capped by module setting);
  - social: provider jobs;
  - github: sections (repositories, organizations, events) run concurrently after
    the profile is fetched;
  - web: provider calls run concurrently.
- **HTTP client:** per-host limiter (default 3 concurrent, 120 ms spacing),
  6-redirect cap (or no redirects for `response_url` rules), response bodies
  bounded (default 1 MiB, probes 512 KiB, search/update 1 MiB), per-request
  timeout, HTTP/1.1 deliberately for predictable legacy-site behavior.
  Keep-alives are disabled so servers that push unsolicited data (for example
  DDoS-Guard challenge HTML) onto idle sockets cannot pollute scans or trigger
  `net/http` idle-channel diagnostics. The binary also silences Go's standard
  logger; ANON reports source failures through its own UI and audit records.
- **Retries/rate limits:** ANON does not automatically retry throttled requests.
  HTTP 429/5xx/403 and GitHub rate-limit errors are surfaced per source; GitHub
  reset time is reported when available. This respects upstream limits.
- **Ctrl+C:** `signal.NotifyContext` is created per investigation. Cancellation
  propagates through module goroutines and HTTP requests; partial evidence is
  kept and saved. Interactive mode returns to the menu after cancellation.
- **Panic safety:** `safeCollect` converts module panics into a failed `ModuleRun`.

## 5. HTTP client, cache and secret handling

- Cache key: SHA-256 of method, URL, `Accept` header and redirect mode. Only
  unauthenticated GET 2xx responses without `no-store`/`private` and without
  truncation are stored, with TTL from `cache.ttl`. Requests carrying
  `Authorization`, `Cookie`, `X-API-Key`, `X-Subscription-Token` or `hibp-api-key`
  never read or write cache.
- Cached headers are restricted to a safe allowlist (`Content-Type`,
  `Cf-Mitigated`, `Server`, `Retry-After`, `Location`); cookies are not stored.
- Network errors expose only method + host; full URLs/queries are not included.
  API-key-bearing query parameters and userinfo are redacted by helpers, and
  configuration secrets are scrubbed from captured errors (`Config.RedactError`).
- Cache storage is SQLite (`cache` table) and can be disabled; `PruneCache` removes
  expired entries and bounds entry count.

## 6. Storage schema (SQLite, `user_version = 1`)

| Table | Key columns | Notes |
|---|---|---|
| `investigations` | `id` PK | metadata, options/targets/summary/errors/notes JSON |
| `evidence` | `(investigation_id, id)` PK | `id` is deterministic within a run; the same evidence ID may exist in different investigations |
| `relationships` | `(investigation_id, id)` PK | endpoints, kind, status, confidence, score, factors JSON, evidence refs, limitations |
| `module_runs` | `id` autoincrement | module, target JSON, status, timings, counts, errors, notes, source runs JSON |
| `cache` | `key` PK | serialized `CachedResponse`, `expires_at`, `created_at` |

`SaveInvestigation` replaces an investigation and its children in one transaction.
`GetInvestigation` reconstructs the portable model. `LatestForQuery` and
`RecentForQuery` power `report`, `analyze` and run comparisons. WAL, foreign keys,
busy timeout and normal synchronous mode are enabled; the driver is pure Go
(`modernc.org/sqlite`).

## 7. Correlation pipeline

`internal/modules/correlation` builds entities and edges from evidence:

1. **Root**: target kind (user→username, person, email; deep variants normalized to
   base kinds) with normalized query.
2. **Profile nodes**: evidence of kind `profile` / `profile_candidate`, their
   self-declared domains, links, display name and verification factor.
3. **Root edges**:
   - username target → profiles (`username_match`) with variation/operator
     penalties, generic-handle penalty and source verification;
   - person target → profiles (`name_match`, name-derived/name-search variants)
     and name-matching mentions;
   - email target → Gravatar profile (`email_match`, hash), public profile email
     fields (`email_match`), commit-linked GitHub accounts (`email_commit`).
4. **Cross-profile edges** between profiles linked to the root:
   - explicit profile URL cross-links (`explicit_cross_link`);
   - same non-generic personal website registrable domain
     (`shared_website_domain`);
   - shared display name is added only as a supporting factor when one of the
     above already exists (never an edge by itself);
   - source verification weights are added per API/content-verified endpoint.
5. **Website-match edges**: profile self-declared domains matching domains of
   discovered mention evidence (`website_match` → `website:<domain>`).
6. **Dedupe/sort**: edges keyed by kind + endpoints; duplicate evidence IDs merge;
   sorted by status (VERIFIED, POTENTIAL, UNVERIFIED), score desc, kind, endpoints.

Scoring is deterministic: sum of factor weights clamped to 0–100; edges below 25
are omitted. See [`CONFIDENCE.md`](CONFIDENCE.md).

## 8. Reporting and analysis

- `reporting.SimpleFindings` extracts the clean list consumed by every report
  format: profile/profile_candidate/mention/commit/breach evidence with a valid
  `http(s)` URL, deduplicated by canonical link and sorted by name. Evidence
  names are `Label` for profiles and `Label: Value` for mentions/commits/breaches.
  Repository, organization, activity and DNS rows are excluded (secondary data or
  no link); the complete model stays in SQLite and the portable results export.
- `reporting.WriteReportFiles` renders four **simple** formats: self-contained
  HTML, JSON (`{"target","results":[{"name","link"}]}`), plain TXT
  (`Name — link` lines) and CSV (`name,link`). HTML uses `html/template`
  autoescaping and a whitelist `safeURL` for hrefs. Writes are atomic (temp file +
  rename) with `0600` file mode and `0700` directory creation.
- `reporting.ExportJSON` writes the complete portable investigation
  (`RenderPortableJSON`) to `results/<id>.json`; this is the format consumed by
  `anon analyze` and `LoadInvestigationFile` (validates ID and schema prefix `1.`).
- `analyze` loads exports (file/dir) or DB runs (ID/target, including previous run
  in DB), annotates and re-correlates in memory, groups by base target kind +
  query, diffs the two latest runs per group and prints/produces JSON. It is
  read-only with respect to stored investigations.

## 9. Configuration lifecycle

- `config.Load` = defaults → strict YAML decode (`KnownFields(true)`) → environment
  overrides → validation/normalization. Missing file is valid (defaults).
- `config.SetKey` edits the raw YAML map (seeding defaults if absent), validates
  via `LoadBytes`, then writes atomically with `0600`. Environment values are
  never persisted.
- `Masked` hides API keys and query/userinfo portions of SearXNG URLs.
- In the CLI, `App.ensureInit` lazily opens config, DB, cache, HTTP client,
  modules, analyzer, engine and UI. `config` and `update` commands avoid opening
  the database/modules where possible. Module toggles persist via `SetKey` and
  rebuild runtime objects; failures roll the toggle back.

## 10. Key design decisions and trade-offs

| Decision | Why | Trade-off |
|---|---|---|
| Own Go probe engine over Sherlock manifest | Structured evidence, honest UA, WAF detection, negative controls, no Python | Some upstream browser-specific rules behave differently and are reported uncertain |
| Negative control for each rule-based finding | Dramatically reduces soft-404/login-wall false positives | Extra requests; blocked controls downgrade findings to LOW |
| Deep mode = all compatible sites | Operator explicitly requests depth | ~563 sites + controls; about a minute on a typical connection |
| Pure-Go SQLite | No CGO/compiler requirement, reproducible cross-builds | Larger binary and slower compile than C SQLite |
| Deterministic evidence IDs per run content | Reproducible reports/diffs and correlation references | Composite PK required across investigations; IDs change if evidence changes |
| Explicit factor scoring | Auditable and testable | Hand-tuned weights reflect engineering judgement, documented and versioned |
| No token auto-discovery | Avoids unexpected scope use / leaking `gh` credentials | Operator must export `GITHUB_TOKEN` explicitly |
| Permitted search APIs only | Ethical/legal reliability, no scraping arms race | DDG Instant Answer has limited coverage; quality web search needs optional keys |
| Interactive disabled-module state from config pointer | Immediate toggles without engine changes | Modules must read config dynamically (implemented) |
