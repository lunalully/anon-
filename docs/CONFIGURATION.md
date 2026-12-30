# Configuration Reference

## Location and precedence

1. Built-in defaults (no file required).
2. YAML from `--config <path>` → `$ANON_CONFIG` → `~/.config/anon/config.yaml`
   (XDG config dir respected via `os.UserConfigDir`).
3. Environment overrides (listed below).

Unknown YAML keys are rejected (strict decoding), durations accept Go strings
(`20s`, `5m`, `24h`) or integer seconds, and the complete effective configuration
is validated before use. `~` is expanded for paths. A malformed config fails
closed with a clear error.

Create a complete annotated starting point with `anon config init` (mode `0600`).
A commented example lives at [`configs/config.example.yaml`](../configs/config.example.yaml).

## Environment variables

| Variable | Overrides | Notes |
|---|---|---|
| `ANON_CONFIG` | config file path | Used when `--config` is absent |
| `ANON_GITHUB_TOKEN`, `GITHUB_TOKEN`, `GH_TOKEN` | `api_keys.github` | First non-empty wins. `gh auth token` is never executed automatically |
| `ANON_HIBP_API_KEY`, `HIBP_API_KEY` | `api_keys.hibp` | Required for HIBP breach-name checks |
| `ANON_BRAVE_API_KEY`, `BRAVE_API_KEY` | `api_keys.brave` | Used when `sources.web.brave: true` |
| `ANON_SERPER_API_KEY`, `SERPER_API_KEY` | `api_keys.serper` | Used when `sources.web.serper: true` |
| `ANON_SEARXNG_URL` | `sources.web.searxng_url` | Enables the SearXNG provider |
| `NO_COLOR` | visual color | Any non-empty value disables ANSI color (when TTY) |

Environment values override file values for the effective run. They are **never**
persisted by `anon config set`, and are masked by `config show` / `config get`.
`anon update` reads the config file only for the GitHub token (plus environment
overrides) without opening the database.

## Top-level settings

| Key | Default | Allowed / notes |
|---|---|---|
| `version` | `1` | Must be `1` |
| `language` | `en` | `en`, `en-US`, `en-GB` → `en`; `pt`, `pt-BR` → `pt-BR`. Controls interface labels/banner; evidence text remains English |
| `workers` | `8` | 1–64; global concurrent module tasks |
| `timeout` | `20s` | >0 to 5m; per HTTP request |
| `investigation_timeout` | `5m` | ≥ `timeout`, ≤ 2h; whole-run budget; partial results kept on expiry |
| `reports_dir` | `./reports` | Non-empty; output for `anon report` unless `--out` |
| `storage.database` | `~/.local/share/anon/anon.db` | SQLite path; parent directories created `0700` |
| `storage.results_dir` | `./results` | JSON exports; `anon analyze ./results/` reads it |

Relative paths are resolved from the process working directory at use time;
`~` is expanded.

## Cache

| Key | Default | Notes |
|---|---|---|
| `cache.enabled` | `true` | false disables both reads and writes of the HTTP cache |
| `cache.ttl` | `24h` | Must be positive; cache entries expire after this |
| `cache.max_entries` | `5000` | ≥0; 0 means no count-based pruning. Expired entries are pruned on startup |

Only unauthenticated public GET 2xx responses (not containing
`Cache-Control: no-store/private`, not truncated) are cached. Requests with
`Authorization`, `Cookie`, `X-API-Key`, `X-Subscription-Token` or `hibp-api-key`
bypass the cache. Setting a short TTL or disabling the cache gives the freshest
results.

## API keys (`api_keys`)

```yaml
api_keys:
  github: ""   # optional — GITHUB_TOKEN
  hibp: ""     # required for HIBP — HIBP_API_KEY
  brave: ""    # requires sources.web.brave: true — BRAVE_API_KEY
  serper: ""   # requires sources.web.serper: true — SERPER_API_KEY
```

Prefer environment variables (not written to disk/shell history if exported from
a secret manager). File mode is `0600`; never commit `config.yaml`.

## Modules

Each module has `enabled` and `max_concurrency` (1–64):

| Key prefix | Default enabled | Default concurrency | Role |
|---|---|---|---|
| `modules.username` | `true` | `12` | Site-rule fan-out per task |
| `modules.person` | `true` | `3` | Wikipedia/Wikidata/GitHub-search jobs |
| `modules.email` | `true` | `4` | DNS/Gravatar/HIBP/GitHub-commit providers |
| `modules.social` | `true` | `4` | Hacker News/GitLab/Keybase providers |
| `modules.github` | `true` | `2` | Global task limit for GitHub module tasks; sections also run concurrently |
| `modules.web` | `true` | `3` | Web module task concurrency; providers within a task run concurrently |
| `modules.correlation` | `true` | `1` | Analyzer; `enabled: false` is rejected |

Toggle via CLI: `anon modules disable web`, `anon modules enable web`.
Planner skips disabled modules; dedicated commands (`github`, `social`, `person`,
`email`) fail with guidance if their primary module is disabled.

## Sources

### `sources.username`

