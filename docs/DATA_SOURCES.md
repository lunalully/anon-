# Data Sources

ANON only queries sources listed here (or a manifest supplied by the operator).
All API endpoints are public/https; optional keys come from configuration or
environment variables. This document describes what is requested and stored.

## Summary table

| Module | Source | Endpoint(s) | Auth | Stored evidence fields |
|---|---|---|---|---|
| username | Manifest site rules | Per-site URL/probe from `data/sherlock-sites.json` | None | Site, profile URL, HTTP status, page title, rule type, negative-control result, confidence/reasons |
| username | LinkedIn (direct public-page probe) | `https://linkedin.com/in/{slug}` (manifest rule, GET) | None | Usually no evidence: automated unauthenticated requests are refused with HTTP 999, authwall/login redirects or a reCAPTCHA browser check, all classified `blocked` |
| person | Wikipedia | `https://<lang>.wikipedia.org/w/api.php` (`action=query&list=search`) | None | Title, article URL, snippet, page id, word count, timestamp |
| person | Wikidata | `https://www.wikidata.org/w/api.php` (`action=wbsearchentities`) | None | QID, label, description, entity URL, match info |
| person | GitHub user search | `https://api.github.com/search/users`, `/users/{login}` | Optional Bearer token | Candidate login, profile URL, display name, bio, links, location, company, public email, followers/repo counts, created_at |
| email | DNS | System resolver (`LookupMX`, `LookupTXT`) | None | MX hosts/preferences, SPF record, DMARC record + policy |
| email | Gravatar | `https://secure.gravatar.com/<md5(email)>.json` | None | Profile URL, username, display name, bio, location, URLs, hash |
| email | Have I Been Pwned | `https://haveibeenpwned.com/api/v3/breachedaccount/<email>?truncateResponse=true` | `hibp-api-key` header | Breach names only |
| email | GitHub commit search (public repos only) | `https://api.github.com/search/commits?q=author-email:<email>&sort=author-date` | Optional token | SHA, commit URL, repo, author login/profile, display name, message first line, author date — only where `repository.private == false` and visibility is public/unset; private/internal results are discarded before evidence creation |
| social | Hacker News | `https://hacker-news.firebaseio.com/v0/user/<id>.json` | None | Exact user id, created time, karma, stripped about/bio, links in about |
| social | GitLab | `https://gitlab.com/api/v4/users?username=<name>` | None | User id, username, name, state, bio, location, public email, website, organization, created_at, profile URL |
| social | Keybase | `https://keybase.io/_/api/1.0/user/lookup.json?usernames=<name>` | None | User id, username casing, profile name/location/bio/website, verified proof service URLs, created time |
| github | GitHub REST | `/users/{login}`, `/users/{login}/repos`, `/users/{login}/orgs`, `/users/{login}/events/public` | Optional Bearer token | Profile fields, repos, orgs, recent public events summary |
| web | DuckDuckGo Instant Answer | `https://api.duckduckgo.com/?q=...&format=json&no_html=1&skip_disambig=1` | None | Heading/abstract/results/related topics, URLs, snippets |
| web | Hacker News Algolia | `https://hn.algolia.com/api/v1/search?query=...&tags=(story,comment)` | None | Story/comment title, URL or HN item URL, stripped snippet, author, date |
| web | Brave Search (optional) | `https://api.search.brave.com/res/v1/web/search` | `X-Subscription-Token` | Title, URL, description, age |
| web | Serper.dev (optional) | `https://serper.dev/search` (POST JSON) | `X-API-KEY` | Title, link, snippet, date |
| web | SearXNG (optional) | `<instance>/search?q=...&format=json` | None (instance-dependent) | Title, URL, content, engine |
| web | LinkedIn profile discovery via site search | `site:linkedin.com/in "<target>"` sent to configured Brave, Serper or SearXNG | Provider key/URL | Normalized `https://www.linkedin.com/in/<slug>` URL, title, snippet, provider, query (`source=linkedin`, kind `mention`, LOW confidence) |
| update | GitHub Releases | `https://api.github.com/repos/lunalully/anon-/releases/latest` | Optional token (needed for private repo) | Tag, release URL, date, notes, asset names (not stored in DB) |

## Request behavior

- **User-Agent:** `ANON/1.0.7 (+https://github.com/lunalully/anon-; public-source OSINT)`.
  No browser impersonation.
- **Rate limiting:** per-host limiter (default 3 concurrent, 120 ms minimum spacing)
  plus module concurrency limits. Throttled/refused responses are reported, not
  retried aggressively.
- **Timeouts:** per-request timeout (`timeout`, default 20s); whole-run budget
  (`investigation_timeout`, default 5m).
- **Bodies:** bounded reads (1 MiB default; 512 KiB site probes); truncation is
  flagged; nothing large is stored.
- **Redirects:** followed up to 6 for normal requests, disabled for manifest
  `response_url` rules. Site probes ending on a different registrable domain are
  treated as uncertain.
