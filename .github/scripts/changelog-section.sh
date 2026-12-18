#!/bin/sh
# Prints CHANGELOG.md's section for a version, without its heading: the notes of
# that version's GitHub release.
#
# usage: changelog-section.sh v1.2.3 [CHANGELOG.md]
# Fails when the changelog has no section for that version, or an empty one.
set -eu

version="${1#v}"
file="${2:-CHANGELOG.md}"

notes=$(awk -v version="$version" '
  /^## \[/ {
    if (found) exit
    if (index($0, "## [" version "]") == 1) { found = 1; next }
  }
  /^\[[^]]+\]: / { if (found) exit }
  found { print }
' "$file" | sed -e '/./,$!d')

if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
  echo "No section for $version in $file: add \"## [$version] - YYYY-MM-DD\" before tagging." >&2
  exit 1
fi

printf '%s\n' "$notes"