| Key | Default | Notes |
|---|---|---|
| `dataset_path` | `""` | Empty → embedded pinned snapshot. Non-empty path → custom Sherlock-format JSON manifest (validated on load) |
| `include_nsfw` | `false` | When false, adult/NSFW sites are excluded from all selections and explicit selection errors |
| `max_sites` | `0` | 0 = no cap; N>0 caps selected sites per task (after filtering) |

### `sources.person`

| Key | Default | Notes |
|---|---|---|
| `wikipedia` | `true` | Wikipedia search API |
| `wikidata` | `true` | Wikidata `wbsearchentities` |
| `github_users` | `true` | GitHub user search; only on primary variant |
| `wikipedia_lang` | `en` | Language code for Wikipedia/Wikidata (validated `[a-z][a-z0-9-]{1,15}` at use, fallback `en`) |
| `max_candidates` | `5` | 1–25; GitHub candidates fetched and Wikidata result limit |
| `max_search_hits` | `10` | 1–50; Wikipedia search limit |

### `sources.email`

| Key | Default | Notes |
|---|---|---|
| `gravatar` | `true` | Sends `MD5(lowercase email)` to Gravatar; disable to avoid this disclosure |
| `hibp` | `true` | With no key, source is `skipped` with an explicit note; no request |
| `github_commits` | `true` | Uses GitHub commit search quota (10/min unauthenticated) |
| `max_commits` | `10` | 1–50; page size for commit search |

### `sources.social`

| Key | Default | Notes |
|---|---|---|
| `hackernews` | `true` | Firebase user lookup |
| `gitlab` | `true` | GitLab.com public users API |
| `keybase` | `true` | Keybase public lookup API |

### `sources.github`

| Key | Default | Notes |
|---|---|---|
| `include_forks` | `false` | Include forked repositories in repository evidence |
| `max_repos` | `20` | 1–100; top owned repos after sorting by stars/push/name |
| `max_orgs` | `10` | 0–100; public organizations retained |

Repository fetch reads at most the first 100 owned repos from the API.

### `sources.web`

| Key | Default | Notes |
|---|---|---|
| `duckduckgo` | `true` | Instant Answer API; limited coverage, no key |
| `hackernews` | `true` | HN Algolia stories/comments search |
| `brave` | `false` | Official Brave Search API; requires Brave key |
| `serper` | `false` | Serper.dev; requires Serper key |
| `searxng_url` | `""` | `http(s)://` base URL of an operator-supplied SearXNG with JSON format enabled |
| `max_results` | `10` | 1–50 per provider; module also caps total evidence at 60 |

Enabling `brave`/`serper` without a key does not fail the run; the provider is
reported as `skipped` with a configuration note.

**LinkedIn discovery:** direct LinkedIn profile probing (`linkedin.com/in/...`,
included in the curated username set) is normally refused by LinkedIn with HTTP
999/authwall/reCAPTCHA and is reported as `blocked`. To surface public LinkedIn
profile links, configure at least one site-search-capable provider — Brave
(`sources.web.brave: true` + `api_keys.brave`), Serper
(`sources.web.serper: true` + `api_keys.serper`) or SearXNG
(`sources.web.searxng_url`). For username and person targets the web module then
runs `site:linkedin.com/in "<target>"` and adds LOW-confidence
`LinkedIn profile (web search)` mention evidence. DuckDuckGo Instant Answer and
Hacker News Algolia are not used for this site query.

## UI

| Key | Default | Notes |
|---|---|---|
| `color` | `true` | Truecolor green palette; automatically disabled for non-TTY, `NO_COLOR`, `TERM=dumb`, `--no-color` |
| `animations` | `true` | Live spinner/progress on TTY; off → plain completion lines |
| `spinner` | `true` | Spinner master switch |
| `compact` | `false` | Reserved compact preference (parsed/validated; current CLI layout uses the standard renderer) |

## Configuration commands

```bash
anon config path
anon config show
anon config get workers
anon config set workers 12
anon config set timeout 30s
anon config set language pt-BR
anon config set sources.web.brave true
anon config set api_keys.brave '"your-brave-token"'
anon config set modules.github.max_concurrency 1
anon config init --force
```

`config set` behavior:

- Reads the raw YAML file (or seeds default keys if the file is missing).
- Sets the dotted path, validates the whole candidate config (unknown keys fail).
- Writes atomically via a temp file in the config directory, `0600`.
- On failure, the existing file is untouched.
- Rewrites YAML in canonical form; manual comments in the file are not preserved.
- Never copies environment secrets into the file.
- String values that YAML would parse as another type (e.g. numeric-only API
  tokens, values containing `: `) should be YAML-quoted inside the argument:
  `'"123456"'`.

## Example: private SearXNG + Brave + GitHub token via environment

```bash
export GITHUB_TOKEN="$(secret-tool lookup service github token)"   # your choice of secret manager
export BRAVE_API_KEY="..."
export ANON_SEARXNG_URL="https://searx.example.org"
anon config set sources.web.brave true
anon config set sources.web.duckduckgo false
anon user luna --deep
```
