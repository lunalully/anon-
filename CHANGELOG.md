# Changelog

All notable changes to ANON are documented in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and releases use
[Semantic Versioning](https://semver.org/).

## [1.0.7] — 2026-12-31

### Fixed

- **Private GitHub commits no longer reported as public commits (issue #1).**
  When a GitHub token could see private/internal repositories, commit search
  results from those repositories were emitted as `GitHub public commit`.
  - `GitHubCommitItem.Repository` now decodes `private` and `visibility`.
  - Every commit result is filtered before evidence creation: `private == true`
    or a non-public/non-empty visibility (for example `private`/`internal`) is
    discarded. No private repo name, URL, message or author metadata is stored.
  - The source note reports only an aggregate count of ignored non-public commits.
  - Commit search over-fetches candidates (`max_commits × 4`, minimum 25, maximum
    100) so filtering private results does not unnecessarily reduce public results;
    `per_page` now clamps at GitHub's maximum of 100.
  - Added regression tests with mixed public/private/internal commit fixtures and
    documentation updates.

[1.0.7]: https://github.com/lunalully/anon-/releases/tag/v1.0.7

## [1.0.6] — 2026-12-30

### Added

- **LinkedIn as a research source.**
  - `LinkedIn` is now in the curated username set (45 sites; deep mode already
    included it in the 563-site manifest). Public `/in/` slugs containing
    hyphens/underscores are supported via a LinkedIn-specific slug pattern.
  - LinkedIn refusals are classified honestly: HTTP 999, authwall/checkpoint/login
    redirects and reCAPTCHA browser checks become `blocked` (never evidence, never
    bypassed).
  - When no LinkedIn result appears because of a refusal, a clear note explains it
    and how to enable LinkedIn profile discovery via search.
  - **Web module LinkedIn discovery:** when Brave, Serper or SearXNG is configured,
    username/person investigations run `site:linkedin.com/in "<target>"`, keep only
    normalized LinkedIn `/in/<slug>` URLs, deduplicate them, and record them as
    LOW-confidence `LinkedIn profile (web search)` mention evidence. DuckDuckGo
    Instant Answer and HN Algolia are not used for site queries.
  - No login, browser spoofing, CAPTCHA solving or authwall bypass is performed.

[1.0.6]: https://github.com/lunalully/anon-/releases/tag/v1.0.6

## [1.0.5] — 2026-12-30

### Fixed

- `anon report` and `anon analyze` now resolve **unique investigation ID
  prefixes**. A truncated paste missing the final character(s) — for example
  `inv_20261230t220705_f95a3180c` for `inv_20261230t220705_f95a3180ce` — resolves
  to the stored run instead of failing with "no stored investigation matches".
- Ambiguous prefixes fail clearly, listing the matching IDs; exact IDs and target
  queries still work as before.
- Added literal prefix lookup in SQLite (case-insensitive, no SQL wildcard
  expansion), unit/integration tests and documentation.

[1.0.5]: https://github.com/lunalully/anon-/releases/tag/v1.0.5

## [1.0.4] — 2026-12-30

### Fixed

- `anon report` tip now reflects the TXT-only default and mentions
  `--format html` only as an optional choice.

[1.0.4]: https://github.com/lunalully/anon-/releases/tag/v1.0.4

## [1.0.3] — 2026-12-30

### Changed

- **`anon report` now generates only TXT by default.** Running
  `anon report <target|id>` writes a single simple list file
  `reports/<id>.txt` (`Name — link` per line). Other formats (HTML, JSON, CSV)
  are generated only when explicitly requested with `--format`
  (for example `--format html,txt` or `--format all`).
- Interactive menu option `[8] Generate Report` now also writes only the TXT
  report.
- Updated tests, help text and documentation.

[1.0.3]: https://github.com/lunalully/anon-/releases/tag/v1.0.3

## [1.0.2] — 2026-12-30

### Fixed

- **Terminal pollution during scans:** servers that send unsolicited data on idle
  HTTP connections (observed with DDoS-Guard challenge HTML on `--deep` runs)
  caused Go's `net/http` transport to print `Unclassified response received on
  idle HTTP channel starting with ...` plus raw HTML into the live CLI output.
  - HTTP keep-alives are now disabled, so no idle channels remain to receive
    late/unsolicited payloads.
  - The Go standard logger is silenced in the binary; ANON reports real HTTP
    failures through its own UI and module audit records instead.
- Added a transport regression test and updated docs/version to 1.0.2.

[1.0.2]: https://github.com/lunalully/anon-/releases/tag/v1.0.2

## [1.0.1] — 2026-12-30

### Changed

- **Reports simplified:** `anon report` now generates a clean list containing only
  where each finding was found and its link, in every format:
  - HTML: minimal dark/green page with target, date and clickable
    `Name — link` entries (no summary cards, correlations, factor breakdown or
    module audit);
  - TXT: one `Name — link` line per finding;
  - CSV: two columns `name,link`;
  - JSON: `{"target":"...","results":[{"name":"...","link":"..."}]}`.
- Simple reports include only profile, mention, commit and breach findings with a
  valid `http(s)` URL; duplicate links are removed and items are sorted by name.
  Repository/organization/activity and DNS rows are omitted from the simple list.
- The complete evidence/correlation model remains available in SQLite,
  `results/<id>.json` (portable export for `anon analyze`) and investigation
  `--json` output.
- Updated tests, docs, smoke script and User-Agent to 1.0.1.

[1.0.1]: https://github.com/lunalully/anon-/releases/tag/v1.0.1

## [1.0.0] — 2026-12-30

### Added

- **Core engine**: concurrent task runner with global worker pool, per-module
  concurrency limits, context cancellation/timeouts, panic recovery, partial
  result persistence and structured progress events.
- **Planner**: username (fast/deep/`--site`/`--also`), person (fast/deep with
  name variants and derived handles), email, social, GitHub and automatic
  deep-target detection.
- **Username Intelligence**: native rule engine over an embedded Sherlock
  manifest snapshot (595 objects, 560+ compatible non-NSFW sites) with status,
  content-marker and redirect rules; WAF/challenge detection; negative-control
  false-positive validation; curated fast set.
- **Person Intelligence**: Wikipedia, Wikidata and GitHub user search; name
  normalization, name variations and name-derived handle candidates.
- **Email Intelligence**: DNS MX/SPF/DMARC, Gravatar public profile (MD5 hash),
  Have I Been Pwned breach names (optional API key), public GitHub commit
  search, and public web mentions. No account enumeration or credential access.
- **Social Intelligence**: exact-username lookups via Hacker News Firebase,
  GitLab API v4 and Keybase public lookup.
- **GitHub Intelligence**: profile, owned repositories, public organizations
  and recent public events (`--deep`), optional token.
- **Web / Digital Footprint**: DuckDuckGo Instant Answer, Hacker News Algolia,
  optional Brave Search, Serper.dev and operator-supplied SearXNG providers;
  no HTML scraping or CAPTCHA bypass; cross-provider URL deduplication.
- **Correlation Engine**: transparent fixed factor table, 0–100 scores,
  `VERIFIED`/`POTENTIAL`/`UNVERIFIED` statuses, explicit collision penalties,
  cross-profile link analysis, website-field matching and per-edge limitations.
- **Storage**: pure-Go SQLite persistence for investigations, evidence,
  correlations, module audit rows and HTTP cache; deterministic evidence IDs.
- **Reporting**: self-contained dark/neon-green HTML, portable JSON, TXT and
  CSV; export files for `anon analyze`; reports written with `0600` permissions.
- **Analysis**: reload exports/DB runs, re-correlate in memory, compare runs and
  report added/removed/changed evidence and relationships.
- **CLI**: one-shot commands, interactive green console with numbered menu and
  free-form commands, English and pt-BR interface, live spinner/progress bar,
  module manager, update checker and configuration management.
- **Security**: secrets masked in output, environment overrides never persisted
  by `config set`, authenticated requests excluded from cache, URL secrets
  redacted from errors, config/report files written with restrictive modes.
- **Quality**: unit tests for all subsystems, fake-server integration tests,
  black-box CLI integration tests, benchmarks, smoke script and CI workflow.
- **Documentation**: README, OSINT tool research, architecture, module,
  confidence, CLI, configuration, data source, security and development docs.

[1.0.0]: https://github.com/lunalully/anon-/releases/tag/v1.0.0
