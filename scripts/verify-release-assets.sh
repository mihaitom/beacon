#!/usr/bin/env bash
# Checks that a release - a draft too - holds everything the desktop app's
# updater reads, before .github/workflows/publish.yml publishes it: releases
# are immutable, so a file missing then stays missing.
#
#   scripts/verify-release-assets.sh <repo> <tag>
#
# Each platform's update file (latest*.yml) has to be there, name the
# release's version, and every file it lists has to be attached at the size
# it gives - a leg that failed half-way through its upload shows up as a
# missing or short file. Needs GH_TOKEN with read access to the release.

set -euo pipefail

repo="$1"
tag="$2"
version="${tag#v}"
update_files=(latest.yml latest-mac.yml latest-linux.yml latest-linux-arm64.yml)

# By listing, not by tag: the tag lookup does not find drafts.
release=$(gh api --paginate "repos/$repo/releases" --jq ".[] | select(.tag_name == \"$tag\")" | jq -s .)
count=$(jq length <<< "$release")
[ "$count" -eq 1 ] || {
    echo "expected one release for $tag, found $count" >&2
    exit 1
}
assets=$(jq '.[0].assets' <<< "$release")

size_of() {
    jq -r --arg name "$1" '.[] | select(.name == $name) | .size' <<< "$assets"
}

failed=0
for file in "${update_files[@]}"; do
    id=$(jq -r --arg name "$file" '.[] | select(.name == $name) | .id' <<< "$assets")
    if [ -z "$id" ]; then
        echo "missing: $file" >&2
        failed=1
        continue
    fi
    yml=$(gh api -H 'Accept: application/octet-stream' "repos/$repo/releases/assets/$id")
    listed=$(sed -n 's/^version: //p' <<< "$yml")
    if [ "$listed" != "$version" ]; then
        echo "$file is for version '$listed', not $version" >&2
        failed=1
    fi
    # Each `- url:` entry and the `size:` that follows it.
    while read -r url size; do
        actual=$(size_of "$url")
        if [ -z "$actual" ]; then
            echo "missing: $url (listed in $file)" >&2
            failed=1
        elif [ "$actual" != "$size" ]; then
            echo "$url is $actual bytes, $file expects $size" >&2
            failed=1
        else
            echo "ok: $url"
        fi
    done < <(awk '/^  - url: / { url = $3 } /^    size: / && url { print url, $2; url = "" }' <<< "$yml")
done

exit "$failed"
