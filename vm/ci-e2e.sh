#!/bin/bash
# The end-to-end test on a fresh VM, as `make vm-test` and CI run it:
#   vm/ci-e2e.sh full  [package.deb]   the whole suite (about an hour)
#   vm/ci-e2e.sh smoke [package.deb]   the smoke subset (E2E_SMOKE=1, about 25 minutes)
#   vm/ci-e2e.sh full --shard i/N [package.deb]   shard i of the full suite split
#     in N (E2E_SHARD, vm/e2e-shard.py): what one CI runner does; the N
#     shards together run every section once.
# The VM gets the current packages and kernel of Debian first (like a NAS
# kept up to date: the base image lags behind and the headers of its kernel
# leave the archive), then a restart, then the package. The output goes to
# vm/last-test.log. VM_* variables (ports, memory) are passed to vm/vm.sh.
set -euo pipefail
cd "$(dirname "$0")/.."
MODE=${1:-full}
[ $# -gt 0 ] && shift
if [ "${1:-}" = --shard ]; then
  export E2E_SHARD=${2:-}; shift 2 || true
fi
DEB=${1:-dist/strataos_$(cat VERSION)_amd64.deb}
usage() { echo "usage: $0 full|smoke [package.deb] | $0 full --shard i/N [package.deb]"; exit 2; }
case "$MODE" in
  full) unset E2E_SMOKE ;;
  smoke) export E2E_SMOKE=1; [ -z "${E2E_SHARD:-}" ] || usage ;;
  *) usage ;;
esac
if [ -n "${E2E_SHARD:-}" ]; then
  [[ "$E2E_SHARD" =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]] || usage
  python3 -I vm/e2e-shard.py "$E2E_SHARD" vm/e2e-shards.txt vm/e2e.d/*.sh >/dev/null || usage
fi
[ -f "$DEB" ] || { echo "missing $DEB (make deb)"; exit 1; }
export VM_DISKS=13
./vm/vm.sh destroy || true
./vm/vm.sh create
# The Debian mirror sometimes fails for a moment (apt exits 100): try again
# before giving up, so a mirror hiccup does not stop a release.
for try in 1 2 3 4; do
  ./vm/vm.sh ssh 'sudo apt-get -o Acquire::Retries=3 update -qq && sudo DEBIAN_FRONTEND=noninteractive apt-get -y -qq -o Acquire::Retries=3 -o Dpkg::Options::=--force-confold full-upgrade' && break
  [ "$try" = 4 ] && { echo "::error::apt upgrade in the test VM failed 4 times"; exit 1; }
  echo "apt upgrade in the test VM failed (try $try), again in $((try * 30)) s"
  sleep $((try * 30))
done
./vm/vm.sh stop
./vm/vm.sh start
./vm/vm.sh deploy "$DEB"
set +e
bash ./vm/e2e-test.sh | tee vm/last-test.log
rc=${PIPESTATUS[0]}
grep -v '^    | ' vm/last-test.log | grep -E "FAIL|passed, [0-9]+ failed" | tail -20 | while IFS= read -r line; do echo "::error::$line"; done
exit "$rc"
