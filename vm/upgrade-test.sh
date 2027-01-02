#!/bin/bash
# Upgrade test: installs an older StrataOS on a fresh VM, fills it with real
# data and settings (volumes, an administrator and a user, shares with files,
# a snapshot task, a backup, an app in a container, changed settings), then
# upgrades it to dist/strataos_<VERSION>_amd64.deb the way a NAS does: the
# old version's own "Update StrataOS" button, from a signed APT repository
# built in the VM with packaging/make-repo.sh. Everything must be kept and
# still work (sign-in, files, tasks, the app, settings), including after a
# reboot, after going back to the old version (the restore point taken by
# the update) and after upgrading again.
#
#   OLD_VER=0.24.5 vm/upgrade-test.sh    a published release (downloaded from
#                                        GitHub, checked against its SHA256SUMS)
#   OLD_VER=latest vm/upgrade-test.sh    the newest published release older than VERSION
#   OLD_REF=v0.26.1 vm/upgrade-test.sh   built from git (default: the latest tag)
#   UPGRADE_VIA=apt                      upgrade with apt-get instead of the button,
#                                        and go back with apt (as the automatic rollback)
#   ROLLBACK=0                           skip going back to the old version
#
# vm/upgrade-matrix.sh runs it for several releases. Credentials are test-only.
set -uo pipefail
cd "$(dirname "$0")/.."
VERSION=$(cat VERSION)
NEW=dist/strataos_${VERSION}_amd64.deb
OLD_VER=${OLD_VER:-}
UPGRADE_VIA=${UPGRADE_VIA:-app}
ROLLBACK=${ROLLBACK:-1}
[ -f "$NEW" ] || { echo "missing $NEW (make deb)"; exit 1; }
export VM_STATE=$PWD/vm/state-up VM_HOSTNAME=strata-up VM_WEB_PORT=7100 VM_SSH_PORT=2252 VM_HTTPS_PORT=7473 \
  VM_SMB_PORT=4480 SEED_PORT=8749 VM_EXTRA_PORTS="" VM_DISKS=3
B=http://localhost:7100
ADMIN_USER=admin ADMIN_PASS=Strata-Test-2026 USER_NAME=alice USER_PASS=Alice-Pass-1
J=$(mktemp) J2=$(mktemp) J3=$(mktemp) OLD=$(mktemp -d)
trap 'rm -f "$J" "$J2" "$J3" "$J.f"; git worktree remove --force "$OLD/src" >/dev/null 2>&1; rm -rf "$OLD"' EXIT
FAILS=0 PASSES=0
c() { local m=$1 p=$2; shift 2; curl -s -b "$J" -c "$J" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
u() { local m=$1 p=$2; shift 2; curl -s -b "$J2" -c "$J2" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
py() { python3 -c "import sys,json; d=json.load(sys.stdin); $1"; }
check() { case "$2" in *"$3"*) PASSES=$((PASSES + 1)); printf '  \033[32m✔\033[0m %s\n' "$1" ;; *) FAILS=$((FAILS + 1)); printf '  \033[31m✘ %s\033[0m\n    expected %q, got: %s\n' "$1" "$3" "${2:0:300}" ;; esac; }
section() { printf '\n\033[1;36m== %s\033[0m\n' "$1"; }
vm() { ./vm/vm.sh ssh "$@" 2>/dev/null; }
wait_api() { for _ in $(seq 1 90); do curl -sf "$B/api/setup" >/dev/null && return; sleep 2; done; }
# wait_version <version>: the API answers with this version (an update restarts it).
wait_version() { for _ in $(seq 1 180); do curl -s "$B/api/setup" | grep -q "\"version\":\"$1\"" && return; sleep 3; done; }
job() {
  local id; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 300); do st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2; done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
dev() { c GET /api/storage/disks | py "print([x['path'] for x in d if x['serial']=='$1'][0])"; }
# pull_image <image>… (images downloaded with retries before an install).
. vm/e2e-images.sh

