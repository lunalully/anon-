# ANON — Intelligence Framework

```text
    ▄▀█ █▄░█ █▀█ █▄░█
    █▀█ █░▀█ █▄█ █░▀█

    ANON INTELLIGENCE FRAMEWORK
    Digital Identity Intelligence
```

**ANON** is a modular, public-source OSINT framework written in Go for investigating
digital identities — usernames, person names and email addresses — with a native
collection engine, SQLite persistence, transparent evidence correlation and
multi-format reporting.

> **Signals are not verdicts.** ANON does not prove that accounts belong to the
> same person. Every relationship is shown with its factors, score, limitations and
> original sources. Shared usernames and names alone are never treated as verified
> identities.

```text
$ anon user torvalds --site github

▄▀█ █▄░█ █▀█ █▄░█   USERNAME INTELLIGENCE
█▀█ █░▀█ █▄█ █░▀█   torvalds
──────────────────────────────────────────────────────────────────────────────
  [✓] GitHub Intelligence @ torvalds — 10 results · 3 sources · 796ms
✓ DONE Investigation completed.

── INVESTIGATION OVERVIEW ──────────────────────────────────────────────────────
  Investigation          inv_20261230t202835_5f0468e2ad
  Target                 torvalds  (user)
  Duration               796ms
  Evidence               10
  Unique profiles        1
  Sources checked        3  (1 module task(s))
  Correlations           1  (verified 0 · potential 1 · unverified 0)

── IDENTITY CORRELATION ───────────────────────────────────────────────────────
  POTENTIAL  55/100  (MEDIUM)  username_match
      [from] Target (username): torvalds → GitHub (@torvalds)
      +40 Profile handle exactly equals the searched username  ·  +15 Evidence came from an authoritative structured API for the exact identifier
      limit: Shared usernames are common; matching handles do not establish that accounts belong to the same person.
```

ANON is a v1.0.7 implementation: every module listed below is implemented and tested
against fake servers and/or the real public APIs. Nothing is a mocked module.

---

## Contents

