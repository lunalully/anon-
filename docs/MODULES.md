# Modules

All seven modules are implemented and covered by tests. Toggle optional modules
with `anon modules disable <id>` / `enable <id>` (or `modules.<id>.enabled` in
`config.yaml`). `correlation` is mandatory and cannot be disabled.

## `username` — Username Intelligence

**Purpose:** find public profiles for a handle using site-specific rules and
validate rule-based hits against a negative control.

- **Dataset:** unmodified pinned Sherlock manifest snapshot embedded from
  `data/sherlock-sites.json` (`data/SNAPSHOT.md`), or a custom Sherlock-format JSON
  set via `sources.username.dataset_path`.
- **Manifest handling:** skips native duplicates (GitHub, GitLab, Hacker News,
  Keybase); excludes Discord (username-availability enumeration endpoint) and
  Holopin (auth endpoint); skips definitions without a supported rule or `{}` URL.
  NSFW sites are excluded unless `sources.username.include_nsfw: true`.
  Of 595 manifest objects: 587 loaded, 4 native, 2 excluded, 2 unsupported, 24 NSFW.
- **Selection:**
  - fast (default): 45 curated sites (all present in the snapshot, including
    LinkedIn);
  - deep (`--deep`): all compatible non-NSFW sites (563, already including
    LinkedIn);
  - `--site name[,name]` (repeatable/comma-separated): explicit manifest site
    names or slugs; unknown names are rejected by the planner; explicitly selected
    NSFW sites error unless NSFW is enabled;
  - `sources.username.max_sites` caps a selection when > 0.
- **Rules evaluated:**
  - `status_code`: JSON-style HTTP semantics; `errorCode`/`error_code` entries are
    documented missing-user codes; default HEAD with GET fallback on 405/501;
  - `message`: GET; any declared missing-profile marker found in the body means
    not found; 2xx without markers is a candidate finding (`content_rule`);
  - `response_url`: request without following redirects; 3xx whose `Location`
    matches `errorUrl` (after `{}` substitution, host/www/path normalization) means
    not found; other redirects are uncertain; 2xx can be a finding;
  - `request_payload` + `request_method` (e.g. POST JSON GraphQL) supported with
    recursive `{}` interpolation.
- **Protections:** 401/403/407, 429, 5xx and 451 are never evidence; 429 is
  `rate_limited`, 5xx is `error`, 401/403/407/451 are `blocked`; WAF/challenge
  fingerprints (Cloudflare, AWS WAF, PerimeterX, Reddit JS challenge, proof-of-work
  pages, DDoS-Guard, "Access Denied"/"Forbidden" titles, LinkedIn login walls,
  "Checking your browser - reCAPTCHA", etc.) mark a probe `blocked`. HTTP **999**
  (non-standard refusal used by LinkedIn) is `blocked`, and redirects ending on
  authwall/checkpoint/login paths are `blocked` rather than evidence. Probes that
  redirect to a different registrable domain are `uncertain` unless the site's
  main domain matches the destination.
- **LinkedIn:** in the curated set and deep set (`https://linkedin.com/in/{slug}`).
  The manifest's alphanumeric-only slug pattern is overridden to
  `^[a-z0-9][a-z0-9_-]{2,99}$` so public slugs with hyphens/underscores are probed
  (dots are skipped). LinkedIn currently refuses unauthenticated automated
  requests with HTTP 999 / authwall / reCAPTCHA, so direct probes usually finish
  as `blocked` (never evidence, never bypassed). Public LinkedIn profile links can
  instead be discovered via the `web` module's `site:linkedin.com/in` search when
  Brave, Serper or SearXNG is configured (see below).
- **Negative control:** every rule-based finding triggers a second probe with a
  random pattern-compatible handle:
  - control also "found" → target finding **discarded** (`uncertain`, likely
    false positive);
  - control not found → finding kept with reason/metadata `negative_control=passed`;
  - control blocked/rate-limited/error → finding downgraded to `LOW` confidence;
  - control skipped (no pattern-compatible random handle) → kept with a note.
- **Evidence:** `kind=profile`, `module=username`, `source=<site slug>`,
  `label=<site name>`, `value=<normalized username>`, `url=<profile URL>`,
  `http_status`, title snippet, `confidence` (`MEDIUM` for content rules, `LOW` for
  status/redirect rules, downgraded on failed validation), reasons, `metadata`:
  platform, rule, method, final URL, negative_control. Notes warn that shared
  usernames are common and the original URL must be reviewed.
- **Source statuses:** `ok`, `not_found`, `skipped` (regex mismatch), `blocked`,
  `rate_limited`, `uncertain`, `error`, `cancelled`. `skipped` does not count as a
  source checked.