REL=https://github.com/Nathplay15/StrataOS/releases
# latest_release: the newest published final release older than VERSION.
latest_release() {
  curl -fsSL ${GH_TOKEN:+-H "Authorization: Bearer $GH_TOKEN"} "https://api.github.com/repos/Nathplay15/StrataOS/releases?per_page=100" |
    python3 -I -c 'import sys,json,re
cur = tuple(int(x) for x in re.match(r"(\d+)\.(\d+)\.(\d+)", sys.argv[1]).groups())
best = None
for r in json.load(sys.stdin):
    m = re.fullmatch(r"v(\d+)\.(\d+)\.(\d+)", r["tag_name"])
    if not m or r["draft"] or r["prerelease"]:
        continue
    v = tuple(int(x) for x in m.groups())
    name = "strataos_%d.%d.%d_amd64.deb" % v
    if v < cur and any(a["name"] == name for a in r["assets"]) and (best is None or v > best):
        best = v
print("%d.%d.%d" % best if best else "")' "$VERSION"
}
# fetch_release <version>: downloads its amd64 package once (vm/images/releases),
# checked against the release's SHA256SUMS, and prints its path.
fetch_release() {
  local v=$1 d=vm/images/releases f
  f=strataos_${v}_amd64.deb
  mkdir -p "$d"
  if [ ! -s "$d/$f" ]; then
    curl -fsSL -o "$d/SHA256SUMS-$v" "$REL/download/v$v/SHA256SUMS" || return 1
    curl -fsSL -o "$d/$f.part" "$REL/download/v$v/$f" || return 1
    sum=$(awk -v f="$f" '$2 == f || $2 == "*" f {print $1}' "$d/SHA256SUMS-$v")
    [ -n "$sum" ] && [ "$(sha256sum "$d/$f.part" | cut -d' ' -f1)" = "$sum" ] || { rm -f "$d/$f.part"; echo "checksum mismatch for $f" >&2; return 1; }
    mv "$d/$f.part" "$d/$f"
  fi
  echo "$d/$f"
}

