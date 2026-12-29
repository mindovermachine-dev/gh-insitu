#!/usr/bin/env bash
set -euo pipefail

if ! command -v gh >/dev/null 2>&1; then
  echo "GitHub CLI is required to bootstrap this repository." >&2
  exit 1
fi

bash scripts/ensure-insitu.sh
gh insitu fetch
gh insitu wave prep-runner