- **Not done:** browser UA spoofing, cookies from the manifest, CAPTCHA solving,
  proxy rotation, retries against throttling.
- **Config:** `modules.username.{enabled,max_concurrency}`,
  `sources.username.{dataset_path,include_nsfw,max_sites}`.
- **Known limits:** upstream rules rot; some sites block datacenter/Go clients;
  hostname/false-negative trade-offs favor conservatism. `LOW`/`MEDIUM` findings
  are leads, not ownership proof.

## `person` — Person Intelligence

**Purpose:** discover candidate public mentions and profiles for a name or name
variant.

- **Sources:** Wikipedia search API (language from
  `sources.person.wikipedia_lang`), Wikidata `wbsearchentities`, GitHub user
  search on the primary name only.
- **Name matching helper (`NameMatch`):** normalized token equality, reordered
  equality, or containment of query tokens with ≤ 2 extra display tokens; empty
  display name falls back to login equality for single-token queries.
- **Evidence:**
  - Wikipedia: `kind=mention`, `source=wikipedia`, title, canonical article URL,
    stripped snippet; confidence `MEDIUM` when the base title equals the queried
    name, otherwise `LOW`;
  - Wikidata: `kind=mention`, `source=wikidata`, `Label (QID)`, entity URL,
    description; `MEDIUM` on exact label, otherwise `LOW`;
  - GitHub candidates: `kind=profile_candidate`, `source=github`, label
    "GitHub profile (candidate)", login/URL/bio/links/website/email/followers;
    only search hits whose profile display name passes `NameMatch` are retained
    (404s skipped); confidence `MEDIUM` on exact normalized name match, else `LOW`;
    attributes `candidate=true`, `query_origin=name_search`.
- **Planning:** normal `person` = person + web for the primary name. Deep adds up
  to 5 generated name variants (person + web each) and up to 8 derived handle
  candidates probed through `github` and curated `username` (non-deep). GitHub
  user search runs only once per investigation (primary variant) to conserve
  quota; variants record a `skipped` source note for `github_users`.
- **Config:** `modules.person.*`, `sources.person.{wikipedia,wikidata,github_users,
  wikipedia_lang,max_candidates,max_search_hits}`.
- **Limits:** common names have huge collision rates; Wikipedia/Wikidata results
  are mentions, not identity; GitHub candidates may be impersonators or unrelated
  people with the same display name (the live validation run for "Linus Torvalds"
  surfaced several accounts displaying that name — hence candidate labelling).

## `email` — Email Intelligence

**Purpose:** public references associated with an email address without invasive
account testing.

- **Providers (concurrent, bounded by module concurrency):**
  1. **DNS** (`resolver` interface; default `net.DefaultResolver`):
     - `dns:mx`: sorted MX records (`10 mx1.example.com, 20 mx2...`); none → `empty`;
     - `dns:spf`: TXT record starting `v=spf1`; none → `empty`;
     - `dns:dmarc`: TXT `_dmarc.<domain>` starting `v=DMARC1`; policy parsed into
       metadata; none → `empty`;
     - evidence `kind=dns`, `source=dns`, high confidence, metadata domain.
  2. **Gravatar** (`sources.email.gravatar`): GET
     `https://secure.gravatar.com/<md5(lowercase email)>.json`; 404 → not found;
     profile evidence (`source=gravatar`, kind `profile`) with username, display
     name, bio, location, links, profile URL. MD5 is required by the service, not
     used for security.
  3. **Have I Been Pwned** (`sources.email.hibp`): skipped when no
     `api_keys.hibp`/`HIBP_API_KEY`; GET `/api/v3/breachedaccount/<email>?truncateResponse=true`
     with `hibp-api-key`. One `kind=breach` evidence per breach name, URL to HIBP
     breach directory, no credential data requested/stored. 401/429 mapped to
     explicit source errors.
  4. **GitHub commits** (`sources.email.github_commits`,
     `sources.email.max_commits`): commit search `author-email:<email>`;
     commits become `kind=commit`, `source=github`, value `owner/repo@shortsha`,
     author login/display/profile URL, message snippet, metadata sha/repo/date.
     Notes state author emails are self-reported and can be forged. Unauthenticated
     search quota is 10 requests/minute; rate-limit errors are surfaced.
     **Public-only policy:** GitHub's commit search may include private/internal
     repositories visible to an operator token. Every result is checked against
     GitHub's `repository.private` and `repository.visibility` metadata; private
     and internal commits are discarded before evidence construction (no repo
     names/URLs/messages stored), counted only as an "N private/internal commit(s)
     ignored" note. The client over-fetches candidates (up to `max_commits × 4`,
     at least 25, capped at 100) so the public limit is filled when possible.
