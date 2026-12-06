#!/usr/bin/env bash
# The release notes for the version in package.json: its CHANGELOG.md
# section, heading included, as every release so far has carried it. Used
# by .github/workflows/_ensure-release.yml; prints the notes only.
#
#   scripts/release-notes.sh
#
# Fails instead of printing when the release is not ready to be built:
# releases are immutable, so whatever is wrong now stays wrong once it is
# published. Checked here:
#   - the five places a version lives all name the same one
#   - CHANGELOG.md has a dated section for it with something in it
#   - nothing is left under [Unreleased], which would go out unannounced

set -euo pipefail

fail() {
    echo "$1" >&2
    exit 1
}

version=$(jq -r .version package.json)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "package.json's version '$version' is not a release version"

pyproject=$(sed -n 's/^version = "\(.*\)"$/\1/p' connect/pyproject.toml | head -1)
lock=$(awk '$0 == "name = \"beacon-connect\"" { getline; print; exit }' connect/uv.lock | sed -n 's/^version = "\(.*\)"$/\1/p')
connect=$(sed -n 's/^CONNECT_VERSION = "\(.*\)"$/\1/p' connect/lyrics/shared.py)
for pair in "connect/pyproject.toml:$pyproject" "connect/uv.lock:$lock" "connect/lyrics/shared.py:$connect"; do
    [ "${pair#*:}" = "$version" ] || fail "${pair%%:*} says '${pair#*:}', package.json says '$version'"
done

# Everything from the heading up to the next section, trailing blank lines
# left out.
section() {
    awk -v heading="$1" '
        index($0, heading) == 1 { on = 1; print; next }
        on && /^## / { exit }
        on { print }
    ' CHANGELOG.md | sed -e :a -e '/^[[:space:]]*$/{$d;N;ba' -e '}'
}

unreleased=$(section '## [Unreleased]' | tail -n +2 | grep -v '^[[:space:]]*$' || true)
[ -z "$unreleased" ] || fail "CHANGELOG.md still has entries under [Unreleased]: move them into the $version section"

grep -Eq "^## \[${version//./\\.}\] - [0-9]{4}-[0-9]{2}-[0-9]{2}$" CHANGELOG.md \
    || fail "CHANGELOG.md has no '## [$version] - YYYY-MM-DD' heading"
notes=$(section "## [$version] - ")
[ "$(wc -l <<< "$notes")" -gt 1 ] || fail "CHANGELOG.md's $version section is empty"

printf '%s\n' "$notes"
