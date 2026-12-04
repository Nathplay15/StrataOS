# shellcheck shell=bash
# Sourced by vm/e2e-test.sh and vm/e2e-section.sh (uses their B, TMP, ok, ko).
# API contracts: every GET route the web interface reads, checked against the
# TypeScript type it reads it with (frontend/scripts/api-contracts.mjs, run
# by vm/api-contracts.py). The contracts are made from the sources when the
# frontend's packages are installed, else taken from dist/ (CI: built by the
# checks job beside the package).
contracts_file() {
  [ -s "$TMP/api-contracts.json" ] && { echo "$TMP/api-contracts.json"; return; }
  if [ -d frontend/node_modules/typescript ] && command -v node >/dev/null &&
    (cd frontend && node scripts/api-contracts.mjs "$TMP/api-contracts.json" 2>/dev/null); then
    echo "$TMP/api-contracts.json"
  elif [ -s dist/api-contracts.json ]; then
    echo dist/api-contracts.json
  fi
}
# contracts <label> <cookie jar> <least routes checked> [sample URL…]: one
# failed check per answer that does not fit, one passed check for the walk.
contracts() {
  local label=$1 jar=$2 least=$3 f out n
  shift 3
  f=$(contracts_file)
  [ -n "$f" ] || { ko "API contracts ($label)" "no contracts: run make deb (or npm ci in frontend/)"; return; }
  out=$(python3 -I vm/api-contracts.py "$f" "$B" "$jar" "$label" "$@" 2>&1)
  while IFS= read -r l; do case "$l" in FAIL*) ko "API contract ($label)" "${l#FAIL }" ;; skip*) echo "    $l" ;; esac; done <<< "$out"
  n=$(echo "$out" | sed -n 's/^contracts .*: \([0-9]*\) routes checked, 0 failing.*/\1/p')
  if [ -n "$n" ] && [ "$n" -ge "$least" ]; then ok "API contracts ($label): $(echo "$out" | tail -1 | sed 's/^contracts [^:]*: //')"
  elif [ -n "$n" ]; then ko "API contracts ($label)" "only $n routes answered (at least $least expected): $(echo "$out" | tail -1)"
  else echo "$out" | grep -q '^FAIL' || ko "API contracts ($label)" "$(echo "$out" | tail -3)"; fi
}
