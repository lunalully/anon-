# CLI Reference

Binary: `anon` (built from `./cmd/anon`).

```text
anon [global flags] [command] [args] [flags]
```

Global flags (valid before or after subcommands, and after positional arguments):

| Flag | Description |
|---|---|
| `--config <path>` | Config file (default `$ANON_CONFIG` or `~/.config/anon/config.yaml`) |
| `--no-color` | Disable ANSI colors (`NO_COLOR` env is also honored) |
| `-h, --help` | Help for any command |
| `-v, --version` | Print `anon version 1.0.6` |

Terminal behavior adapts automatically: non-TTY output has no color/spinner and
prints plain completion lines; `--json` suppresses all progress output so stdout
is pure JSON.

## Commands

### `anon` (no subcommand)

Interactive console. See [Interactive console](#interactive-console).

### `anon user <username> [flags]`

Investigates a username.

| Flag | Description |
|---|---|
| `--deep` | All 563 compatible non-NSFW manifest sites for explicit handles; adds up to 4 generated orthographic variants (curated username + GitHub) and web search for explicit handles; deep GitHub (events) |
| `--site <name[,name]>` | Restrict to site(s). Manifest names/slugs (`reddit`, `Reddit`, `DEV Community`) or native aliases `github`, `gitlab`, `hackernews`, `keybase`; repeatable and comma-separated. With `--site`, only those sites run; no orthographic variations are generated and web search is not added |
| `--also <a,b>` | Operator-supplied alternate usernames (comma-separated or repeated; max 10). Each alternate gets its own tasks and an `operator_alias` penalty in correlation |
| `--json` | Print the portable investigation JSON to stdout |

Normal (non-deep) user runs: username curated (45 sites, including LinkedIn) +
GitHub + social APIs per target (primary and `--also` handles).

Examples:

```bash
anon user luna
anon user luna --deep
anon user luna --site github
anon user luna --site github,reddit
anon user luna --also luna_dev,lunax
anon user luna --deep --json
```

Invalid usernames (`bad name!`), unknown sites and invalid `--also` values fail
validation before any request/header is printed.

### `anon github <username> [--deep] [--json]`

Official GitHub REST API: public profile, owned repositories, organizations;
`--deep` adds recent public events. Requires the `github` module to be enabled.
`--site`/`--also` are rejected. With no token, GitHub's low unauthenticated quota
applies; rate-limit errors are reported per source.

### `anon social <username> [--json]`

Exact-username lookups on Hacker News, GitLab and Keybase public APIs. Requires the
`social` module. Individual providers can be disabled in config.

### `anon person <name> [--deep] [--json]`

`<name>` may be one or more shell arguments (they are joined with spaces; quoting
is recommended).

- Normal: Wikipedia + Wikidata + GitHub user search (primary), web search on the
  primary name.
- `--deep`: additionally up to 5 name variants (person + web) and up to 8
  name-derived handle candidates probed through GitHub and curated username sites.
  GitHub user search runs once per investigation.

Requires the `person` module. `--site` and `--also` are rejected.

### `anon email <address> [--deep] [--json]`

Validates/normalizes the address and runs: DNS (MX/SPF/DMARC), Gravatar, HIBP
(if key present), GitHub public commit search, and web search providers. `--deep`
uses the same non-invasive sources (documented as deep context); there is no
account-enumeration mode. Requires the `email` module. `--site`/`--also` are
rejected.

### `anon deep <target> [--json]`

Automatic type detection:

| Input shape | Detected kind |
|---|---|
| Valid email address | `deep_email` |
| Contains a space (≥2 name tokens, no leading `@`) | `deep_person` |
| Otherwise | `deep_user` (username) |

Runs the corresponding deep plan. `--also` is rejected here (use
`anon user <name> --deep --also ...`). The `deep` command itself does not expose a
`--site` flag; use `anon user <name> --deep --site ...` to restrict sites.

### `anon analyze <file|dir|investigation-id|target> [--compare <ref>] [--json]`

Reloads previously collected results, re-correlates with the current engine
in memory and compares runs.

- **Directory:** loads all `*.json` investigation exports directly inside the
  directory (invalid files are skipped with a warning). Groups runs by base kind
  (`deep_*` folded to base) + query; each group with ≥2 runs gets a diff between
  its two newest runs.
- **File:** loads one export; no automatic comparison.
- **DB investigation ID:** loads that run (exact ID or a unique ID prefix, e.g. a
  truncated paste) and, when present, the previous run of the same group for
  comparison. An ambiguous prefix fails and lists the matching IDs.
- **DB target:** loads up to 10 recent runs with that exact query (latest first).
- `--compare <ref>`: explicit older comparison reference (ID, target or single
  JSON file). If timestamps indicate the opposite order, the older/newer pair is
  ordered by completion time. Ambiguous directory references are rejected.

The analysis is read-only (nothing is saved back). Diffs report evidence added,
removed, common, and relationships added/removed/changed (status/score).

JSON output shape (`--json`):

```json
{
  "mode": "directory|file|database",
  "investigations": [ /* full Investigation objects, ascending by completion time */ ],
  "comparisons": [ /* analyzer.DiffResult objects */ ],
  "warnings": ["optional skipped-file notes"]
}
```

### `anon report <target|investigation-id> [flags]`

Resolves the investigation by exact ID first, then by **unique ID prefix** (so a
truncated paste such as `inv_20261230t220705_f95a3180c` resolves when it matches
only `…f95a3180ce`; an ambiguous prefix lists the matching IDs and exits 1), then
by latest DB run whose query matches (case-insensitive). Writes a **simple list
of where each finding was found and its link** — no summaries, correlations,
factors or module audit.
By default only the **TXT** report is generated (`anon report <alvo|id>`); use
`--format` to request other formats or `--format all` for all four.

| Flag | Default | Description |
|---|---|---|
| `--format <list>` | `txt` | `html,json,txt,csv` (any comma subset; `text` accepted as `txt`; `all` for every format). Default generates only the simple TXT list |
| `--out <dir>` | `reports_dir` config | Output directory (`~` expanded) |
| `--json` | false | Print generated file paths as JSON (this flag does not change report contents) |

Report contents by format:

```text
# TXT (stdout of the file)
ANON // luna
2026-12-30 20:29 UTC

GitHub — https://github.com/luna
Reddit — https://www.reddit.com/user/luna
Wikipedia article: Luna (singer) — https://en.wikipedia.org/wiki/Luna_(singer)
```

```json
// <id>.json (simple report JSON)
{
  "target": "luna",
  "results": [
    {"name": "GitHub", "link": "https://github.com/luna"}
  ]
}
```

- HTML: minimal dark/neon-green page with target, date and clickable links.
- TXT: one `Name — link` line per finding.
- CSV: two columns `name,link`.
- Only `profile`, `profile_candidate`, `mention`, `commit` and `breach` evidence
  with a valid `http(s)` URL is included; repository/organization/activity/DNS
  rows are omitted. Duplicate URLs are removed and entries are sorted by name.
- The full evidence/correlation model remains in SQLite, in
  `results/<id>.json` (full portable export consumed by `anon analyze`) and in
  investigation `--json` output.

Files are named `<investigation-id>.<ext>`, written atomically (`0600`), directory
created `0700`. The `--json` flag output (paths only) is:

```json
{"investigation_id":"inv_...","query":"luna","kind":"user","files":["/abs/reports/inv_....html", "..."]}
```

Human output prints target, ID and each generated file.

### `anon config [subcommand]`

| Subcommand | Behavior |
|---|---|
| `config` or `config show` | Print effective configuration YAML with secrets masked, plus config path/status header |
| `config init [--force]` | Create complete default `config.yaml` (`0600`, dirs `0700`); refuses to overwrite without `--force` |
| `config path` | Print the resolved config path |
| `config get <dotted.key>` | Print one effective scalar value (secrets masked) |
| `config set <dotted.key> <value>` | Edit one dotted YAML key, validate the complete config, write atomically (`0600`). Unknown keys/sections and invalid values fail without changing the file. Values are parsed as YAML scalars (`true`, `12`, `"..."`); quote numeric-looking strings/tokens |

`config set` modifies only the file's raw keys (seeding defaults when absent) and
never writes environment-provided secrets. Running `config set`/`init` inside an
interactive session reloads runtime configuration.

Keys cover: API keys, enabled sources, workers, timeouts, language, report/results
directories, cache and visual preferences. Full reference:
[`CONFIGURATION.md`](CONFIGURATION.md).

### `anon modules [list|enable <id>|disable <id>] [--json]`

Lists the 7 modules (ID, status, version, name, description). `--json` emits
`{"modules":[ModuleInfo...],"count":7}`. `enable`/`disable` persist
`modules.<id>.enabled` via the validated config writer and reload the runtime.
`correlation` cannot be disabled. Enabling a module whose dependencies are broken
(e.g. invalid custom manifest) is rolled back. Toggles take effect immediately in
interactive mode and for subsequent CLI invocations.

### `anon update [--json]`

Checks `https://api.github.com/repos/lunalully/anon-/releases/latest` (uses
`api_keys.github` / `GITHUB_TOKEN` if set, e.g. for private repositories).
Compares semantic version cores and reports update availability, release URL,
assets and notes. It **never downloads or replaces binaries**. If no release is
published (or a private repository is checked without a token), it reports that
fact rather than failing. JSON fields: `current`, `latest`, `update_available`,
`release_url`, `published_at`, `notes`, `assets`, `note`, `repo`.

### `anon version`

Prints `anon <version> (<GOOS>/<GOARCH>, <Go runtime>)`.

## Exit codes

| Code | Meaning |
|---:|---|
| `0` | Success (including runs with non-fatal partial source/module issues) |
| `1` | Validation, configuration, storage, fatal runtime or incomplete investigation (timeout) |
| `130` | Cancelled by Ctrl+C; partial results saved/exported |

On fatal errors, `--json` commands write nothing to stdout and print a safe error
to stderr. Secrets are redacted from error output.

## Interactive console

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

- Numbers open short guided prompts. `[1]`, `[2]`, `[3]`, `[5]` ask optional deep
  mode (`y/yes/s/sim`); `[7]` defaults to `./results`; `[8]` writes only the simple TXT report.
- Any other line is parsed like a shell command (single/double quotes and
  backslash escapes supported) and executed through a fresh CLI command tree:
  `user luna --deep`, `person "Luna Example"`, `email a@b.com`,
  `analyze ./results`, `report luna --format html`, `modules`, `update`, `config show`, etc.
- Module Manager commands: `enable <id>`, `disable <id>`, `toggle <id>`, `back`/`0`.
- Ctrl+C cancels the running investigation, saves partial results, prints the
  cancellation summary and returns to the prompt.
- `exit`, `quit`, `q`, `0` or EOF leave the console.

## Human output anatomy

After a run: completion line, **Investigation overview** (ID, target, duration,
evidence, unique profiles, sources checked, correlations), **Evidence** table
(module/source/value/confidence/URL; capped at 80 rows), **Identity correlation**
(status, score/100, confidence, kind, edge, contributing factors, limitations;
capped at 40 highest-priority relationships), notes/run issues, and output paths.
When capped, a truncation note points to the reports; full detail is always in
SQLite and the portable `results/<id>.json` export.

## Automation patterns

```bash
# JSON pipeline
anon user luna --site github --json | jq '.relationships[0] | {status, score, factors}'

# Generate reports for the latest run of a target, then list paths
anon report luna --json | jq -r '.files[]'

# Compare exports offline
anon analyze ./results/sweden --json | jq '.comparisons[] | {older_id, newer_id, added: (.evidence.added|length)}'
```

No command accepts API keys as CLI flags; use config or environment variables to
avoid shell history/process-list leakage.
