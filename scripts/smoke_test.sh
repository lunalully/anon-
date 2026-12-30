#!/usr/bin/env bash
# Offline smoke test for the compiled ANON binary. Uses a temporary config,
# database, results and reports directory; never touches the operator's real
# configuration or network-backed investigation commands.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
bin="${1:-${root}/bin/anon}"
if [[ ! -x "$bin" ]]; then
  echo "binary not found or not executable: $bin" >&2
  echo "run: make build" >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
export NO_COLOR=1
cfg="${tmp}/config.yaml"

step() { printf '\033[38;2;77;255;136m[smoke]\033[0m %s\n' "$*"; }

step "version"
"$bin" version | grep -q '^anon 1\.0\.4'

step "config init/set/get/show"
"$bin" config init --config "$cfg" >/dev/null
"$bin" config set workers 6 --config "$cfg" >/dev/null
"$bin" config set storage.database "${tmp}/anon.db" --config "$cfg" >/dev/null
"$bin" config set storage.results_dir "${tmp}/results" --config "$cfg" >/dev/null
"$bin" config set reports_dir "${tmp}/reports" --config "$cfg" >/dev/null
"$bin" config set cache.enabled false --config "$cfg" >/dev/null
[[ "$("$bin" config get workers --config "$cfg")" == "6" ]]
GITHUB_TOKEN=ghp_smoke_secret "$bin" config show --config "$cfg" > "${tmp}/show.yaml"
grep -q 'workers: 6' "${tmp}/show.yaml"
if grep -q 'ghp_smoke_secret' "${tmp}/show.yaml"; then
  echo "secret leaked by config show" >&2
  exit 1
fi

step "modules"
"$bin" modules --json --config "$cfg" > "${tmp}/modules.json"
python3 - "${tmp}/modules.json" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
ids = {m["id"]: m["enabled"] for m in data["modules"]}
expected = {"username", "person", "email", "social", "github", "web", "correlation"}
assert data["count"] == 7 and set(ids) == expected, ids
assert all(ids.values()), ids
PY

step "offline analyze"
mkdir -p "${tmp}/results"
cat > "${tmp}/results/inv_smoke.json" <<'JSON'
{
  "schema_version": "1.0",
  "id": "inv_smoke",
  "anon_version": "1.0.0",
  "kind": "user",
  "query": "smoke_handle",
  "targets": [{"type": "username", "value": "smoke_handle", "origin": "primary", "parent": "smoke_handle"}],
  "options": {},
  "started_at": "2026-01-01T00:00:00Z",
  "completed_at": "2026-01-01T00:00:01Z",
  "duration_ms": 1000,
  "evidence": [
    {
      "id": "ev_smoke",
      "module": "github",
      "source": "github",
      "kind": "profile",
      "label": "GitHub",
      "value": "smoke_handle",
      "url": "https://github.com/smoke_handle",
      "collected_at": "2026-01-01T00:00:01Z",
      "confidence": "HIGH",
      "attributes": {"query": "smoke_handle", "query_origin": "primary", "username": "smoke_handle", "profile_url": "https://github.com/smoke_handle", "verification": "api"}
    }
  ],
  "relationships": [],
  "module_runs": [],
  "summary": {}
}
JSON
"$bin" analyze "${tmp}/results" --json --config "$cfg" > "${tmp}/analyze.json"
python3 - "${tmp}/analyze.json" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
assert data["mode"] == "directory", data.get("mode")
assert len(data["investigations"]) == 1, data
inv = data["investigations"][0]
assert inv["summary"]["evidence"] == 1, inv["summary"]
# Correlation is recomputed on load: exact handle + API source = 55/POTENTIAL.
assert inv["relationships"] and inv["relationships"][0]["score"] == 55, inv["relationships"]
PY

step "interactive console"
printf '0\n' | "$bin" --no-color --config "$cfg" > "${tmp}/interactive.txt"
grep -q 'ANON > DIGITAL INTELLIGENCE' "${tmp}/interactive.txt"
grep -q 'Username Intelligence' "${tmp}/interactive.txt"
grep -q 'Session closed' "${tmp}/interactive.txt"

step "config permissions"
python3 - "${cfg}" <<'PY'
import os, stat, sys
mode = stat.S_IMODE(os.stat(sys.argv[1]).st_mode)
assert mode == 0o600, oct(mode)
PY

step "all checks passed"
