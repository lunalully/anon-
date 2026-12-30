# OSINT Tool Research and Integration Decisions

**Research date:** 2026-12-30  
**Scope:** evaluate open-source OSINT projects for possible integration into ANON, verify maintenance, licenses, dependencies and fit with ANON's public-source/no-evasion policy. Repository metadata below was read from the GitHub REST API on the research date; licenses were verified from repository license endpoints and, where ambiguous, raw license files/data headers. Stars and push timestamps are a snapshot and will change.

## Summary

ANON integrates **Sherlock's site manifest** (MIT, unmodified data snapshot) and
implements its own Go probing, validation, correlation and reporting engine. All
other candidate tools were either rejected for license/scope/policy reasons or
used only as conceptual references. No Python tools, external binaries, browser
automation, account-enumeration endpoints or scraped search pages are invoked.

## Username intelligence tools

| Project | License | Snapshot (stars / last push) | Evaluation | Decision |
|---|---|---|---|---|
| [sherlock-project/sherlock](https://github.com/sherlock-project/sherlock) | MIT | ~124.8k / 2026-12-30 (active) | Actively maintained; compact JSON manifest (`data.json`, 595 objects in the pinned commit, 2026-12-26); rule types `status_code`, `message`, `response_url`; optional probes/payloads. Python runtime not needed if only the manifest is consumed. | **Integrated data only.** Pinned snapshot at commit `12ee1892a174d26a97718151e79139ed4e2654be`, embedded in `data/sherlock-sites.json` with `data/LICENSE-SHERLOCK.txt`. ANON's own engine evaluates rules, strips browser-spoofing headers (honest User-Agent), adds WAF detection, rate limiting, off-domain redirect guards and negative-control validation. |
| [soxoj/maigret](https://github.com/soxoj/maigret) | MIT | ~42.5k / 2026-12-30 (active) | Very comprehensive (~32,109 sites in its 2026-12-30 database, ~11.5 MB JSON) with rich detection logic. Embedding the database would multiply probe volume, duplicates and stale/NSFW targets; its engine is a large Python codebase. | **Not embedded.** Evaluated as architecture/source reference. Sherlock's compact MIT manifest was chosen for v1.0.0; custom manifests can be supplied via `sources.username.dataset_path`. |
| [WebBreacher/WhatsMyName](https://github.com/WebBreacher/WhatsMyName) | Data file declares **CC BY-SA 4.0** (GitHub API reports `NOASSERTION`) | ~3.1k / 2026-11-09; **archived November 2026** | Final dataset of 691 sites, broad categories. Archived at review time and CC BY-SA 4.0 imposes attribution + ShareAlike obligations on adapted data. | **Not embedded** (archived + license/data obligations). Mentioned in docs only; no WMN data is vendored. |
| [antoniaci/blackbird](https://github.com/antoniaci/blackbird) (formerly `p1ngul1n0/blackbird`) | **No license file / no SPDX license** at review | ~11.5k / 2026-11-03 | 600+ platforms derived largely from community datasets plus email search; no explicit license grant found (`LICENSE` path 404; GitHub API license `null`). | **Rejected** for license ambiguity. |
| [qeeqbox/social-analyzer](https://github.com/qeeqbox/social-analyzer) | AGPL-3.0 | ~24.8k / 2026-11-08 | Node.js API/CLI/web app, ~1000 sites. Copyleft obligations for a combined/derivative work and a separate Node runtime. | **Rejected** (copyleft + runtime/dependency weight). |
| `UserSearch` (as named in the brief) | — | Repository lookup returned **404** | Could not review source, license or maintenance. | **Rejected** — unavailable for verification; ANON does not invent integrations for inaccessible projects. |

### Why a custom engine instead of wrapping Sherlock?

- ANON needs structured evidence (HTTP status, rule used, negative-control result,
  WAF/block classification, confidence, reasons) rather than CLI text parsing.
- Sherlock's browser User-Agent headers and cookie entries are not reused; ANON
  identifies itself honestly as `ANON/1.0.6`.
- Rule-based "found" results are prone to soft-404/login-wall false positives.
  ANON adds a **negative control**: a random pattern-compatible nonexistent handle
  is probed with the same rule; if it also matches, the finding is discarded. If
  the control cannot be completed, the finding is downgraded to `LOW`.
- The site manifest is MIT-licensed data; attribution is preserved. The manifest is
  unmodified, pinned, and refreshable with `scripts/update_sherlock_data.sh`.

### Known manifest handling

- 4 native sites were removed from probing to avoid duplicates: GitHub, GitLab,
  Hacker News, Keybase (implemented through structured APIs).
- 2 manifest entries are excluded by policy: Discord (probing used an
  unauthenticated username-availability endpoint for account enumeration) and
  Holopin (authentication endpoint). These are not public profile checks.
- NSFW entries (24) are excluded unless `sources.username.include_nsfw: true`.
- Python-only regex constructs (e.g. lookahead) are ignored for per-site regex
  checks; the global username validator and target-service behavior still apply.
- Missing-user redirect rules (`response_url`) are evaluated without following
  redirects and must match the documented error URL; non-matching redirects are
  uncertain rather than "found".

## Person intelligence tools

| Project | License | Snapshot | Evaluation | Decision |
|---|---|---|---|---|
| [smicallef/spiderfoot](https://github.com/smicallef/spiderfoot) | MIT | ~25.9k / 2026-04-13 | Mature Python automation platform with web UI, 200+ modules, correlation rules and a server/DB model. Powerful but heavy to embed in a Go CLI; many modules need API keys. | **Not embedded.** Referenced for modular automation/correlation ideas. Future external import/export adapters are roadmap, not implemented. |
| [lanmaster53/recon-ng](https://github.com/lanmaster53/recon-ng) | GPL-3.0 | ~6.1k / 2026-10-05 | Interactive Python framework with modules/marketplace. GPL-3.0 obligations and separate runtime; overlapping engine. | **Rejected** for embedding. |
| Maltego CE | Proprietary (free Community Edition with license limits) | — | Graph/UI platform with commercial licensing and transform ecosystem constraints. | **Not integrated.** |
| [lockfale/OSINT-Framework](https://github.com/lockfale/OSINT-Framework) (originally OSINT Framework) | MIT | ~12.7k / 2026-10-31 | Directory/link map of OSINT resources, not a collection engine. | **Conceptual reference** for source landscape; no code/data used. |
| Wikipedia / Wikidata APIs | CC0 / CC BY-SA data; public MediaWiki APIs | — | Structured, documented public APIs; encyclopedic mentions are clearly labelled candidates/mentions. | **Integrated natively** (search APIs only). |
| GitHub user search | GitHub REST API terms | — | Official API; candidates filtered by display-name similarity and flagged `profile_candidate`. | **Integrated natively** (one search per primary name to conserve quota). |
| GitHub CLI (`cli/cli`) | MIT | ~47.9k / 2026-12-30 | Useful auth helper. | **Not shelled out.** ANON speaks to the REST API directly and never invokes `gh auth token` itself. |

## Email intelligence tools

| Project | License | Snapshot | Evaluation | Decision |
|---|---|---|---|---|
| [megadose/holehe](https://github.com/megadose/holehe) | GPL-3.0 | ~16.3k / last push 2024-09-10 | Tests whether an email is registered on sites via password-recovery/account-existence flows. This is account enumeration and conflicts with ANON's explicit policy; inactive since 2024. | **Rejected** (policy + GPL + staleness). |
| [khast3x/h8mail](https://github.com/khast3x/h8mail) | GitHub reports `NOASSERTION` (no clear SPDX license) | ~5.5k / last push 2023-08-15 | Breach-hunting tool oriented to local breach files/premium providers and credential exposure. Stale, license ambiguity, scope beyond non-invasive public references. | **Rejected.** Use official HIBP API (breach names only) when the operator configures a key. |
| [laramies/theHarvester](https://github.com/laramies/theHarvester) | GPL-2.0 | ~18.8k / 2026-12-29 (active) | Active Python tool for emails, subdomains, hosts and names. GPL-2.0 and separate runtime; its domain/email discovery scope overlaps only partly with identity intelligence. | **Not embedded.** ANON's email module implements DNS MX/SPF/DMARC analysis and public-reference checks natively. |
| [mxrch/GHunt](https://github.com/mxrch/GHunt) | GitHub reports `NOASSERTION` / custom license | ~20.2k / 2026-04-10 | Google account OSINT requiring authenticated Google session/cookies and relying on platform-internal endpoints. | **Rejected** (authentication/platform policy + custom license). |
| Have I Been Pwned API v3 | Commercial API terms | — | Official documented breached-account API; `truncateResponse=true` returns breach names only. | **Integrated optionally.** Requires `HIBP_API_KEY`; skipped with a clear note when absent. No passwords or credential records are requested or stored. |
| Gravatar public profile endpoint | Automattic/Gravatar terms | — | Public profile lookup keyed by MD5 hash of the email address. | **Integrated**, enabled by default; documented privacy trade-off; can be disabled. |
| `gitleaks/gitleaks` | MIT | ~32.3k / 2026-12-09 | Secret scanning of repositories. ANON investigates public identity, does not clone repositories or search for secrets. | **Not invoked** (out of scope). |

## Web search and social sources

No search-engine HTML scraping, CAPTCHA solving or anti-bot evasion is used.
Integrated providers:

- **DuckDuckGo Instant Answer API** — free, no key, limited coverage (instant
  answers/related topics, not a general web index).
- **Hacker News Algolia Search API** — public full-text search over public stories
  and comments.
- **Brave Search API** — official API, requires subscription token, disabled by
  default.
- **Serper.dev** — contracted search API, requires key, disabled by default.
- **SearXNG** — operator-supplied instance, JSON output must be enabled; URL
  configured via `sources.web.searxng_url` or `ANON_SEARXNG_URL`.
- **Hacker News Firebase API**, **GitLab API v4**, **Keybase lookup API** — public
  structured profile lookups by exact username.
- **GitHub REST API** — official; optional token increases quotas.

## LinkedIn

LinkedIn appears in the embedded Sherlock manifest (`https://linkedin.com/in/{}`,
status rule) and is part of ANON's 45-site curated username set. The upstream
regex was overridden to accept hyphens/underscores commonly present in public
`/in/` slugs. At review time LinkedIn refused unauthenticated automated profile
requests with HTTP 999, an authwall/login redirect or an HTTP 200
`Checking your browser - reCAPTCHA` page. ANON classifies those as `blocked` and
never logs in, spoofs a browser, solves the challenge or bypasses the authwall.
Public LinkedIn profile links can instead be discovered through permitted search
APIs: when Brave, Serper.dev or SearXNG is configured, the web module runs
`site:linkedin.com/in "<target>"` for username/person targets and stores only
normalized `/in/<slug>` results as LOW-confidence mention leads.

## Dependency licenses

Direct Go dependencies: Cobra (Apache-2.0), pflag (BSD-3-Clause), yaml.v3
(MIT/Apache-2.0), `modernc.org/sqlite` (BSD-3-Clause), `golang.org/x/net`,
`golang.org/x/text`, `golang.org/x/term`, `golang.org/x/sys` (BSD-3-Clause).
Indirect modules are listed in [`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md)
and pinned in `go.sum`.

## Maintenance and review checklist

- The embedded manifest is a snapshot and will age. Refresh deliberately with
  `scripts/update_sherlock_data.sh`, review the diff, run all tests and record the
  new commit/date in `data/SNAPSHOT.md` and `data/embed.go`.
- APIs and site defenses change. Every failure is reported per source; ANON never
  converts blocked/error responses into evidence.
- Re-evaluate archived tools and licenses before adding future adapters. Existing
  docs do not imply future integrations are implemented.
