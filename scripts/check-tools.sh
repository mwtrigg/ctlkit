#!/usr/bin/env bash
# Build and test every ctl tool checked out next to this repository against the working tree of
# ctlkit, using a throwaway go.work (never committed). Usage: scripts/check-tools.sh [parent-dir]
set -euo pipefail
kit=$(cd "$(dirname "$0")/.." && pwd)
parent=${1:-$(dirname "$kit")}
fail=0
for t in awxctl zbxctl oktactl jenkinsctl entractl falconctl amxctl; do
  [ -f "$parent/$t/go.mod" ] || { echo "skip $t (not found)"; continue; }
  work=$(mktemp -d)
  (cd "$work" && go work init "$kit" "$parent/$t")
  if (cd "$parent/$t" && GOWORK="$work/go.work" go vet ./... && GOWORK="$work/go.work" go test ./... >/dev/null); then
    echo "ok   $t"
  else
    echo "FAIL $t"; fail=1
  fi
  rm -rf "$work"
done
exit $fail
