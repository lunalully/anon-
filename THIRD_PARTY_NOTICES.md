# Third-party notices

ANON's own source code is released under the MIT License (see `LICENSE`).
The following third-party components are used or embedded:

## Embedded data

### Sherlock site manifest

- **Project:** Sherlock Project — <https://github.com/sherlock-project/sherlock>
- **File:** `sherlock_project/resources/data.json` (unmodified snapshot at commit `12ee1892a174d26a97718151e79139ed4e2654be`, 2026-12-26)
- **License:** MIT — full text in `data/LICENSE-SHERLOCK.txt`
- **Usage:** ANON embeds the JSON manifest as site-probing rules and evaluates it with its own independent Go engine. No Sherlock Python code is copied or executed.

## Go module dependencies

| Module | Version | License | Why it is used |
|---|---|---|---|
| `github.com/spf13/cobra` | v1.10.2 | Apache-2.0 | CLI command tree, flags, help and shell completion |
| `github.com/spf13/pflag` | v1.0.9 | BSD-3-Clause | POSIX-style flags (indirect via Cobra) |
| `gopkg.in/yaml.v3` | v3.0.1 | MIT / Apache-2.0 | Configuration parsing and writing |
| `modernc.org/sqlite` | v1.64.0 | BSD-3-Clause | Pure-Go SQLite driver for local storage and cache |
| `modernc.org/libc` | v1.80.1 | BSD-3-Clause | Dependency of `modernc.org/sqlite` |
| `golang.org/x/net` | v0.65.0 | BSD-3-Clause | Public Suffix List (`publicsuffix`), IDNA for email domains |
| `golang.org/x/text` | v0.45.0 | BSD-3-Clause | Unicode normalization for name comparison |
| `golang.org/x/term` | v0.49.0 | BSD-3-Clause | TTY detection and terminal size |
| `golang.org/x/sys` | v0.51.0 | BSD-3-Clause | Low-level system calls (indirect) |
| `github.com/mattn/go-isatty` | v0.0.24 | MIT | Terminal detection (indirect) |
| `github.com/inconshreveable/mousetrap` | v1.1.0 | Apache-2.0 | Windows launcher helper (indirect via Cobra) |
| `github.com/dustin/go-humanize` | v1.1.0 | MIT | Dependency of `modernc.org/sqlite` |
| `github.com/google/uuid` | v1.6.0 | BSD-3-Clause | Dependency of `modernc.org/sqlite` |
| `github.com/ncruces/go-strftime` | v1.1.0 | MIT | Dependency of `modernc.org/sqlite` |
| `github.com/remyoudompheng/bigfft` | v0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause | Dependency of `modernc.org/sqlite` |
| `modernc.org/mathutil`, `modernc.org/memory` | v1.7.1 / v1.12.1 | BSD-3-Clause | Dependencies of `modernc.org/sqlite` |

The authoritative dependency set and versions are recorded in `go.mod` and
`go.sum`. Run `go mod graph` or `go list -m all` to inspect transitive modules.

## Public data sources and APIs

ANON queries public services at runtime; it does not vendor their data (apart
from the Sherlock manifest above). Each service retains its own terms and
privacy policy. See `docs/DATA_SOURCES.md` for endpoints, authentication and
limitations, and `docs/OSINT_RESEARCH.md` for the evaluation of OSINT tools
that were considered but not integrated.

## Not bundled

No code or data from Maigret, WhatsMyName, Blackbird, Social Analyzer,
UserSearch, SpiderFoot, Recon-ng, Maltego, Holehe, h8mail, theHarvester,
GHunt or Gitleaks is bundled. See `docs/OSINT_RESEARCH.md` for the reasons.
