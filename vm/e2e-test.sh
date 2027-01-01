#!/bin/bash
# End-to-end test of StrataOS against a FRESH test VM (runs the setup wizard).
# Exits non-zero if any check fails. Credentials below are test-only.
#   STRATA_URL (default http://localhost:$VM_WEB_PORT, 7070), VM_HTTPS_PORT (7443):
#   the ports of the VM forwarded on this machine (vm/vm.sh)
#   E2E_SMOKE=1: the smoke subset of pull requests (about 15 minutes): setup,
#   storage, users and shares, file manager security, injection and limits,
#   the e2e.d sections of E2E_SECTIONS (default: SMOKE_SECTIONS below) and a
#   reboot; nothing that downloads containers, builds ZFS or needs nested KVM.
#   E2E_SECTIONS="62-job 91b": only the e2e.d files whose names start so.
#   E2E_SHARD=i/N: the full suite split in N shards (CI runs them in parallel),
#   this run doing shard i: the setup above, then its sections of vm/e2e.d,
#   chosen by vm/e2e-shard.py from the durations and dependencies of
#   vm/e2e-shards.txt (vm/ci-e2e.sh full --shard i/N).
# The time of each section is printed after it ("(time) <file> <s> s").
set -uo pipefail
cd "$(dirname "$0")/.."
B=${STRATA_URL:-http://localhost:${VM_WEB_PORT:-7070}}
SMOKE=${E2E_SMOKE:-}
SMOKE_SECTIONS="12-api-contracts 62-job-cancel 63-folder-picker 73-system-disk 89-passkeys 91-health 91b-routines 91c-storage-trends 91d-power-gpu 97b-desktop-prefs 98-access"
SECTIONS=${E2E_SECTIONS:-$([ -n "$SMOKE" ] && echo "$SMOKE_SECTIONS")}
SHARD=${E2E_SHARD:-} SHARD_LIST=""
if [ -n "$SHARD" ]; then
  [ -z "$SMOKE" ] && [ -z "${E2E_SECTIONS:-}" ] || { echo "E2E_SHARD is for the full suite (no E2E_SMOKE or E2E_SECTIONS)"; exit 2; }
  SHARD_LIST=$(python3 -I vm/e2e-shard.py "$SHARD" vm/e2e-shards.txt vm/e2e.d/*.sh) || exit 2
  echo "Shard $SHARD: $SHARD_LIST"
fi
HTTPS_PORT=${VM_HTTPS_PORT:-7443}
ADMIN_USER=admin ADMIN_PASS=Strata-Test-2026
USER_NAME=alice USER_PASS=Alice-Pass-1
J=$(mktemp) J2=$(mktemp) TMP=$(mktemp -d)
SINKS_PID=""
trap 'rm -rf "$J" "$J2" "$TMP"; [ -n "$SINKS_PID" ] && kill "$SINKS_PID" 2>/dev/null' EXIT
FAILS=0 PASSES=0

c() { local m=$1 p=$2; shift 2; curl -s -b "$J" -c "$J" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
u() { local m=$1 p=$2; shift 2; curl -s -b "$J2" -c "$J2" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
py() { python3 -c "import sys,json; d=json.load(sys.stdin); $1"; }
ok() { PASSES=$((PASSES + 1)); printf '  \033[32m✔\033[0m %s\n' "$1"; }
ko() { FAILS=$((FAILS + 1)); printf '  \033[31m✘ %s\033[0m\n    %s\n' "$1" "${2:-}"; }
# check "description" "actual" "expected substring"
check() { case "$2" in *"$3"*) ok "$1" ;; *) ko "$1" "expected '$3', got: ${2:0:300}" ;; esac; }
vm() { ./vm/vm.sh ssh "$@" 2>/dev/null; }
job() { # waits for a job returned by the API and prints its final status
  local id; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 300); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
# The health of the first RAID array; the raw answer when it is not a list
# (an error, an API still starting), to see why in the log.
raid_health() { local r; r=$(c GET /api/storage/raid); echo "$r" | py 'print(d[0]["health"] if d else "none")' 2>/dev/null || echo "raw: ${r:0:200}"; }
# Waits for the API; up to 10 minutes (a boot on a busy CI runner with
# nested virtualisation can take several).
wait_api() { for _ in $(seq 1 300); do curl -sf -m 5 "$B/api/setup" >/dev/null && return; sleep 2; done; }
# The VM's boot ID; after a reboot, waits until SSH answers with another one
# (a fixed pause could see the old system still shutting down), then the API.
boot_id() { vm "cat /proc/sys/kernel/random/boot_id"; }
wait_reboot() { # wait_reboot <boot id before>
  for _ in $(seq 1 200); do b=$(boot_id); [ -n "$b" ] && [ "$b" != "$1" ] && break; sleep 3; done
  wait_api
}
section() { printf '\n\033[1;36m== %s\033[0m\n' "$1"; }
# contracts <label> <cookie jar> <least routes> [sample URL…] (API contracts).
. vm/e2e-contracts.sh
# pull_image <image>… (images downloaded with retries before an install).
. vm/e2e-images.sh
# diag_begin/diag_end: the NAS's logs after a section with a failed check.
. vm/e2e-diag.sh
diag_begin setup

section "Setup & auth"
check "setup wizard" "$(c POST /api/setup -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\",\"fullName\":\"Test\",\"hostname\":\"strata-vm\"}")" '"role":"admin"'
check "first admin can use sudo" "$(vm "id $ADMIN_USER")" "(sudo)"
check "setup cannot run twice" "$(c POST /api/setup -d '{"username":"x","password":"xxxxxxxxx"}')" "already"
# The wizard survives a reload: the server keeps its step until it is
# finished or postponed (the suite then finishes it, like a user).
check "wizard resumes at the storage step" "$(c GET /api/me | py 'print(d.get("setup"))')" "'step': 2"
check "wizard step kept" "$(c PUT /api/setup/progress -d '{"step":3,"volumePath":"/srv/strata/volume1"}' >/dev/null; c GET /api/me | py 'print(d["setup"]["step"], d["setup"]["volumePath"])')" "3 /srv/strata/volume1"
check "wizard postponed" "$(c PUT /api/setup/progress -d '{"postponed":true}' >/dev/null; c GET /api/me | py 'print(d["setup"].get("postponed"))')" "True"
check "wizard progress is for administrators" "$(curl -s -X PUT -H 'X-Strata: 1' $B/api/setup/progress -d '{"done":true}' -o /dev/null -w '%{http_code}')" "401"
check "wizard finished" "$(c PUT /api/setup/progress -d '{"postponed":false,"step":5,"done":true}' >/dev/null; c GET /api/me | py 'print("setup" in d)')" "False"
# A new NAS starts in simple mode (an upgraded one keeps every feature: vm/upgrade-test.sh).
check "new NAS in simple mode" "$(c GET /api/ui | py 'print(d["level"], d["assistant"])') $(c GET /api/me | py 'print(d["ui"]["level"])')" "simple False simple"
# A new NAS installs a starter set of StrataOS's apps (the App Center offers
# the others); the sections below test every app, so all are installed here
# (one PUT: nothing is deleted). vm/e2e.d/99x-0260-store.sh tests the store.
check "new NAS: starter apps only" "$(c GET /api/ui | py 'print("warranty" in d["notInstalled"], "notes" in d["notInstalled"])')" "True False"
check "every StrataOS app installed for the tests" "$(c PUT /api/store/apps -d '{}' | py 'print(d.get("removed"), d.get("disabled"))')" "None None"
check "getting started on a new NAS" "$(c GET /api/ui/start | py 'print(d["show"], d["storage"], d["share"], d["user"], d["backup"], d["notifications"])')" "True False False False False False"
check "two-factor step waits for the storage" "$(c GET /api/me | py 'print(d.get("twoFactorPrompt"))')" "None"
check "new NAS: updates installed automatically, address blocking on" "$(c GET /api/system/updates/auto | py 'print(d["strata"], d["security"], d["system"], repr(d["containers"]), d["hour"], d["reboot"])') $(c GET /api/guard | py 'print(d["config"]["enabled"], d["config"]["neverLan"], d["config"]["maxFailures"])')" "install install install '' 3 False True True 5"
# Nothing automatic while the suite runs (vm/e2e.d/93-updates.sh tests the
# window, 99o-0162-os-cleanup.sh the cleanup of the system disk).
check "new NAS: system disk cleaned up after updates" "$(c GET /api/system/space | py 'print(d["cleanupAfterUpdates"])')" "True"
c PUT /api/system/updates/auto -d '{}' >/dev/null
c PUT /api/system/space -d '{"cleanupAfterUpdates":false}' >/dev/null
check "bad password rejected" "$(curl -s -X POST -H 'X-Strata: 1' $B/api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"wrong\"}")" "invalid"
check "cross-origin write rejected" "$(curl -s -b "$J" -X POST -H 'Origin: http://evil.test' $B/api/groups -d '{"name":"x"}')" "cross-origin"
# A fresh NAS (no storage, no share, no app): every page must still get the
# fields it reads. A plain account for the user's view, removed after.
check "plain account for the contract walk" "$(c POST /api/users -d '{"username":"e2eapi","password":"E2e-Api-Pass-1","role":"user"}')" '"ok":true'
JA=$(mktemp); curl -s -c "$JA" -X POST -H 'X-Strata: 1' "$B/api/login" -d '{"username":"e2eapi","password":"E2e-Api-Pass-1"}' >/dev/null
contracts "fresh NAS, administrator" "$J" 120
contracts "fresh NAS, plain user" "$JA" 30
rm -f "$JA"; c DELETE /api/users/e2eapi >/dev/null
check "disks detected" "$(c GET /api/storage/disks | py 'print(sum(1 for x in d if x["usage"]=="free" and not x["serial"].startswith("STRATA-VD-1")))')" "9"

section "Storage"
# Kernel names (/dev/sdX) change with the number of disks and between boots: use serials.
dev() { c GET /api/storage/disks | py "print([x['path'] for x in d if x['serial']=='$1'][0])"; }
H1=$(dev STRATA-HDD-1) H2=$(dev STRATA-HDD-2) H3=$(dev STRATA-HDD-3) H4=$(dev STRATA-HDD-4) H5=$(dev STRATA-HDD-5) H6=$(dev STRATA-HDD-6)
check "RAID 5 created" "$(job "$(c POST /api/storage/raid -d '{"name":"data","level":"5","devices":["'"$H1"'","'"$H2"'","'"$H3"'"]}')")" "success"
check "ext4 volume on RAID" "$(job "$(c POST /api/storage/volumes -d '{"name":"main","fsType":"ext4","devices":["/dev/md/data"]}')")" "success"
check "btrfs RAID1 volume" "$(job "$(c POST /api/storage/volumes -d '{"name":"fast","fsType":"btrfs","devices":["'"$H4"'","'"$H5"'"],"dataProfile":"raid1","compression":true}')")" "success"
check "volumes mounted" "$(c GET /api/storage/volumes | py 'print(sorted(v["name"] for v in d if v["mounted"]))')" "['fast', 'main']"
# The daemon's mounts must be visible from the host (a mount-namespace
# directive on strata.service once hid them from SMB/FTP/Photos).
check "volume mounts propagate to the host" "$(vm "findmnt -no TARGET /srv/strata/main; findmnt -no TARGET /srv/strata/fast")" "/srv/strata/fast"
check "LVM group" "$(c POST /api/storage/lvm -d '{"name":"vg0","devices":["'"$H6"'"]}')" '"ok":true'
check "LVM volume" "$(c POST /api/storage/lvm/vg0/lv -d '{"name":"lv0","size":1073741824}')" '"ok":true'
SSD=$(dev STRATA-SSD-1)
check "SSD seen as non-rotational" "$(c GET /api/storage/disks | py "print([x['rotational'] for x in d if x['serial']=='STRATA-SSD-1'][0])")" "False"
check "SSD cache attached" "$(job "$(c POST /api/storage/lvm/vg0/lv/lv0/cache -d '{"device":"'"$SSD"'","mode":"writethrough"}')")" "success"
check "cache listed" "$(c GET /api/storage/lvm | py 'print([(l["cache"]["mode"], l["cache"]["device"]) for g in d for l in g["lvs"] if l.get("cache")])')" "('writethrough', '$SSD')"
check "SSD cache removed" "$(job "$(c DELETE /api/storage/lvm/vg0/lv/lv0/cache)")" "success"
check "SSD free again" "$(c GET /api/storage/disks | py "print([x['usage'] for x in d if x['serial']=='STRATA-SSD-1'][0])")" "free"
check "LVM cleanup" "$(c DELETE /api/storage/lvm/vg0/lv/lv0; c DELETE /api/storage/lvm/vg0)" '{"ok":true}'
check "volume created with an SSD cache" "$(job "$(c POST /api/storage/volumes -d '{"name":"cached","fsType":"ext4","devices":["'"$H6"'"],"cacheDevice":"'"$SSD"'","cacheMode":"writethrough"}')")" "success"
check "cached volume mounted" "$(c GET /api/storage/volumes | py 'print([(v["mounted"], v.get("managedVg")) for v in d if v["name"]=="cached"])')" "(True, 'vol_cached')"
check "cache active under the volume" "$(vm "sudo lvs --noheadings -o segtype,cache_mode vol_cached/data")" "cache"
CV=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="cached"][0])')
check "cached volume deleted" "$(c DELETE "/api/storage/volumes/$CV?wipe=1" -d "{\"password\":\"$ADMIN_PASS\"}")" '"ok":true'
# udev may take a moment to see the freed SSD.
for _ in $(seq 1 10); do [ "$(c GET /api/storage/disks | py "print(sorted(x['usage'] for x in d if x['serial'] in ('STRATA-SSD-1','STRATA-HDD-6')))")" = "['free', 'free']" ] && break; sleep 2; done
check "disk and SSD freed" "$(c GET /api/storage/disks | py "print(sorted(x['usage'] for x in d if x['serial'] in ('STRATA-SSD-1','STRATA-HDD-6')))")" "['free', 'free']"
check "refuses system disk" "$(c POST /api/storage/disks/wipe -d '{"device":"/dev/vda","password":"'"$ADMIN_PASS"'"}')" "system disk"

section "Users & shares"
check "group" "$(c POST /api/groups -d '{"name":"famille"}')" '"ok":true'
check "user" "$(c POST /api/users -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\",\"role\":\"user\",\"groups\":[\"famille\"]}")" '"ok":true'
check "SMB/NFS share" "$(c POST /api/shares -d '{"name":"Photos","path":"/srv/strata/main/Photos","smb":true,"nfs":true,"browseable":true,"recycleBin":true,"permissions":{"@famille":"rw"},"nfsClients":"10.0.2.0/24"}')" '"name":"Photos"'
check "share outside volumes refused" "$(c POST /api/shares -d '{"name":"Root","path":"/etc","smb":true}')" "error"
check "user login" "$(u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}")" '"role":"user"'
check "user cannot list users" "$(u GET /api/users)" "administrator rights required"
check "SMB write as user" "$(vm "command -v smbclient >/dev/null || sudo apt-get install -y -qq smbclient >/dev/null 2>&1; smbclient //localhost/Photos -U $USER_NAME%$USER_PASS -c 'put /etc/hostname via-smb.txt; ls' 2>&1")" "via-smb.txt"
check "NFS export" "$(vm "sudo exportfs")" "/srv/strata/main/Photos"
check "fs ACL: no blanket group access" "$(vm "sudo getfacl -p /srv/strata/main/Photos | grep '^group::'")" "group::---"

section "File manager security"
P=/srv/strata/main/Photos
vm "sudo ln -sfn /etc $P/evil; sudo ln -sfn /etc/shadow $P/leak"
echo pwned > "$TMP/pwn.txt"; printf '<script>alert(1)</script>' > "$TMP/x.html"
check "user lists own share" "$(u GET "/api/files?path=$P")" "via-smb.txt"
check "symlink dir escape blocked" "$(u GET "/api/files?path=$P/evil")" "error"
check "symlink file escape blocked" "$(u GET "/api/files/download?path=$P/leak")" "error"
check "upload through symlink blocked" "$(curl -s -b "$J2" -H 'X-Strata: 1' -F "file=@$TMP/pwn.txt" "$B/api/files/upload?path=$P/evil")" "error"
curl -s -b "$J2" -H 'X-Strata: 1' -F "file=@$TMP/pwn.txt;filename=../../../../etc/pwn.txt" "$B/api/files/upload?path=$P" >/dev/null
check "traversal filename neutralised" "$(vm 'test -e /etc/pwn.txt && echo LEAKED || echo clean')" "clean"
curl -s -b "$J2" -H 'X-Strata: 1' -F "file=@$TMP/x.html" "$B/api/files/upload?path=$P" >/dev/null
check "HTML never served inline" "$(curl -s -D - -o /dev/null -b "$J2" "$B/api/files/download?path=$P/x.html&inline=1" | tr -d '\r')" "Content-Disposition: attachment"
check "user outside share denied" "$(u GET "/api/files?path=/srv/strata/fast")" "denied"
check "share on symlink refused" "$(c POST /api/shares -d "{\"name\":\"Evil\",\"path\":\"$P/evil\",\"smb\":true}")" "symbolic link"
check "refused share not persisted" "$(c GET /api/shares | py 'print("Evil" in [x["name"] for x in d])')" "False"
curl -s -b "$J2" -H 'X-Strata: 1' -F "file=@$TMP/pwn.txt;filename=album/2026/photo.txt" "$B/api/files/upload?path=$P" >/dev/null
check "folder upload keeps sub-folders" "$(u GET "/api/files?path=$P/album/2026")" "photo.txt"
vm "sudo rm -f $P/evil $P/leak"

section "Injection & limits"
check "NFS option injection refused" "$(c POST /api/shares -d '{"name":"Inj","path":"/srv/strata/main/Inj","nfs":true,"nfsClients":"*","nfsOptions":"rw) *(rw,no_root_squash"}')" "invalid NFS"
check "NFS default-options client refused" "$(c POST /api/shares -d '{"name":"Inj","path":"/srv/strata/main/Inj","nfs":true,"nfsClients":"-rw,no_root_squash"}')" "invalid NFS"
check "no_root_squash never exported" "$(vm "sudo exportfs -v | grep -c no_root_squash")" "0"
check "smb.conf %-substitution path refused" "$(c POST /api/shares -d '{"name":"Inj","path":"/srv/strata/main/%H","smb":true}')" "not allowed"
check "RAID fail of a non-member refused" "$(c POST /api/storage/raid/data/fail -d '{"device":"--stop"}')" "not a member"
check "ZFS device option refused" "$(c POST /api/storage/zfs/tank/offline -d '{"device":"-t"}')" "invalid device"
check "privileged group refused" "$(c POST /api/users -d '{"username":"bob","password":"Bob-Pass-12","groups":["sudo"]}')" "privileged"
check "user does not see admin jobs" "$(u GET /api/jobs)" "[]"
python3 -c 'print("{\"username\":\"" + "a"*2000000 + "\"}")' > "$TMP/big.json"
check "oversized login body refused" "$(curl -s -X POST -H 'X-Strata: 1' --data-binary @"$TMP/big.json" $B/api/login)" "too large"
check "cross-origin websocket refused" "$(curl -s -o /dev/null -w '%{http_code}' -b "$J" -H 'Connection: Upgrade' -H 'Upgrade: websocket' -H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' -H 'Origin: http://evil.test' "$B/api/system/terminal")" "403"


printf '  (time) setup %s s\n' "$SECONDS"
diag_end

# The other sections, in their own files and in name order (vm/e2e.d/README.md):
# 0NN- the main ones (Docker, ZFS pool tank and share Media first), then the
# features, then z1- to z3- (restore point, reboots) last.
for f in vm/e2e.d/*.sh; do
  [ -f "$f" ] || continue
  if [ -n "$SHARD" ]; then
    case " $SHARD_LIST " in *" $(basename "$f") "*) ;; *) continue ;; esac
  elif [ -n "$SECTIONS" ]; then
    want=""
    for p in $SECTIONS; do case "$(basename "$f")" in "$p"*) want=1 ;; esac; done
    [ -n "$want" ] || continue
  fi
  E2E_NAME=$(basename "$f") E2E_T0=$SECONDS # a section may set f
  diag_begin "$E2E_NAME"
  # shellcheck source=/dev/null
  . "$f"
  printf '  (time) %s %s s\n' "$E2E_NAME" $((SECONDS - E2E_T0))
  diag_end
done

if [ -n "$SMOKE" ]; then
  section "Reboot (smoke)"
  BOOT=$(boot_id); vm "sudo systemctl reboot"
  wait_reboot "$BOOT"
  check "session survives reboot" "$(c GET /api/me)" "\"username\":\"$ADMIN_USER\""
  check "RAID assembled" "$(raid_health)" "healthy"
  check "volumes remounted" "$(c GET /api/storage/volumes | py 'print(sorted(v["name"] for v in d if v["mounted"]))')" "['fast', 'main']"
  check "services active" "$(vm "systemctl is-active strata smbd nfs-server | sort -u")" "active"
  printf '\n%s passed, %s failed (smoke)\n' "$PASSES" "$FAILS"
  [ "$FAILS" -eq 0 ]
  exit
fi

printf '\n%s passed, %s failed%s\n' "$PASSES" "$FAILS" "${SHARD:+ (shard $SHARD)}"
[ "$FAILS" -eq 0 ]