if [ -n "$OLD_VER" ]; then
  section "Published release $OLD_VER"
  [ "$OLD_VER" = latest ] && OLD_VER=$(latest_release)
  [[ "$OLD_VER" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "no published release found (OLD_VER)"; exit 1; }
  OLDDEB=$(fetch_release "$OLD_VER") || { echo "cannot download StrataOS $OLD_VER"; exit 1; }
  OLDVER=$OLD_VER
else
  OLD_REF=${OLD_REF:-$(git describe --tags --abbrev=0 2>/dev/null)}
  [ -n "$OLD_REF" ] || { echo "set OLD_REF or OLD_VER (no tag found)"; exit 1; }
  section "Build $OLD_REF"
  git worktree add --detach "$OLD/src" "$OLD_REF" >/dev/null 2>&1 || { echo "cannot check out $OLD_REF"; exit 1; }
  (cd "$OLD/src" && make deb >"$OLD/build.log" 2>&1) || { tail -20 "$OLD/build.log"; exit 1; }
  OLDDEB=$(ls "$OLD"/src/dist/strataos_*_amd64.deb)
  OLDVER=$(cat "$OLD/src/VERSION")
fi
check "previous version ready" "$OLDDEB" "strataos_${OLDVER}_amd64.deb"
[ "$OLDVER" != "$VERSION" ] || { echo "the previous version is $VERSION itself"; exit 1; }

section "StrataOS $OLDVER with data"
./vm/vm.sh destroy >/dev/null 2>&1
./vm/vm.sh create >/dev/null || exit 1
./vm/vm.sh deploy "$OLDDEB" >/dev/null || exit 1
wait_api
check "old version running" "$(curl -s $B/api/setup)" "\"version\":\"$OLDVER\""
# Updates come from an APT repository in the VM holding both packages,
# signed with a key made there (packaging/make-repo.sh), in place of the
# package's sources file (a conffile: kept by the upgrade). The published
# repository is not used: the test must not depend on what it holds.
R=/var/tmp/strata-upgrade-repo
vm "sudo rm -rf $R; sudo mkdir -p $R/packaging/keys $R/dist; sudo chmod 755 /var/tmp $R"
vm "command -v apt-ftparchive >/dev/null && command -v gpg >/dev/null || sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq apt-utils gnupg >/dev/null 2>&1"
vm "echo $(base64 -w0 packaging/make-repo.sh) | base64 -d | sudo tee $R/packaging/make-repo.sh >/dev/null; sudo chmod 755 $R/packaging/make-repo.sh"
scp -q -i "$VM_STATE/id_ed25519" -P "$VM_SSH_PORT" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR \
  "$NEW" "$OLDDEB" debian@127.0.0.1:/tmp/
vm "sudo mv /tmp/$(basename "$NEW") /tmp/$(basename "$OLDDEB") $R/dist/"
check "APT repository with both versions" "$(vm "cd $R && sudo ./packaging/make-repo.sh 2>&1 | tail -1")" "stable 2 package(s)"
vm "sudo chmod -R a+rX $R/dist/apt; printf 'Types: deb\nURIs: file:$R/dist/apt\nSuites: stable\nComponents: main\nSigned-By: $R/packaging/keys/strataos-archive.gpg\n' | sudo tee /etc/apt/sources.list.d/strataos.sources >/dev/null; sudo rm -f /etc/apt/sources.list.d/strataos-beta.sources /etc/apt/sources.list.d/strataos_mirror.sources"

c POST /api/setup -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\",\"fullName\":\"Test\",\"hostname\":\"strata-up\"}" >/dev/null
c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\",\"remember\":true}" >/dev/null
check "ext4 volume" "$(job "$(c POST /api/storage/volumes -d "{\"name\":\"main\",\"fsType\":\"ext4\",\"devices\":[\"$(dev STRATA-HDD-1)\"]}")")" "success"
check "btrfs volume" "$(job "$(c POST /api/storage/volumes -d "{\"name\":\"fast\",\"fsType\":\"btrfs\",\"devices\":[\"$(dev STRATA-HDD-2)\"],\"dataProfile\":\"single\"}")")" "success"
c POST /api/users -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\",\"role\":\"user\"}" >/dev/null
c POST /api/shares -d "{\"name\":\"Docs\",\"path\":\"/srv/strata/main/Docs\",\"smb\":true,\"browseable\":true,\"recycleBin\":true,\"quotaGb\":5,\"permissions\":{\"$USER_NAME\":\"rw\"}}" >/dev/null
echo "signed contract" > "$J.f"
curl -s -b "$J" -H 'X-Strata: 1' -F "f=@$J.f;filename=contract.txt" "$B/api/files/upload?path=/srv/strata/main/Docs" >/dev/null
VID=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="fast"][0])')
SID=$(c POST /api/schedules -d "{\"name\":\"snap\",\"type\":\"snapshot\",\"cron\":\"0 3 * * *\",\"enabled\":true,\"targetKind\":\"btrfs\",\"target\":\"$VID\",\"keepCount\":3}" | py 'print(d["id"])')
check "snapshot task" "$(job "$(c POST /api/schedules/$SID/run)")" "success"
BK=$(c POST /api/backups -d '{"name":"versions","kind":"restic","sources":["/srv/strata/main/Docs"],"destType":"local","destPath":"/srv/strata/fast/restic","password":"Restic-Test-Pass","cron":"0 1 * * *","enabled":true}' | py 'print(d["id"])')
check "backup" "$(job "$(c POST /api/backups/$BK/run)")" "success"
SET=$(c GET /api/settings | py 'd["monthlyReport"]=True; d["webhookUrl"]="http://127.0.0.1:9/hook"; print(json.dumps(d))')
c PUT /api/settings -d "$SET" >/dev/null
# An app in a container (a custom app from a compose file: the same API
# since 0.20), restarted by Docker after a reboot.
WHOAMI=$'services:\n  whoami:\n    image: traefik/whoami:latest\n    restart: unless-stopped\n    ports:\n      - "8099:80"\n'
pull_image traefik/whoami:latest
check "app installed" "$(job "$(c POST /api/apps/custom -d "$(WHOAMI="$WHOAMI" python3 -c 'import json,os; print(json.dumps({"stack":"whoami","name":"Who am I","webPort":8099,"compose":os.environ["WHOAMI"]}))')")")" "success"
app_state() { vm "for i in \$(seq 1 30); do curl -s -m 5 http://127.0.0.1:8099/ | grep -q Hostname && break; sleep 2; done; curl -s -m 5 http://127.0.0.1:8099/ | grep -c Hostname"; }
apps_list() { c GET /api/apps | py 'print([(x["stack"], x["name"], x["webPort"]) for x in d["custom"]])'; }
check "app answers" "$(app_state)" "1"
APPS0=$(apps_list)
# A films folder as on a real NAS (shared before: every user reads it, no
# right given), and the exact state of the shares, their folders and files:
# nothing may be renamed, moved, re-permissioned or deleted by the upgrade.
c POST /api/shares -d '{"name":"Films","path":"/srv/strata/main/Films","smb":true,"browseable":true,"recycleBin":true,"permissions":{}}' >/dev/null
vm "sudo mkdir -p '/srv/strata/main/Films/Heat (1995)'; sudo dd if=/dev/urandom of='/srv/strata/main/Films/Heat (1995)/Heat (1995).mkv' bs=1M count=3 status=none; sudo touch -d '2020-01-02 03:04:05' '/srv/strata/main/Films/Heat (1995)/Heat (1995).mkv'"
shares_state() { c GET /api/shares | py 'print(json.dumps(sorted([{k: s.get(k) for k in ("name", "path", "permissions", "smb", "nfs", "guest", "browseable", "recycleBin", "timeMachine", "quotaGb")} for s in d], key=lambda x: x["name"]), sort_keys=True))'; }
files_state() { vm "cd /srv/strata/main && sudo find Docs Films -printf '%p %y %s %T@ %m %u %g\n' | sort; sudo getfacl -R -p Docs Films 2>/dev/null | sort | md5sum; sudo find Docs Films -type f -exec sha256sum {} + | sort"; }
backup_state() { c GET /api/backups | py 'print(json.dumps([{k: b.get(k) for k in ("id", "name", "kind", "sources", "destType", "destPath", "cron", "enabled", "excludes", "delete")} for b in d], sort_keys=True))'; }
schedules_state() { c GET /api/schedules | py 'print(json.dumps([{k: x.get(k) for k in ("id", "name", "type", "cron", "enabled", "target", "targetKind", "keepCount")} for x in d], sort_keys=True))'; }
users_state() { c GET /api/users | py 'print(json.dumps(sorted([{k: u.get(k) for k in ("username", "role", "groups", "ssh", "docker", "disabled")} for u in d], key=lambda x: x["username"]), sort_keys=True))'; }
settings_state() { c GET /api/settings | py 'print(json.dumps({k: d.get(k) for k in ("monthlyReport", "webhookUrl", "workgroup", "serverString", "sessionHours", "smbMinProto", "trashDays", "notifyLang")}, sort_keys=True))'; }
# What the first-run experience looks like before the upgrade: a version
# before 0.15.6 had no setup wizard, simple mode or getting-started list
# (an upgrade from it shows every feature, no wizard, no list); from 0.15.6
# on, the upgrade must leave them as they were.
setup_state() { c GET /api/me | py 'print("setup" in d)'; }
level_state() { c GET /api/ui | py 'print(d["level"])' 2>/dev/null || echo advanced; }
start_state() { c GET /api/ui/start | py 'print(d["show"])' 2>/dev/null || echo False; }
protect_state() { echo "$(c GET /api/system/updates/auto | py 'print(repr(d["strata"]), repr(d["security"]), repr(d["system"]))') $(c GET /api/guard | py 'print(d["config"]["enabled"])')"; }
SETUP0=$(setup_state) LEVEL0=$(level_state) START0=$(start_state) PROTECT0=$(protect_state)
SHARES0=$(shares_state) FILES0=$(files_state) BACKUPS0=$(backup_state) SCHED0=$(schedules_state) USERS0=$(users_state) SETTINGS0=$(settings_state) ISSUE0=$(vm "md5sum /etc/issue")
check "state recorded before the upgrade" "$(echo "$SHARES0" | grep -c Films) $(echo "$FILES0" | grep -c 'Heat (1995).mkv') $(echo "$APPS0" | grep -c whoami)" "1 2 1"
BEFORE=$(date +%s)