- **Web references** are collected by the `web` module (planned alongside email).
- **Notes:** email domain classified coarsely (free webmail / disposable /
  custom-other) and an explicit non-invasiveness statement is attached.
- **No:** SMTP probing, password recovery, account registration checks, HIBP
  paste/password payloads, breach credential downloads.
- **Config:** `modules.email.*`, `sources.email.{gravatar,hibp,github_commits,
  max_commits}`, `api_keys.hibp`.

## `social` — Social Intelligence

**Purpose:** API-verified exact-username profiles.

- **Providers:**
  - `hackernews`: Firebase `v0/user/<username>.json`; `null` → not found; JSON
    object with exact id → profile evidence; bio HTML stripped, links extracted;
    metadata karma/created_at.
  - `gitlab`: `/api/v4/users?username=<username>`; selects exact case-insensitive
    username match; fields name/state/bio/location/public_email/website_url/
    organization; URL `web_url`.
  - `keybase`: `/_/api/1.0/user/lookup.json?usernames=<username>`; exact
    case-insensitive username; profile fields; verified proofs (`state == 1`)
    service URLs and website appended to `attributes.links` for explicit
    cross-link correlation; `verified_proofs` count metadata.
- **Evidence:** `kind=profile`, `source=<provider>`, high confidence,
  `verification=api`, from self-declared public fields. Notes: account presence
  verified, ownership not established.
- **Site filter:** `opts.Sites` (used by `anon user --site gitlab,hackernews,...`)
  selects only listed providers.
- **Config:** `modules.social.*`, `sources.social.{hackernews,gitlab,keybase}`.
- **Rate limiting/errors:** 429 → `rate_limited`; 401/403 → `blocked`; not found →
  `not_found`; non-zero Keybase status → `error` source.

## `github` — GitHub Intelligence

**Purpose:** official REST API collection for a public GitHub account.

- **API:** `https://api.github.com` (base URL injectable for tests), headers
  `Accept: application/vnd.github+json`, `X-GitHub-Api-Version: 2022-11-28`,
  optional `Authorization: Bearer <token>` (never logged/cached).
- **Collection:**
  - `GET /users/{login}` → profile evidence (`kind=profile`, `source=github`, high
    confidence): login, name, bio, company, location, public email, blog/website,
    bio URLs, derived Twitter link, followers/following/public repos/gists,
    created/updated timestamps, account type.
  - `GET /users/{login}/repos?type=owner&sort=updated&per_page=100` → owned
    repositories; forks excluded unless `sources.github.include_forks`; sorted by
    stars desc then pushed desc then name; capped at `sources.github.max_repos`.
    Evidence `kind=repository` with URL, description, stars/forks/language/topics/
    archived/pushed_at/homepage link.
  - `GET /users/{login}/orgs?per_page=100` → public organizations, capped at
    `sources.github.max_orgs`; `kind=organization`.
  - Deep only: `GET /users/{login}/events/public?per_page=30` → single
    `kind=activity` evidence with count/latest event type, repo and timestamp; no
    recent events → source `empty`.
- **Not collected:** private repos, emails from commits (see email module), clone/
  scan repository contents, followers lists.
- **Errors:** 404/410 → source `not_found` (profile unavailable; no evidence);
  401 → authentication error; 403/429 with exhausted rate limit/Retry-After →
  `rate_limited` with reset time; 422 → query rejected; others → `error`.
  Sections run concurrently and report independently; profile failure short-
  circuits the task.
- **Config:** `modules.github.*`, `sources.github.{include_forks,max_repos,
  max_orgs}`, `api_keys.github` / `GITHUB_TOKEN`.
- **Token scopes:** no scopes are needed for public data; a classic PAT with no
  scopes or fine-grained read-only token is sufficient. Never commit tokens.

## `web` — Web & Digital Footprint

**Purpose:** public mentions across permitted search APIs.

- **Provider construction** (from `sources.web`): DuckDuckGo Instant Answer,
  Hacker News Algolia, Brave (requires `api_keys.brave`, disabled by default),
  Serper (requires `api_keys.serper`, disabled by default), SearXNG (when
  `searxng_url`/`ANON_SEARXNG_URL` is set).
