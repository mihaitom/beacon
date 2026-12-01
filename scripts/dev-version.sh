#!/usr/bin/env bash
# The version for the next development build of HEAD, e.g. 1.15.0-dev.3.
# Used by .github/workflows/publish-docker-dev.yml; prints the version only.
#
#   scripts/dev-version.sh [auto|patch|minor|major]
#
# The base is the last release plus one step: a patch while the commits
# since that release are fixes only, a minor once a `feat` is among them, a
# major for a breaking change (`feat!:` or a `BREAKING CHANGE:` footer). A
# bump given by hand overrides what the commits suggest, for a release that
# is already planned. The counter after `-dev.` runs on per base and starts
# at 0 on a new one.
#
# A development line never goes backwards: a pre-release orders below
# every higher base, so 1.15.0-dev.2 followed by 1.14.1-dev.0 would read as
# a downgrade. On `auto` the line stays on its base; a bump given by hand
# that would go back fails instead of being quietly ignored.

set -euo pipefail

bump="${1:-auto}"
case "$bump" in
    auto | patch | minor | major) ;;
    *)
        echo "unknown bump '$bump' (auto, patch, minor or major)" >&2
        exit 2
        ;;
esac

# True if $1 is a higher version than $2 (plain MAJOR.MINOR.PATCH).
higher() {
    [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -1)" = "$1" ]
}

last=$(git tag --list 'v[0-9]*' | grep -v -- '-' | sed 's/^v//' | sort -V | tail -1 || true)
last="${last:-0.0.0}"
range="HEAD"
git rev-parse -q --verify "refs/tags/v$last" > /dev/null && range="v$last..HEAD"

if [ "$bump" = auto ]; then
    bump=patch
    # Subjects and bodies of everything since the release, merges left out:
    # their subjects are "Merge ..." and the commits they bring are listed
    # on their own.
    log=$(git log --no-merges --format='%s%n%b' "$range")
    if grep -Eq '^[a-z]+(\([^)]*\))?!:|^BREAKING[ -]CHANGE:' <<< "$log"; then
        bump=major
    elif grep -Eq '^feat(\([^)]*\))?:' <<< "$log"; then
        bump=minor
    fi
    chosen_by_hand=false
else
    chosen_by_hand=true
fi

IFS=. read -r major minor patch <<< "$last"
case "$bump" in
    major) base="$((major + 1)).0.0" ;;
    minor) base="$major.$((minor + 1)).0" ;;
    patch) base="$major.$minor.$((patch + 1))" ;;
esac

# The base the line already runs on since the last release, if any. Builds
# the release itself contains are left out: a 1.15.0-dev line released as
# 1.14.1 after all starts over from 1.14.1.
since_release=()
[ "$range" = HEAD ] || since_release=(--no-merged "v$last")
current=$(git tag --list "${since_release[@]}" 'v[0-9]*-dev.*' | sed -E 's/^v//; s/-dev\..*$//' | sort -V -u | tail -1 || true)
if [ -n "$current" ] && higher "$current" "$last" && higher "$current" "$base"; then
    if [ "$chosen_by_hand" = true ]; then
        echo "the development builds already run on $current; '$bump' ($base) would go back" >&2
        exit 1
    fi
    base="$current"
fi

counter=$(git tag --list "v$base-dev.*" | sed -E "s/^v$base-dev\.//" | grep -E '^[0-9]+$' | sort -n | tail -1 || true)
if [ -z "$counter" ]; then
    echo "$base-dev.0"
else
    echo "$base-dev.$((counter + 1))"
fi