# same_state <when>: everything recorded before the upgrade, unchanged.
same_state() {
  check "shares unchanged $1 (names, paths, rights, options)" "$(shares_state)" "$SHARES0"
  check "folders and files unchanged $1 (names, sizes, dates, modes, owners, ACLs, contents)" "$(files_state)" "$FILES0"
  check "backup tasks unchanged $1" "$(backup_state)" "$BACKUPS0"
  check "scheduled tasks unchanged $1" "$(schedules_state)" "$SCHED0"
  check "users unchanged $1" "$(users_state)" "$USERS0"
  check "settings unchanged $1" "$(settings_state)" "$SETTINGS0"
  check "app listed $1" "$(apps_list)" "$APPS0"
  check "app running $1" "$(app_state)" "1"
}

section "Upgrade $OLDVER → $VERSION ($UPGRADE_VIA)"
check "new version offered" "$(job "$(c POST /api/system/updates/refresh)" | xargs) $(c GET /api/system/updates/strata | py 'print(d["candidate"])')" "success $VERSION"
if [ "$UPGRADE_VIA" = apt ]; then
  vm "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold strataos" >/dev/null
else
  # The update job is cut short when the new package restarts the service:
  # its answer is the version the API reports afterwards.
  check "update started from the interface" "$(c POST /api/system/updates/strata)" '"id"'