- **HTTP/1.1** transport is used deliberately to avoid legacy-server HTTP/2 HEAD
  protocol issues. Keep-alives are disabled so late/unsolicited server data on
  idle sockets (e.g. DDoS-Guard challenge HTML) never appears in output; Go's
  standard logger is silenced so transport diagnostics cannot corrupt the live UI.

## Rate limits and quotas (practical notes)

- **GitHub REST (unauthenticated):** 60 core requests/hour and 10 search
  requests/minute (search includes user search and commit search). Each GitHub
  profile task makes 3–4 core requests; person candidate fetches add one per
  candidate; deep person can make 8 additional GitHub profile tasks. Configure
  `GITHUB_TOKEN` for regular use. Authenticated limits and secondary limits are
  governed by GitHub's current documentation.
- **GitHub commit search:** 10 requests/minute unauthenticated (separate search
  quota); raised/limited by token and plan. A `403` with exhausted rate-limit
  headers or `Retry-After` is reported as `rate_limited` with reset time when
  available.
- **Have I Been Pwned:** API key required (paid subscription); 401 key rejection
  and 429 rate limiting are reported per source. No request is made without a key.
- **Brave/Serper:** quotas depend on the operator's plan; 401/402/403/429 are
  mapped to safe error/rate-limit notes without leaking keys.
- **DuckDuckGo, HN Algolia, Wikipedia, Wikidata, GitLab, Keybase, Gravatar:**
  public endpoints used conservatively; unexpected 429/403/5xx responses are
  reported as source status rather than retried in a loop.
- **Site probes:** one request per site (plus optional GET fallback after HEAD
  405/501, and one negative-control request per rule-based finding). Hosts are
  spaced; parallel fan-out is bounded per module.

## LinkedIn

LinkedIn is included in the username manifest and curated fast set
(`45` curated sites; deep has `563`). ANON requests only the public profile URL
`https://linkedin.com/in/<slug>` with its honest User-Agent. At review time
LinkedIn answered existing profiles with **HTTP 999**, non-existent slugs with an
HTTP 200 `Checking your browser - reCAPTCHA` page, and some flows redirect to
`/authwall`. ANON classifies HTTP 999, authwall/checkpoint/login URLs and those
challenge bodies as `blocked`; it does **not** authenticate, spoof browsers,
solve CAPTCHAs or bypass the authwall.

Because direct automated LinkedIn checks are normally refused, ANON also
supports LinkedIn **discovery through configured search APIs**: for username and
person targets, the web module sends `site:linkedin.com/in "<target>"` to Brave,
Serper or a SearXNG instance when one is configured, keeps only `/in/<slug>`
results on LinkedIn hosts, normalizes and deduplicates the URLs, and stores them
as LOW-confidence `mention` evidence (`source=linkedin`, label
`LinkedIn profile (web search)`). Without one of those providers, no LinkedIn
web results are produced. Results are leads to review manually, not identity
confirmation.

## Privacy and data-minimization notes

- **Gravatar:** requires sending `MD5(lowercase email)` to Gravatar. The hash is
  stored in the profile evidence metadata. Disable with
  `sources.email.gravatar: false` if this disclosure is undesirable.
- **HIBP:** requires sending the email address to HIBP; response is truncated to
  breach names. ANON does not request breach details, passwords or hashes.
- **GitHub commit search:** sends the email as a search query to GitHub. Results
  may include author names/logins/repos already public in Git history. Commit
  author emails are self-reported and can be spoofed. When a token is configured,
  GitHub may return commits from private/internal repositories visible to that
  token; ANON checks `repository.private` / `repository.visibility` and discards
  any non-public result before building evidence. Only an aggregate ignored count
  is kept in the source note — never private repository names, URLs or messages.
- **Search providers:** the quoted query (name, username or email) is sent to each
  enabled provider (DuckDuckGo/HN by default; Brave/Serper/SearXNG if configured).
- **Wikipedia/Wikidata:** name queries are sent to Wikimedia public APIs.
- **API keys:** sent only in request headers (`Authorization`, `hibp-api-key`,
  `X-Subscription-Token`, `X-API-KEY`). Keys never enter evidence, reports, logs,
  cache or the database.
- **Caches:** unauthenticated GET responses only; authenticated requests bypass
  cache; response headers stored are limited to a safe allowlist (no cookies).
- **Local data:** evidence, relationships, module audit rows and cache are stored
  in `~/.local/share/anon/anon.db` and exports/reports in the configured
  directories with restrictive permissions. ANON does not upload these files.

## Service terms and licenses

ANON is an independent client of these services. Operators must comply with each
provider's current terms, acceptable-use policies, rate limits and privacy
obligations. Data licenses (e.g. Wikipedia CC BY-SA, Wikidata CC0) apply to the
underlying content; ANON stores short snippets and links for investigative
reference and attribution. See [`SECURITY.md`](SECURITY.md) and the upstream
terms for details.
