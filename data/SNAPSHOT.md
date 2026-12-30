# Embedded data snapshot

## `sherlock-sites.json`

- **Upstream:** [sherlock-project/sherlock](https://github.com/sherlock-project/sherlock)
- **File:** `sherlock_project/resources/data.json`
- **Pinned commit:** `12ee1892a174d26a97718151e79139ed4e2654be` (2026-12-26)
- **Snapshot taken:** 2026-12-30
- **License:** MIT (see `LICENSE-SHERLOCK.txt`)
- **Objects in snapshot:** 595 site definitions (the `$schema` key is metadata, not a site)

ANON embeds this manifest unmodified and implements its **own** probe engine,
validation, WAF/block detection, rate limiting, normalization and correlation.
ANON does not execute Sherlock code and does not require Python.

To refresh the snapshot during development:

```bash
./scripts/update_sherlock_data.sh
```

The script resolves the latest commit touching the manifest, downloads that
exact revision, validates the JSON and updates `data/embed.go`. Review the
diff before committing: upstream rules can change or rot over time.

## Why Sherlock's manifest?

The research notes in `docs/OSINT_RESEARCH.md` compare Sherlock, Maigret,
WhatsMyName, Blackbird, Social Analyzer and others. Sherlock's manifest was
selected because it is MIT-licensed, actively maintained, compact (~126 KB),
and its rule format (status code, missing-content markers, redirect rules)
can be evaluated by a transparent native engine. Maigret's database is much
larger (~11 MB, 32k sites) and would multiply probe volume with a higher
chance of duplicates and stale targets; WhatsMyName was archived in November
2026. ANON still lets operators point `sources.username.dataset_path` at a
custom Sherlock-format manifest.