fi
wait_version "$VERSION"
wait_api
check "new version running" "$(curl -s $B/api/setup)" "\"version\":\"$VERSION\""
if [ "$UPGRADE_VIA" != apt ]; then
  # The new version confirms itself (the update check is disarmed): no rollback.
  check "new version confirmed itself (no rollback)" "$(vm "for i in \$(seq 1 100); do sudo test -e /var/lib/strata/update-check.env || break; sleep 3; done; sudo test -e /var/lib/strata/update-check.env && echo armed || echo confirmed")" "confirmed"
fi
check "settings migrated to the current format" "$(vm "sudo python3 -c 'import json; print(json.load(open(\"/var/lib/strata/state.json\")).get(\"schema\"))'" | tr -d '\r')" "$(sed -n 's/^const schema = //p' backend/internal/store/store.go)"
check "session kept" "$(c GET /api/me)" "\"username\":\"$ADMIN_USER\""
check "administrator can sign in again" "$(curl -s -c "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}")" "\"username\":\"$ADMIN_USER\""
check "setup wizard state unchanged by the upgrade" "$(setup_state)" "$SETUP0"
check "interface level unchanged by the upgrade ($LEVEL0)" "$(level_state)" "$LEVEL0"
check "getting-started list unchanged by the upgrade" "$(start_state)" "$START0"
check "protections unchanged by the upgrade ($PROTECT0)" "$(protect_state)" "$PROTECT0"
check "user can still sign in" "$(u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}")" '"username":"alice"'
check "volumes mounted" "$(c GET /api/storage/volumes | py 'print(sorted(v["name"] for v in d if v["mounted"]))')" "['fast', 'main']"
check "share and quota kept" "$(c GET /api/shares | py 'print([(s["name"], s.get("quotaGb")) for s in d])')" "('Docs', 5"
check "file reachable over SMB" "$(vm "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq smbclient >/dev/null 2>&1; rm -f /tmp/c.txt; smbclient //localhost/Docs -U '$USER_NAME%$USER_PASS' -c 'get contract.txt /tmp/c.txt' >/dev/null 2>&1; cat /tmp/c.txt")" "signed contract"
check "settings kept" "$(c GET /api/settings | py 'print(d.get("monthlyReport"), d.get("webhookUrl"))')" "True http://127.0.0.1:9/hook"
check "scheduled task kept" "$(c GET /api/schedules | py 'print([s["name"] for s in d])')" "snap"
check "snapshot task after upgrade" "$(job "$(c POST /api/schedules/$SID/run)")" "success"
check "backup after upgrade" "$(job "$(c POST /api/backups/$BK/run)")" "success"
check "backup history kept" "$(c GET /api/backups | py 'print(len(d[0]["history"]))')" "2"
check "new features available" "$(c GET /api/guard | py 'print("config" in d)') $(c GET /api/energy | py 'print("config" in d)') $(c GET /api/vaults | py 'print(type(d).__name__)') $(c GET /api/fleet | py 'print(len(d))')" "True True list 1"
same_state "by the upgrade"
check "login prompt text unchanged (English system)" "$(vm "md5sum /etc/issue")" "$ISSUE0"
check "no error since the upgrade" "$(c GET /api/system/events | py "import datetime; print([e['message'] for e in d if e['level']=='error' and datetime.datetime.fromisoformat(e['time']).timestamp() > $BEFORE])")" "[]"

