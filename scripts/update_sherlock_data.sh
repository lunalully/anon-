#!/usr/bin/env bash
# Refresh the embedded Sherlock site manifest from a pinned upstream commit.
set -euo pipefail

repo="${SHERLOCK_REPO:-sherlock-project/sherlock}"
path="sherlock_project/resources/data.json"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

api="https://api.github.com/repos/${repo}"
commit="$(curl -fsSL "${api}/commits?path=${path}&per_page=1" | jq -r '.[0].sha')"
date="$(curl -fsSL "${api}/commits/${commit}" | jq -r '.commit.committer.date')"
raw="https://raw.githubusercontent.com/${repo}/${commit}/${path}"

curl -fsSL "$raw" -o "${tmp}/sherlock-sites.json"
jq -e 'type == "object" and (to_entries | map(select(.value|type == "object")) | length) > 100' \
  "${tmp}/sherlock-sites.json" >/dev/null

curl -fsSL "https://raw.githubusercontent.com/${repo}/${commit}/LICENSE" -o "${tmp}/LICENSE-SHERLOCK.txt"

mv "${tmp}/sherlock-sites.json" "${root}/data/sherlock-sites.json"
mv "${tmp}/LICENSE-SHERLOCK.txt" "${root}/data/LICENSE-SHERLOCK.txt"

python3 - "${root}/data/embed.go" "$commit" "${date%%T*}" <<'PY'
import re, sys
path, commit, date = sys.argv[1:4]
src = open(path, encoding="utf-8").read()
src = re.sub(r'SherlockCommit = "[0-9a-f]+"', f'SherlockCommit = "{commit}"', src)
src = re.sub(r'SherlockSnapshotDate = "\d{4}-\d{2}-\d{2}"', f'SherlockSnapshotDate = "{date}"', src)
open(path, "w", encoding="utf-8").write(src)
PY

echo "Updated Sherlock manifest to ${commit} (${date%%T*})"
echo "Now update data/SNAPSHOT.md with the new commit and date."
