#!/usr/bin/env bash
set -euo pipefail

if ! extensions=$(gh extension list); then
  echo "Unable to list GitHub CLI extensions." >&2
  exit 1
fi

installed=$(printf '%s\n' "$extensions" | awk -F '\t' '$1 == "gh insitu" { print ($2 == "" ? "local" : $2) }')
case "$installed" in
  "")
    gh extension install mindovermachine-dev/gh-insitu
    ;;
  local | mindovermachine-dev/gh-insitu)
    ;;
  *)
    echo "An incompatible gh insitu extension is installed: $installed" >&2
    echo "Run 'gh ext remove insitu' and then 'gh ext install mindovermachine-dev/gh-insitu'." >&2
    exit 1
    ;;
esac