- **Query:** quoted normalized target, e.g. `"Luna Example"` or `"user@example.com"`.
- **LinkedIn site discovery:** for username and person targets, when at least one
  eligible provider is active (Brave, Serper or SearXNG — **not** DuckDuckGo
  Instant Answer or HN Algolia), ANON also queries
  `site:linkedin.com/in "<target>"`. Only results on `linkedin.com` / subdomains
  under `/in/<slug>` are kept, normalized to `https://www.linkedin.com/in/<slug>`
  (tracking query/extra path removed) and deduplicated. Evidence:
  `kind=mention`, `source=linkedin`, label `LinkedIn profile (web search)`, LOW
  confidence, metadata `discovery=linkedin_site_search`, provider and query. A
  separate `linkedin` SourceRun reports results/errors/empty. If no eligible
  provider is configured, a note explains the requirement (direct LinkedIn
  probing is usually refused with HTTP 999/authwall; see username module). Email
  targets do not run this query.
- **Providers:**
  - DuckDuckGo Instant Answer: abstract, direct results, related topics
    (including nested groups), HTML stripped, URL validated; provider metadata
    notes instant_answer/result/related_topic and abstract source.
  - Hacker News Algolia: `/api/v1/search?query=...&hitsPerPage=...&tags=(story,comment)`;
    stories link to external URL, comments link to HN item; HTML stripped;
    `hn_item`, author, created_at metadata.
  - Brave: `/res/v1/web/search` with `X-Subscription-Token`, `count`, moderate
    safesearch.
  - Serper: POST `/search` with `X-API-KEY`, `{"q": ..., "num": ...}`.
  - SearXNG: `<url>/search?q=...&format=json`; non-JSON response produces an
    actionable error (JSON format must be enabled on the instance).
- **Deduplication:** canonical URL key (lowercase host, trailing slash trimmed,
  fragment removed) across providers; each provider's evidence limited by
  `sources.web.max_results`; global cap 60.
- **Evidence:** `kind=mention`, `module=web`, `source=<provider>`, label e.g.
  "DuckDuckGo result"/"Hacker News mention", title/value, URL, stripped snippet,
  low confidence, metadata provider/query/published_at/etc. Notes say search
  results/mentions are not identity confirmation. LinkedIn discovery evidence
  uses `source=linkedin` and label `LinkedIn profile (web search)`.
- **Errors:** missing keys → `skipped` (no request); rate limit → `rate_limited`;
  auth/quota errors → `error` with a safe message (no keys); independent providers
  continue.
- **No scraping of search HTML pages, no CAPTCHA bypass, no browser automation,
  no LinkedIn login/authwall circumvention.** LinkedIn discovery relies on a
  configured search API's index (`site:` query) or the direct public-page probe.
- **Config:** `modules.web.*`, `sources.web.{duckduckgo,hackernews,brave,serper,
  searxng_url,max_results}`, `api_keys.{brave,serper}`. To enable LinkedIn web
  discovery: configure `api_keys.serper`/`SERPER_API_KEY` (with
  `sources.web.serper: true`), `api_keys.brave`/`BRAVE_API_KEY` (with
  `sources.web.brave: true`), or `sources.web.searxng_url`/`ANON_SEARXNG_URL`.

## `correlation` — Correlation Engine

Analyzer invoked after collection; see [`CONFIDENCE.md`](CONFIDENCE.md) and
[`ARCHITECTURE.md`](ARCHITECTURE.md#7-correlation-pipeline).

- Inputs: all collected evidence (already deduplicated/annotated).
- Outputs: relationships with kind (`username_match`, `name_match`,
  `email_match`, `email_commit`, `explicit_cross_link`, `shared_website_domain`,
  `website_match`), status, confidence, score, factors, evidence IDs, limitations.
- Deterministic and side-effect free; safe to re-run from `analyze`/`report`.
- Shared display names alone never create an edge. Generic platform domains
  (GitHub, GitLab, Twitter/X, etc.) never count as a shared personal website.
- Known limits: self-declared profile fields can be stale/spoofed; the model makes
  no ownership determination; factor weights are documented judgement calls.

## Source failure semantics

| SourceRun status | Meaning | Counts as source checked? |
|---|---|---|
| `ok` | Source returned evidence | yes |
| `not_found` | Valid lookup, no matching record | yes |
| `empty` | No records/results (DNS records absent, zero hits, no events) | yes |
| `skipped` | Disabled, missing key/configuration, regex mismatch, not applicable | no |
| `blocked` | 401/403/407/451 or WAF/challenge page | yes |
| `rate_limited` | HTTP 429 or API rate-limit error | yes |
| `uncertain` | Ambiguous rule/redirect/negative-control failure | yes |
| `error` | Transport, server, parse or API error | yes |
| `cancelled` | Context cancelled | yes (task marked cancelled) |
