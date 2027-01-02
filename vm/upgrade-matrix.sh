#!/bin/bash
# Upgrade matrix: vm/upgrade-test.sh from several published releases to the
# current package, one after the other (one VM at a time, about 20 minutes
# each). Without arguments: the releases of UPGRADE_FROM below, oldest first.
#
#   vm/upgrade-matrix.sh                 every release of the list
#   vm/upgrade-matrix.sh 0.24.5 latest   these ones ("latest": the newest
#                                        published release before VERSION)
#
# Each run's output goes to vm/upgrade-<version>.log; a summary follows.
# Packages are downloaded once into vm/images/releases.
set -uo pipefail
cd "$(dirname "$0")/.."
# The oldest release an upgrade is promised from (docs/UPGRADING.md), then
# one per recent minor version. Keep the first in step with the document.
UPGRADE_FROM="0.20.1 0.24.5 0.25.2 latest"
[ $# -gt 0 ] || set -- $UPGRADE_FROM
[ -f "dist/strataos_$(cat VERSION)_amd64.deb" ] || { echo "missing dist/strataos_$(cat VERSION)_amd64.deb (make deb)"; exit 1; }
summary=() rc=0
for v in "$@"; do
  log=vm/upgrade-$v.log
  start=$(date +%s)
  printf '\033[1m>> Upgrade from %s\033[0m (%s)\n' "$v" "$log"
  OLD_VER=$v ./vm/upgrade-test.sh >"$log" 2>&1
  r=$?
  line=$(sed 's/\x1b\[[0-9;]*m//g' "$log" | grep -E '^[0-9]+ passed, [0-9]+ failed' | tail -1)
  [ -n "$line" ] || line="did not finish (see $log)"
  summary+=("$(printf '%-8s %s  %s min' "$v" "$line" $(( ($(date +%s) - start) / 60 )))")
  [ "$r" -eq 0 ] || { rc=1; sed 's/\x1b\[[0-9;]*m//g' "$log" | grep -A1 '✘' | head -20; }
done
printf '\n\033[1mUpgrade matrix to %s\033[0m\n' "$(cat VERSION)"
printf '  %s\n' "${summary[@]}"
exit "$rc"
