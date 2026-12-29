#!/bin/bash
# API contracts without a VM (CI's checks job, or a quick local run): the
# strata binary runs as the current user in its own network and mount
# namespaces (loopback only: nothing on the network is contacted, the host's
# Docker socket is hidden), with the account commands (useradd, chpasswd…)
# replaced by no-ops, on an empty state directory. A fresh NAS is set up, an
# administrator and a plain user walk every GET route of the interface
# (vm/api-contracts.py). Most system answers are empty there: this catches
# the "fresh NAS" cases (a list sent as null, a field left out); the e2e
# suite checks the same on a real NAS with data (vm/e2e.d/12-api-contracts.sh).
#   vm/api-contracts-local.sh <strata binary> <contracts.json>
# Needs unprivileged user namespaces (unshare -rnm), curl and python3.
# Credentials below are test-only.
set -uo pipefail
BIN=$(realpath "${1:?usage: $0 <strata binary> <contracts.json>}")
CONTRACTS=$(realpath "${2:?usage: $0 <strata binary> <contracts.json>}")
HERE=$(cd "$(dirname "$0")" && pwd)
if [ -z "${STRATA_CONTRACTS_NS:-}" ]; then
  exec env STRATA_CONTRACTS_NS=1 unshare -rnm "$0" "$BIN" "$CONTRACTS"
fi
ip link set lo up 2>/dev/null || /sbin/ip link set lo up
for s in /var/run/docker.sock /run/docker.sock /run/libvirt/libvirt-sock; do
  [ -S "$s" ] && mount --bind /dev/null "$s"
done
W=$(mktemp -d)
trap 'kill "$PID" 2>/dev/null; rm -rf "$W"' EXIT
mkdir -p "$W/shim" "$W/data"
for c in useradd usermod userdel groupadd groupdel gpasswd chpasswd smbpasswd pdbedit pkill systemctl hostnamectl \
  timedatectl reboot shutdown poweroff mount umount sudo setfacl chown chattr exportfs; do
  printf '#!/bin/sh\nexit 0\n' > "$W/shim/$c"; chmod +x "$W/shim/$c"
done
PATH="$W/shim:$PATH" "$BIN" -data "$W/data" -http 127.0.0.1:17070 -https "" > "$W/strata.log" 2>&1 &
PID=$!
B=http://127.0.0.1:17070
for _ in $(seq 1 120); do curl -sf "$B/api/setup" >/dev/null && break; sleep 0.5; done
c() { curl -s -b "$W/admin" -c "$W/admin" -H 'X-Strata: 1' "$@"; }
c -X POST "$B/api/setup" -d '{"username":"admin","password":"Strata-Test-2026","fullName":"Test","hostname":"strata-ci"}' | grep -q '"role":"admin"' ||
  { echo "setup failed"; tail -20 "$W/strata.log"; exit 1; }
c -X PUT "$B/api/setup/progress" -d '{"step":5,"done":true}' >/dev/null
# Every StrataOS app installed (a new NAS has the starter set only): the
# walk reaches every app's routes.
c -X PUT "$B/api/store/apps" -d '{}' >/dev/null
c -X POST "$B/api/users" -d '{"username":"alice","password":"Alice-Pass-1","role":"user"}' >/dev/null
curl -s -c "$W/user" -H 'X-Strata: 1' -X POST "$B/api/login" -d '{"username":"alice","password":"Alice-Pass-1"}' >/dev/null
st=0
python3 -I "$HERE/api-contracts.py" "$CONTRACTS" "$B" "$W/admin" "fresh NAS without VM, administrator" || st=1
python3 -I "$HERE/api-contracts.py" "$CONTRACTS" "$B" "$W/user" "fresh NAS without VM, plain user" || st=1
exit $st
