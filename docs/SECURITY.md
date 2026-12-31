# Security, Ethics and Data Handling

## Scope and acceptable use

ANON is a **public-source** digital identity intelligence tool. It is intended for
lawful, authorized research: due diligence, fraud/abuse investigation where
permitted, brand/account discovery on behalf of a client, research on public
figures, self-audit of one's own footprint, and defensive OSINT training.

You are responsible for complying with applicable law (privacy, data protection,
computer misuse, consumer protection), contractual terms of the services queried,
and the rights of data subjects. Do not use ANON to harass, stalk, dox, threaten,
discriminate, attempt unauthorized access, or process data without a lawful basis.

## Hard prohibitions implemented in the design

ANON does **not**:

- authenticate into third-party services, submit credentials, or use stolen
  cookies/sessions;
- enumerate accounts through registration, password-recovery, "username
  availability", or other account-existence endpoints (this is why Holehe-style
  checks and the manifest's Discord/Holopin entries are excluded);
- perform brute force, credential stuffing, password guessing or password
  recovery;
- solve or bypass CAPTCHAs, WAFs, bot challenges or rate limits, or rotate
  proxies/user agents to evade detection;
- scrape search engine result pages or other pages in bulk; web search uses
  permitted APIs only;
- log into LinkedIn, bypass its authwall/login wall, or solve its reCAPTCHA
  challenge; LinkedIn refusals (HTTP 999, authwall, browser check) are reported
  as `blocked`, and LinkedIn profiles may only surface through the public-page
  probe or a configured search API's `site:linkedin.com/in` results;
- collect private data, access non-public repositories/accounts, or exploit
  vulnerabilities. GitHub commit-search results are filtered with the API's
  `repository.private` / `repository.visibility` metadata: commits from private
  or internal repositories visible to an operator token are discarded before any
  evidence, report or database row is created (only an aggregate ignored count is
  kept in the source note);
- request, download, store or display passwords, hashes, tokens, cookies or
  credential dumps. HIBP lookups set `truncateResponse=true` (breach names only);
- clone or scan repositories for secrets (Gitleaks is not invoked);
- automatically assume that accounts sharing a handle or name belong to one
  person.

When a source blocks ANON (401/403/407/451, WAF/challenge, 429) the result is
`blocked`/`rate_limited`/`uncertain`, never evidence. The User-Agent honestly
identifies ANON. Manifest browser-spoofing headers/cookies are intentionally not
used.

## Ethical safeguards against false positives

- **Negative-control validation** for every rule-based username finding: a
  random pattern-compatible nonexistent handle is probed with the same rule.
  - If the control also matches, the target finding is discarded (`uncertain`).
  - If the control cannot be completed (blocked/rate-limited/error), the finding
    is downgraded to `LOW`.
  - A passing control is recorded in reasons/metadata.
- **WAF/challenge detection** runs before rule evaluation; challenge/block pages
  cannot become profiles.
- **Off-domain redirect guard** prevents login/parked pages on other domains from
  being mistaken for profiles.
- **Confidence and limitations** are displayed on every evidence item and
  relationship; handle-only matches never become `VERIFIED`.
- **Explicit candidate labels** (`profile_candidate`) for same-name search hits;
  per-edge limitations warn about display-name collisions, self-declared links
  and spoofable Git author emails.

## Secret handling

| Secret | Storage / transport | Safeguards |
|---|---|---|
| GitHub token | `api_keys.github` or env `GITHUB_TOKEN`/`GH_TOKEN`/`ANON_GITHUB_TOKEN` | Sent as `Authorization: Bearer`; never logged; authenticated requests bypass cache; errors scrub configured secret values; masked in config output. Commit search results are visibility-filtered: private/internal repositories accessible to the token are never emitted as evidence (only an aggregate ignored count appears in the source note) |
| HIBP key | `api_keys.hibp` or env `HIBP_API_KEY`/`ANON_HIBP_API_KEY` | Sent as `hibp-api-key`; skipped when absent; authenticated requests bypass cache |
| Brave key | `api_keys.brave` or env | Sent as `X-Subscription-Token`; masked/redacted |
| Serper key | `api_keys.serper` or env | Sent as `X-API-KEY`; masked/redacted |
| SearXNG URL query/userinfo | `sources.web.searxng_url` | Query/userinfo masked in `config show`/`get` |

Additional protections:

- Config file written atomically with mode `0600` (directory `0700`).
- `anon config set` edits only raw file content; environment secrets are never
  persisted.
- `gh auth token` is never executed automatically; no credential helper scraping.
- HTTP transport errors include only method + host, never full URL/query paths
  (emails/paths/query keys do not leak into error notes).
- API clients map error responses to status/message without embedding bodies or
  request headers.
- Reports/exports contain no HTTP request headers, API keys or cookies. Reports
  never prompt for credentials.
- `anon update` only checks GitHub Releases; it does not download or execute
  binaries.

If a token is ever pasted into a shell, issue tracker or log, revoke/rotate it
immediately.

## Storage security and data protection

- SQLite database at `~/.local/share/anon/anon.db` (directory `0700`); exports
  `results/<id>.json` and reports `reports/<id>.<ext>` written `0600` into `0700`
  directories created by ANON.
- Reports/exports may contain personal data (names, public emails, profile URLs,
  breach names). Apply retention limits, access controls, encryption at rest and
  data-subject request procedures appropriate to your jurisdiction.
- HTML reports are self-contained (no external fonts/scripts/CDNs) and escape all
  evidence text via `html/template`; only validated `http(s)` URLs are rendered as
  links with `rel="noopener noreferrer nofollow"`. No JavaScript is included.
- CSV cells beginning with spreadsheet formula characters (`=`, `+`, `-`, `@`)
  are not modified by ANON; open exported CSV in a safe viewer if evidence is
  untrusted.
- Cached responses store only public response data with sanitized headers; no
  `Set-Cookie` or auth data.
- Removing local data: delete the database, `results/`, `reports/` and the
  config file. There is no remote telemetry or cloud sync.

## Network threat model / SSRF notes

- Target URLs come from validated usernames, email addresses, names and manifest
  entries; site probes use `http(s)` only.
- The operator can configure a custom manifest (`sources.username.dataset_path`)
  or a SearXNG URL. Treat those as trusted operator input: a malicious manifest
  could point requests at internal hosts. Only load manifests from sources you
  trust.
- Report links are output-only; ANON does not fetch arbitrary user-supplied URLs.
- Third-party response bodies are size-bounded and never executed.

## Auditability

SQLite stores investigations, evidence with source/URL/status/reasons,
relationships with factors/limitations, and module runs with per-source outcomes
and errors. This supports reviewing what was queried, what was found, what was
blocked/uncertain and why a correlation was scored.

## Reporting vulnerabilities

Do not open a public issue containing secrets or personal data. Report security
issues privately to the repository owner (GitHub Security Advisory) with
reproduction steps and affected version. Rotate any exposed credentials first.