section "Reboot after the upgrade"
vm "sudo systemctl reboot"; sleep 10
for _ in $(seq 1 60); do vm true && break; sleep 3; done
wait_api
check "still running after a reboot" "$(c GET /api/me) $(vm 'systemctl is-active strata smbd')" "active"
check "volumes remounted" "$(c GET /api/storage/volumes | py 'print(sorted(v["name"] for v in d if v["mounted"]))')" "['fast', 'main']"
same_state "after the reboot"

if [ "$ROLLBACK" = 1 ]; then
  # Going back: the restore point the update took (Updates → Restore, a
  # restart), or with UPGRADE_VIA=apt what the automatic rollback
  # (packaging/scripts/update-check) runs. The old version must start on the
  # settings the new one wrote, and the next upgrade keep them.
  section "Back to $OLDVER, then $VERSION again"
  if [ "$UPGRADE_VIA" = apt ]; then
    vm "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y --allow-downgrades -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold strataos=$OLDVER" >/dev/null
  else
    RP=$(c GET /api/system/restore-points | py 'print(next((p["name"] for p in d["points"] if "before-update" in p["name"]), ""))')
    check "restore point taken by the update" "$RP" "before-update"
    BOOT=$(vm "cat /proc/sys/kernel/random/boot_id")
    check "restore point applied" "$(c POST "/api/system/restore-points/$RP/rollback")" '"ok":true'
    for _ in $(seq 1 200); do b=$(vm "cat /proc/sys/kernel/random/boot_id"); [ -n "$b" ] && [ "$b" != "$BOOT" ] && break; sleep 3; done
  fi
  wait_version "$OLDVER"
  wait_api
  check "old version running again" "$(curl -s $B/api/setup)" "\"version\":\"$OLDVER\""
  check "administrator signs in on the old version" "$(curl -s -c "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}")" "\"username\":\"$ADMIN_USER\""
  c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\",\"remember\":true}" >/dev/null
  same_state "on the old version"
  # A source the old version does not know (its key went with the newer
  # package) would break every later update.
  check "package lists refreshed on the old version" "$(vm "sudo apt-get update 2>&1 | grep -E '^(E|W|Err)' ; echo done" | tr -d '\r' | tr '\n' ' ' | sed 's/^/>/')" ">done"
  vm "sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold strataos" >/dev/null
  wait_version "$VERSION"
  wait_api
  check "new version running again" "$(curl -s $B/api/setup)" "\"version\":\"$VERSION\""
  c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\",\"remember\":true}" >/dev/null
  same_state "after upgrading again"
  check "no error since the upgrade (round trip)" "$(c GET /api/system/events | py "import datetime; print([e['message'] for e in d if e['level']=='error' and datetime.datetime.fromisoformat(e['time']).timestamp() > $BEFORE])")" "[]"
fi

./vm/vm.sh destroy >/dev/null 2>&1
printf '\n%s passed, %s failed (upgrade from %s)\n' "$PASSES" "$FAILS" "$OLDVER"
[ "$FAILS" -eq 0 ]