- [What ANON does](#what-anon-does)
- [What ANON deliberately does not do](#what-anon-deliberately-does-not-do)
- [Modules](#modules)
- [Correlation model](#correlation-model)
- [Installation](#installation)
- [Quick start](#quick-start)
- [CLI reference](#cli-reference)
- [Interactive console](#interactive-console)
- [Reports](#reports)
- [Configuration](#configuration)
- [Storage](#storage)
- [Research and tool selection](#research-and-tool-selection)
- [Security and privacy](#security-and-privacy)
- [Development and tests](#development-and-tests)
- [Limitations](#limitations)
- [Project structure](#project-structure)
- [Documentation](#documentation)
- [Resumo em português](#resumo-em-português)
- [License](#license)

---

## What ANON does

- **Username intelligence** — probes public profile rules from an attributed,
  embedded Sherlock-format manifest: **45 curated sites** (including LinkedIn) in
  fast mode and **563 compatible non-NSFW sites** in deep mode. ANON uses its own
  probe engine: status-code, missing-content-marker and redirect rules,
  WAF/challenge detection (including LinkedIn HTTP 999/authwall/reCAPTCHA walls),
  honest User-Agent, per-host rate limiting and **negative-control validation** to
  reject soft-404/login-wall false positives.
- **Person intelligence** — name normalization, diacritic folding, reordered and
  shortened name variants, name-derived handle candidates, plus searches on
  Wikipedia, Wikidata and GitHub user search.
- **Email intelligence** — non-invasive public analysis: DNS MX/SPF/DMARC, Gravatar
  public profiles (MD5 hash lookup), documented breach names from Have I Been Pwned
  (optional API key), public GitHub commit metadata (private/internal repos visible
  to an operator token are filtered out via API visibility metadata) and public web
  mentions.
- **Social intelligence** — API-verified accounts on Hacker News, GitLab and Keybase.
- **GitHub intelligence** — public profile, owned repositories, organizations and
  (deep) recent public events through the official REST API.
- **Web / digital footprint** — permitted search APIs only: DuckDuckGo Instant
  Answer, Hacker News Algolia, and optionally Brave Search, Serper.dev or an
  operator-supplied SearXNG instance. When one of those site-search-capable
  providers is configured, ANON also runs `site:linkedin.com/in "<alvo>"` to
  surface public LinkedIn profile links (LinkedIn itself refuses unauthenticated
  automated profile checks with HTTP 999/authwall, which ANON never bypasses).
- **Own correlation engine** — a fixed, documented factor table produces a 0–100
  score, `VERIFIED` / `POTENTIAL` / `UNVERIFIED` status, visible factors and
  per-relationship limitations. No black-box scoring.
- **Persistence** — SQLite (pure Go, no CGO required): investigations, evidence,
  relationships, module audit rows and HTTP cache.
- **Analysis and comparison** — reload exported JSON or stored runs, recompute
  correlations with the current engine and diff runs to find new, removed or
  changed evidence and relationships.
- **Reports** — a clean list of where each finding was found and its link in
  self-contained HTML, JSON, TXT and CSV, written with `0600` permissions. The
  full evidence/correlation model remains in SQLite and in the portable
  `results/<id>.json` export.
- **Professional CLI** — one-shot commands, interactive console, live spinner and
  progress bar, colored green terminal identity, English / Brazilian Portuguese
  interface, module manager, update checker and configuration management.

## What ANON deliberately does not do

- No authentication into third-party services, no credential stuffing, no password
  recovery or account-enumeration endpoints (this is why Holehe-style checks and
  the manifest's Discord availability endpoint are **not** used).
- No CAPTCHA solving, WAF evasion, browser impersonation or proxy rotation.
- No indiscriminate scraping of search engines; web search uses official or
  contracted APIs or your own SearXNG instance.
- No access to private data, no password/token/credential storage, no secret
  scanning of repositories. HIBP queries request breach names only
  (`truncateResponse=true`).
- No automatic inference that two accounts belong to the same human. Correlations
  are explicit, evidence-weighted possibilities.

## Modules

Seven modules are loaded (`anon modules`):

| ID | Name | Primary sources | Notes |
|---|---|---|---|
| `username` | Username Intelligence | 563-site manifest (45 curated in fast mode, incl. LinkedIn) | Own probe engine; WAF/authwall detection; negative-control validation |
| `person` | Person Intelligence | Wikipedia, Wikidata, GitHub user search | Name variants and derived handles are exploratory pivots |
| `email` | Email Intelligence | DNS, Gravatar, HIBP (optional key), GitHub commits (public repos only) | No account enumeration; breach names only; private/internal commits filtered even with token |
| `social` | Social Intelligence | Hacker News, GitLab, Keybase public APIs | Exact username checks |
| `github` | GitHub Intelligence | GitHub REST API | Profile, repos, orgs; events in deep mode |
| `web` | Web & Digital Footprint | DuckDuckGo Instant Answer, HN Algolia, optional Brave / Serper / SearXNG | Permitted APIs only; URL deduplication; LinkedIn `site:` discovery with site-search-capable providers |
| `correlation` | Correlation Engine | Evidence from the current investigation | Factor-based scoring; cannot be disabled |

The embedded manifest contains 595 site definitions from Sherlock (pinned
2026-12-26): 587 are loaded, 4 duplicate native APIs (GitHub, GitLab, Hacker News,
Keybase), 2 are excluded for policy reasons (Discord username-availability
endpoint, Holopin auth endpoint), 2 are unsupported and 24 are NSFW (excluded by
default). See [`docs/MODULES.md`](docs/MODULES.md) and [`data/SNAPSHOT.md`](data/SNAPSHOT.md).

## Correlation model

Scores are the clamped sum of explicit factors. Example weights:

| Factor | Weight | Meaning |
|---|---:|---|
| `username_exact` | +40 | Profile handle exactly equals the searched handle |
| `derived_handle_match` | +25 | Handle mechanically derived from a person name |
| `name_exact_full` | +30 | Full normalized/reordered name equality |
| `name_variant_match` | +25 | Display name equals a generated/alternate variant |
| `email_exact_public` | +60 | Public profile field equals the target email |
| `github_commit_email` | +60 | Public commit metadata links the email to a GitHub account |
| `gravatar_hash_resolved` | +70 | Gravatar profile resolved from `MD5(email)` |
| `website_field_match` | +60 | Profile's declared website domain matches a discovered web mention |
| `explicit_cross_link` | +45 | One profile explicitly links to another discovered profile URL |
| `shared_website_domain` | +30 | Two profiles declare the same non-generic personal domain |
| `shared_display_name` | +15 | Supporting factor only; never creates an edge alone |
| `api_verified_source` | +15 | Structured API verification (applied per API-verified endpoint) |
| `content_rule_source` | +10 | Rule-based check with explicit missing-content markers |
| `operator_alias` | −5 | Handle was supplied by the operator as an alternate |
| `generated_variation` | −10 | Handle was generated as an orthographic variation |
| `common_name_penalty` | −10 | Single-token or common name |
| `generic_handle_penalty` | −10 | Very short, numeric or generic handle |

- `VERIFIED`: a **direct** factor is present (`email_exact_public`,
  `github_commit_email`, `gravatar_hash_resolved`, `website_field_match`,
  `explicit_cross_link`) **and** score ≥ 75. It verifies a public cross-reference
  between artifacts — not that one human controls every account.
- `POTENTIAL`: score ≥ 50.
- `UNVERIFIED`: score 25–49. Relationships under 25 are not emitted.

A username match verified only by an API scores **55 (POTENTIAL, MEDIUM)**; a
handle alone can never be `VERIFIED`. See [`docs/CONFIDENCE.md`](docs/CONFIDENCE.md)
for the full table, worked examples and rationale.

## Installation

**Requirements:** Go **1.26+** (pure Go; `CGO_ENABLED=0` works). No Python, no
external OSINT tools and no C compiler are required.

```bash
git clone https://github.com/lunalully/anon-.git
cd anon-
make build                 # -> bin/anon (CGO_ENABLED=0, -trimpath, version injected)
./bin/anon version
```

Or install into `$GOBIN`/`$GOPATH/bin`:

```bash
make install               # or: go install ./cmd/anon
```

Manual build:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=1.0.7" -o bin/anon ./cmd/anon
```

Cross-compilation works with the usual `GOOS`/`GOARCH` variables because SQLite
is pure Go. Shell completion is available through Cobra:

```bash
anon completion bash > /etc/bash_completion.d/anon
```

## Quick start

```bash
# 1. Create configuration (mode 0600) and optionally adjust paths
anon config init
anon config show

# 2. Optional API keys: environment variables are recommended
export GITHUB_TOKEN="ghp_..."     # raises GitHub limits (optional)
export HIBP_API_KEY="..."         # enables documented breach lookup (optional)
# export BRAVE_API_KEY="..."      # then: anon config set sources.web.brave true
# export SERPER_API_KEY="..."     # then: anon config set sources.web.serper true

# 3. Investigate
anon user torvalds --site github
anon user luna_example
anon user luna_example --deep
anon person "Linus Torvalds"
anon person "Linus Torvalds" --deep
anon email user@example.com
anon analyze ./results/
anon report torvalds
```

Every investigation is saved to SQLite and exported as JSON to
`storage.results_dir` (default `./results/`). Reports go to `reports_dir`
(default `./reports/`).

> **Rate limits:** GitHub's unauthenticated API is limited (60 core requests/hour,
> 10 searches/minute). Deep person/username runs make several GitHub calls; set
> `GITHUB_TOKEN` for regular use. HIBP requires a paid API key. Web search
> providers are skipped cleanly when their key is absent.

## CLI reference

```text
anon [flags]                         Interactive console
anon user <username>                 Username investigation
     [--deep] [--site name[,name]] [--also a,b] [--json]
anon github <username> [--deep] [--json]
anon social <username> [--json]
anon person <name> [--deep] [--json]
anon email <address> [--deep] [--json]
anon deep <target> [--json]          Auto-detects username, person name or email
anon analyze <file|dir|id|target> [--compare <ref>] [--json]
anon report <target|id> [--format txt|html,json,txt,csv|all] [--out dir] [--json]
anon config [show|init [--force]|path|get <key>|set <key> <value>]
anon modules [list|enable <id>|disable <id>] [--json]
anon update [--json]                 Checks GitHub Releases (does not self-replace)
anon version
```

Global flags: `--config <path>` and `--no-color`. Flags may appear before or after
positional arguments (`anon user luna --deep --json`).

### Examples

```bash
anon user luna --deep                       # 563 sites, variations, web + GitHub activity
anon user luna --site github                # native GitHub API only
anon user luna --site github,reddit         # native GitHub + manifest Reddit
anon user luna --also luna_dev,lunax        # operator-supplied alternate handles
anon person "Luna Example" --deep           # name variants + derived handle candidates
anon deep luna                              # auto-detected deep username run
anon deep "Luna Example"                    # auto-detected deep person run
anon deep user@example.com                  # auto-detected deep email run
anon analyze ./results/                     # reload exports, recompute, compare
anon analyze luna --compare <older-id>
anon report luna --format html --out ./exports
anon modules disable web
anon config set sources.web.brave true
```

### Exit codes

| Code | Meaning |
|---:|---|
| 0 | Success (including runs with non-fatal per-module/source issues) |
| 1 | Validation, configuration, storage or fatal runtime error |
| 130 | Investigation cancelled with Ctrl+C; partial results are kept |

`--json` modes write machine-readable JSON to stdout; warnings and errors go to
stderr, so stdout remains valid JSON.

## Interactive console

Run `anon` with no arguments. It prints the custom ANON banner, system status,
loaded module list, a compact menu and the `anon >` prompt:

```text
ANON > DIGITAL INTELLIGENCE

  [1]  Username Search
  [2]  Person Search
  [3]  Email Intelligence
  [4]  Social Intelligence
  [5]  GitHub Intelligence
  [6]  Deep Investigation
  [7]  Analyze Results
  [8]  Generate Report
  [9]  Module Manager
  [0]  Exit
```

- Type a number to use guided prompts, or type any full command directly
  (`user luna --deep`, `email user@example.com`, `analyze ./results`, `modules`,
  `report luna --format html`, …).
- The **Module Manager** supports `enable <id>`, `disable <id>`, `toggle <id>` and
  `back`; changes are persisted to `config.yaml` and applied immediately.
- **Ctrl+C** cancels the running investigation, keeps partial results and returns
  you to the prompt.

## Reports

`anon report <target|id>` resolves the latest matching investigation and, **by
default, writes only `<id>.txt`** — a **simple list** containing only where each
finding was found and its link. IDs may be exact or a unique prefix (truncated
pastes resolve automatically; ambiguous prefixes list the matching IDs):

```text
ANON // luna
2026-12-30 20:29 UTC

GitHub — https://github.com/luna
Instagram — https://www.instagram.com/luna/
Reddit — https://www.reddit.com/user/luna
Wikipedia article: Luna (singer) — https://en.wikipedia.org/wiki/Luna_(singer)
```

| Format | File | Contents |
|---|---|---|
| **TXT (default)** | `<id>.txt` | Plain list, one `Name — link` per line; only this format is generated unless another is requested |
| HTML (optional) | `<id>.html` | Minimal dark/neon-green list: target, date, each item as `Name — clickable link`; no summaries, correlations, factors or audit sections; no JS/CDN |
| JSON (optional) | `<id>.json` | `{"target":"luna","results":[{"name":"GitHub","link":"https://github.com/luna"}]}` |
| CSV (optional) | `<id>.csv` | Two columns: `name,link` |

Other formats are generated only when explicitly requested:

```bash
anon report luna                         # only reports/<id>.txt
anon report luna --format txt            # only reports/<id>.txt
anon report luna --format html,txt       # HTML + TXT
anon report luna --format all            # HTML, JSON, TXT and CSV
```

Only profile, mention, commit and breach findings with a valid `http(s)` link are
included; duplicate URLs are removed and items are sorted by name. Repository,
organization, activity and DNS rows are omitted from this simple list (they have
no profile link or are secondary details). The complete evidence/correlation model
stays in SQLite, in the `results/<id>.json` portable export (used by
`anon analyze`), and in `--json` output of investigation commands.

Reports are written atomically with `0600` file permissions inside a `0700`
directory. The rendered HTML escapes all collected content; only validated
`http(s)` URLs become links, with `rel="noopener noreferrer nofollow"`.

## Configuration

Configuration lives at `~/.config/anon/config.yaml` (or `$ANON_CONFIG`, or
`--config <path>`). All keys, defaults, environment variables and examples are in
[`docs/CONFIGURATION.md`](docs/CONFIGURATION.md) and
[`configs/config.example.yaml`](configs/config.example.yaml).

Highlights:

```yaml
language: en                  # en | pt-BR
workers: 8                    # concurrent module tasks
timeout: 20s                  # per HTTP request
investigation_timeout: 5m     # overall run budget
cache:
  enabled: true
  ttl: 24h
storage:
  database: ~/.local/share/anon/anon.db
  results_dir: ./results
reports_dir: ./reports
```

Environment overrides: `ANON_GITHUB_TOKEN` / `GITHUB_TOKEN` / `GH_TOKEN`,
`ANON_HIBP_API_KEY` / `HIBP_API_KEY`, `ANON_BRAVE_API_KEY` / `BRAVE_API_KEY`,
`ANON_SERPER_API_KEY` / `SERPER_API_KEY`, `ANON_SEARXNG_URL`, `ANON_CONFIG`, and
`NO_COLOR`.

Secrets are masked by `anon config show`/`config get`, redacted from errors, never
written to SQLite/cache/reports, and never persisted by `anon config set`.
Authenticated requests bypass the HTTP cache entirely. `gh auth token` is **not**
read automatically; supply a token explicitly via environment or config.

## Storage

```
~/.config/anon/config.yaml                 configuration (0600)
~/.local/share/anon/anon.db                SQLite: investigations, evidence, relationships, module_runs, cache
./results/<investigation-id>.json          portable export for `anon analyze ./results/`
./reports/<investigation-id>.<ext>         generated reports
```

SQLite tables hold every required field: evidence identifier, module, source,
kind, label, value, source URL, collection time, HTTP status, snippet/evidence,
confidence and reasons, notes, structured attributes and metadata. Relationships
store endpoints, kind, status, confidence, score, factors, evidence references and
limitations. The cache stores only unauthenticated public GET responses with a
TTL; `Cache-Control: no-store/private` responses are not cached.

## Research and tool selection

Before implementation, the ecosystem was reviewed on 2026-12-30 (GitHub API,
licenses and upstream files). Summary — full details and sources in
[`docs/OSINT_RESEARCH.md`](docs/OSINT_RESEARCH.md):

| Tool | License | Decision |
|---|---|---|
| **Sherlock** | MIT | **Integrated data**: unmodified site manifest snapshot; ANON uses its own engine, no Python code |
| **Maigret** | MIT | Not embedded: ~32k sites / ~11 MB DB adds volume and duplicates; architecture reference |
| **WhatsMyName** | CC BY-SA 4.0 (data) | Not embedded: archived Nov 2026; ShareAlike data obligations |
| **Blackbird** | No license metadata | Rejected: license ambiguity |
| **Social Analyzer** | AGPL-3.0 | Rejected: copyleft + Node runtime |
| **UserSearch** | Repository unavailable (404) | Rejected: not available for review |
| **SpiderFoot / Recon-ng** | MIT / GPL-3.0 | Not embedded: Python platforms; GPL obligations for Recon-ng |
| **Maltego CE** | Proprietary | Not integrated: licensing/service constraints |
| **OSINT Framework** | MIT (link directory) | Conceptual reference only |
| **Holehe** | GPL-3.0 | Rejected: password-recovery/account-enumeration techniques violate ANON policy |
| **h8mail** | No SPDX license; stale | Rejected: license ambiguity/staleness/scope; official HIBP API used instead |
| **theHarvester** | GPL-2.0 | Not embedded: GPL + Python; email module covers DNS/public references |
| **GHunt** | Custom license | Rejected: requires Google authentication |
| **Gitleaks** | MIT | Not invoked: repository secret scanning is out of scope |
| **GitHub CLI** | MIT | REST API used directly; CLI not shelled out |

ANON does not execute Sherlock, Maigret or any other external tool; the engine,
validation, normalization, correlation and reporting are native Go.

## Security and privacy

- **Policy:** public sources and permitted APIs only. No authentication bypass,
  no account enumeration, no credential access, no brute force, no evasion.
  See [`docs/SECURITY.md`](docs/SECURITY.md).
- **False positives:** rule-based username findings are checked with a random
  nonexistent control handle. If the control also "matches", the finding is
  discarded as an unreliable rule; if the control cannot be completed, the finding
  is downgraded to `LOW`. WAF/challenge pages are never evidence.
- **Secrets:** never logged, never in reports/exports, masked in configuration
  output, redacted from errors. Config/report files are written with restrictive
  permissions. Authenticated HTTP requests are never cached.
- **Auditability:** every module run, source outcome, evidence reason and
  relationship factor is stored and reported.
- **Data handling:** investigations can contain personal data. Files are created
  `0600`; use full-disk encryption and retention discipline. ANON does not upload
  your data anywhere; requests go directly to the selected public sources/APIs.

## Development and tests

```bash
make check          # gofmt + go vet + go test ./...
make race           # go test -race ./...
make build          # bin/anon
make smoke          # offline black-box CLI smoke test
make bench          # correlation benchmark
./scripts/update_sherlock_data.sh   # refresh pinned manifest (dev only)
```

Test coverage includes: normalization/variation edge cases, config permissions and
secret isolation, HTTP cache/auth/no-redirect/truncation behavior, rate limiter,
search providers, GitHub client error mapping, username rule engine and negative
controls, social/email/person/web modules against fake servers, correlation
factor/status scenarios, SQLite persistence/cache, report escaping and formats,
planner/engine concurrency/cancellation/timeout/panic recovery, and a black-box
CLI integration suite that builds the real binary.

See [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) for architecture and extension
guidance.

## Limitations

- Rule-based site checks reflect upstream definitions and live site behavior; sites
  change, add login walls or block automated clients. A `LOW`/`MEDIUM` finding is a
  lead, not proof; always open the original URL.
- Deep username mode sends one request to every compatible non-NSFW manifest site
  and may take ~1 minute; WAFs and rate limits are reported as blocked/uncertain,
  never bypassed.
- DDG Instant Answer is not a full web index and often returns few results; add
  Brave/Serper/SearXNG for serious web-search coverage.
- GitHub unauthenticated quotas are low; HIBP requires a key; Brave/Serper require
  accounts/quotas. Missing keys are reported as `skipped`.
- Name-derived handles are heuristics and can collide with unrelated people; they
  are penalized in correlation and flagged in limitations.
- Gravatar lookups send `MD5(lowercase email)` to Gravatar (the service's required
  lookup scheme). HIBP requires sending the email to the HIBP API.
- Correlation proves only that public artifacts reference each other; identity,
  ownership and intent require human verification.
- `anon update` only checks published GitHub Releases; it never self-replaces the
  binary. Private repositories need a token.
- There is no PDF report, no GUI, no proxy rotation and no CAPTCHA handling.

## Project structure

```text
ANON/
├── cmd/anon/main.go
├── internal/
│   ├── analyzer/        # dedupe, annotation, summary, run diffing
│   ├── cli/             # Cobra commands, interactive console, output rendering
│   ├── collectors/      # HTTP client, limiter, cache adapter, GitHub, search APIs
│   ├── config/          # YAML config, env overrides, validation, masking
│   ├── core/            # Collector/Analyzer contracts, registry, progress context
│   ├── database/        # SQLite storage + cache
│   ├── engine/          # planner + concurrent investigation runner
│   ├── fingerprint/     # WAF fingerprints, email-domain classification
│   ├── modules/
│   │   ├── username/    # manifest loader, detector, negative controls
│   │   ├── person/      # Wikipedia, Wikidata, GitHub user candidates
│   │   ├── email/       # DNS, Gravatar, HIBP, GitHub commits
│   │   ├── social/      # Hacker News, GitLab, Keybase
│   │   ├── github/      # profile, repos, orgs, events
│   │   ├── web/         # search-provider orchestration
│   │   └── correlation/ # factor table and graph/edge engine
│   ├── normalizer/      # username/email/name normalization and variations
│   ├── parser/          # small HTML/text extraction helpers
│   ├── reporting/       # HTML, JSON, TXT, CSV renderers
│   └── terminal/        # palette, banner, tables, live spinner/progress
├── pkg/models/          # shared data contracts
├── pkg/helpers/         # small dependency-free utilities
├── data/                # embedded Sherlock manifest license/snapshot metadata
├── configs/config.example.yaml
├── docs/
├── scripts/             # smoke test, manifest refresh
├── tests/               # black-box CLI integration tests
├── Makefile, go.mod, go.sum, LICENSE, README.md
```

## Documentation

- [`docs/OSINT_RESEARCH.md`](docs/OSINT_RESEARCH.md) — tool evaluation, licenses, decisions
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — engine, module contracts, storage, extension
- [`docs/MODULES.md`](docs/MODULES.md) — per-module behavior, sources, limitations
- [`docs/CONFIDENCE.md`](docs/CONFIDENCE.md) — factor table, status thresholds, worked examples
- [`docs/CLI.md`](docs/CLI.md) — commands, flags, interactive mode, JSON shapes
- [`docs/CONFIGURATION.md`](docs/CONFIGURATION.md) — all settings and environment variables
- [`docs/DATA_SOURCES.md`](docs/DATA_SOURCES.md) — endpoints, auth, fields, privacy notes
- [`docs/SECURITY.md`](docs/SECURITY.md) — policy, threat model, secret handling, data handling
- [`docs/DEVELOPMENT.md`](docs/DEVELOPMENT.md) — build, tests, adding modules, release process
- [`data/SNAPSHOT.md`](data/SNAPSHOT.md) — embedded manifest provenance
- [`CHANGELOG.md`](CHANGELOG.md)

## Resumo em português

O **ANON** é um framework OSINT de identidade digital escrito em Go, com CLI
interativa em verde neon, motor próprio de execução concorrente, banco SQLite,
correlação explicável e relatórios HTML/JSON/TXT/CSV.

- **Instalação:** Go 1.26+; `make build` gera `bin/anon` (Go puro, sem CGO).
- **Uso rápido:** `anon config init`, depois `anon user <username>`,
  `anon person "Nome"`, `anon email <endereço>`, `anon analyze ./results/`,
  `anon report <alvo|id>` e `anon` para o console interativo.
- **Módulos:** Username, Person, Email, Social, GitHub, Web/Digital Footprint e
  Correlation Engine — todos implementados e testados; não há módulos simulados.
- **Correlação:** tabela fixa de fatores documentada em `docs/CONFIDENCE.md`.
  `VERIFIED` exige referência pública direta e pontuação ≥ 75; username isolado
  nunca é verificado (ex.: GitHub via API = 55, `POTENTIAL`). Toda relação mostra
  fatores, limitações e evidências.
- **Ética:** apenas fontes públicas e APIs permitidas. Sem autenticação em
  serviços, enumeração de contas, recuperação de senha, bypass de CAPTCHA,
  evasão ou acesso a credenciais. A HIBP retorna apenas nomes de vazamentos.
- **Relatórios simples:** `anon report <alvo|id>` gera **somente TXT** por
  padrão, com uma lista `nome de onde foi encontrado — link`, sem correlações,
  scores ou auditoria. Use `--format html,json,csv,all` apenas se quiser outros
  formatos. Os dados completos continuam no SQLite e em `results/<id>.json`
  (usado por `anon analyze`).
- **Idioma:** interface em inglês ou `pt-BR` (`anon config set language pt-BR`).
- **Documentação:** os documentos em `docs/` detalham arquitetura, fontes,
  confiança, segurança e pesquisa de ferramentas open source.

## License

ANON is released under the [MIT License](LICENSE). The embedded Sherlock site
manifest is distributed under its MIT license (`data/LICENSE-SHERLOCK.txt`); see
[`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).

Use ANON only for lawful, authorized public-source research. You are responsible
for complying with applicable privacy laws, platform terms and the rights of
individuals whose public data you process.
