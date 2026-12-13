#!/usr/bin/env bash
# Read tags from stdin so CI can exercise the same rules without creating tags.
set -euo pipefail
case "$1" in patch|minor|major) ;; *) echo "Invalid bump: $1" >&2; exit 1 ;; esac
latest=$(sed -En '/^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/p' | sort -V | tail -1)
if [[ -z $latest ]]; then
  echo v0.1.0
  exit 0
fi

IFS=. read -r major minor patch <<< "${latest#v}"
case "$1" in
  patch) echo "v$major.$minor.$((patch + 1))" ;;
  minor) echo "v$major.$((minor + 1)).0" ;;
  major) echo "v$((major + 1)).0.0" ;;
esac
