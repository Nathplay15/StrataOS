# shellcheck shell=bash
# Rescue of the NAS, 0.21: a system backup brought back from an off-site
# versioned backup (found in its newest version, signature and checksum
# checked), the rescue stick that carries the system backup itself
# (encrypted after the installer image, which stays byte for byte the
# image; read back by `strata rescue-open`, the command the installer's
# restore entry runs), and the media-server restore API (listing and
# refusals; the restore itself is covered by the unit tests: installing
# Jellyfin needs its repository). The installer image is put in the NAS
# cache beforehand: no download from the release.
section "Rescue 0.21: stick with the system backup, off-site system backups, media server restore"
SYS=/srv/strata/main/e2e-rescue-sys
REPO=/srv/strata/fast/e2e-rescue-repo  # off site: on another volume than the system backup
vm "sudo rm -rf $SYS $REPO; sudo mkdir -p $SYS/strataos-system-backup"

# ---- A system backup, copied off site by a versioned backup ----
OT=$(c POST /api/backups -d "{\"name\":\"e2e rescue off-site\",\"kind\":\"restic\",\"sources\":[\"$SYS/strataos-system-backup\"],\"destType\":\"local\",\"destPath\":\"$REPO\",\"offsite\":true,\"password\":\"Restic-Rescue-2026\",\"cron\":\"\",\"enabled\":true}" | py 'print(d["id"])')
check "off-site task created" "$([ -n "$OT" ] && echo created)" "created"
c PUT /api/system/rescue/plan -d "{\"enabled\":false,\"folder\":\"$SYS\",\"keep\":2,\"offsite\":\"$OT\"}" >/dev/null
check "plan with the off-site copy" "$(c GET /api/system/rescue | py 'print(d["plan"].get("offsite"), d["plan"].get("folder"))')" "$OT $SYS"
check "system backup now" "$(job "$(c POST /api/system/rescue/backup)")" "success"
check "the system backup can go on the stick" "$(c GET /api/system/rescue | py 'b=d.get("stickBackup") or {}; print(b.get("path","").startswith("'$SYS'/strataos-system-backup/"), d["minPassphrase"], d.get("stickNeed",0) > b.get("size",0))')" "True 12 True"
check "off-site copy made" "$(job "$(c POST "/api/backups/$OT/run")")" "success"
SUM=$(c GET /api/system/rescue | py 'print(d["stickBackup"]["sha256"])')
NAME=$(c GET /api/system/rescue | py 'import os; print(os.path.basename(d["stickBackup"]["path"]))')

# ---- Found off site, brought back ----
check "plain users cannot look off site" "$(u GET /api/system/rescue/offsite)" "administrator"
check "found in the newest version, signed, already here" "$(c GET /api/system/rescue/offsite | py "b=[x for x in d['backups'] if x['task']=='$OT']; print(len(b), b[0]['name'] if b else '', b[0]['sha256']=='$SUM' if b else '', b[0].get('here', False) if b else '')")" "1 $NAME True True"
OFF=$(c GET /api/system/rescue/offsite | py "b=[x for x in d['backups'] if x['task']=='$OT'][0]; print(json.dumps({'task': b['task'], 'point': b['point'], 'path': b['path']}))")
check "already in the folder: refused" "$(c POST /api/system/rescue/offsite/fetch -d "$OFF")" "already in that folder"
check "not a system backup path: refused" "$(c POST /api/system/rescue/offsite/fetch -d "{\"task\":\"$OT\",\"point\":\"x\",\"path\":\"/etc/shadow\"}")" "not a system backup"
check "a folder on the system disk: refused" "$(c POST /api/system/rescue/offsite/fetch -d "$(echo "$OFF" | py 'd["folder"]="/srv/strata"; print(json.dumps(d))')")" "data volume"
vm "sudo rm -rf $SYS/strataos-system-backup/$NAME"
check "brought back from the off-site copy" "$(job "$(c POST /api/system/rescue/offsite/fetch -d "$OFF")")" "success"
check "the archive is the same" "$(vm "sudo sh -c 'sha256sum $SYS/strataos-system-backup/$NAME/system.tar.* | cut -d\" \" -f1'")" "$SUM"
check "root only" "$(vm "sudo stat -c %a $SYS/strataos-system-backup $SYS/strataos-system-backup/$NAME" | tr '\n' ' ')" "700 700"
check "written in the log" "$(c GET '/api/system/events?limit=50' | py 'print([x["message"] for x in d if x["message"].startswith("System backup brought back")][:1])')" "System backup brought back"

# ---- Rescue stick carrying the system backup ----
./vm/vm.sh usb-plug >/dev/null
UD=""
for _ in $(seq 1 20); do
  UD=$(c GET /api/system/rescue | py "print(([x['device'] for x in d['disks'] if not x.get('why')] or [''])[0])")
  [ -n "$UD" ] && break; sleep 2
done
check "a free USB disk is offered" "${UD:-none}" "/dev/"
ISO=$(c GET /api/system/rescue | py 'print(d["isoName"])')
vm "sudo sh -c 'mkdir -p /var/cache/strata/rescue && cd /var/cache/strata/rescue && head -c 12582912 /dev/urandom > $ISO && sha256sum $ISO | cut -d\" \" -f1 > $ISO.sha256'"
check "a short passphrase is refused" "$(c POST /api/system/rescue/usb -d "{\"device\":\"$UD\",\"withBackup\":true,\"passphrase\":\"short\"}")" "at least 12 characters"
check "plain users cannot write a stick" "$(u POST /api/system/rescue/usb -d "{\"device\":\"$UD\",\"withBackup\":true,\"passphrase\":\"e2e rescue passphrase\"}")" "administrator"
check "stick with the system backup written and read back" "$(job "$(c POST /api/system/rescue/usb -d "{\"device\":\"$UD\",\"withBackup\":true,\"passphrase\":\"e2e rescue passphrase\"}")")" "success"
check "the image is unchanged on the stick" "$(vm "sudo cmp -n 12582912 $UD /var/cache/strata/rescue/$ISO && echo same")" "same"
check "the passphrase is not in the audit log" "$(c GET '/api/system/events?limit=50' | py 'print(any("e2e rescue passphrase" in x["message"] for x in d))')" "False"
vm "printf '%s\n' 'e2e rescue passphrase' | sudo tee /root/e2e-rescue-pass >/dev/null; printf '%s\n' 'not the passphrase!' | sudo tee /root/e2e-rescue-bad >/dev/null; sudo chmod 600 /root/e2e-rescue-pass /root/e2e-rescue-bad"
check "the installer finds the backup on the stick" "$(vm "sudo strata rescue-open probe $UD >/dev/null && echo found")" "found"
check "a wrong passphrase is told" "$(vm "sudo strata rescue-open check $UD /root/e2e-rescue-bad; echo rc=\$?" 2>&1)" "rc=3"
check "the right passphrase opens it" "$(vm "sudo strata rescue-open check $UD /root/e2e-rescue-pass && echo ok")" "ok"
vm "sudo rm -rf /var/tmp/e2e-rescue && sudo mkdir -m 700 /var/tmp/e2e-rescue"
check "decrypted like the installer does" "$(vm "sudo strata rescue-open extract $UD /root/e2e-rescue-pass /var/tmp/e2e-rescue >/dev/null && echo ok")" "ok"
check "the stick's archive is the system backup" "$(vm "sudo sh -c 'sha256sum /var/tmp/e2e-rescue/system.tar.* | cut -d\" \" -f1'")" "$SUM"
check "with its signed manifest" "$(vm "sudo ls /var/tmp/e2e-rescue" | tr '\n' ' ')" "manifest.json manifest.sig"
check "a disk without a backup: none found" "$(vm "sudo strata rescue-open probe /dev/vda; echo rc=\$?" 2>&1)" "rc=2"
vm "sudo rm -rf /var/tmp/e2e-rescue /root/e2e-rescue-pass /root/e2e-rescue-bad /var/cache/strata/rescue"
./vm/vm.sh usb-unplug >/dev/null

# ---- Media server restore (API) ----
MB=/srv/strata/main/e2e-rescue-media
vm "sudo rm -rf $MB; sudo mkdir -p $MB/mediaservers/jellyfin/var_lib_jellyfin $MB/mediaservers/jellyfin/etc_jellyfin; echo '{\"id\":\"jellyfin\",\"name\":\"Jellyfin\",\"service\":\"jellyfin\",\"folders\":{\"var_lib_jellyfin\":\"/var/lib/jellyfin\",\"etc_jellyfin\":\"/etc/jellyfin\"},\"date\":\"2026-12-20T03:00:00Z\"}' | sudo tee $MB/mediaservers/jellyfin/manifest.json >/dev/null"
MT=$(c POST /api/backups -d "{\"name\":\"e2e rescue media\",\"kind\":\"rsync\",\"sources\":[],\"mediaServers\":[\"jellyfin\"],\"destType\":\"local\",\"destPath\":\"$MB\",\"cron\":\"\",\"enabled\":true}" | py 'print(d.get("id",""))')
check "the media server backup of a task is listed" "$(c GET /api/mediaservers/jellyfin/backups | py "print([(x['kind'], x['path']) for x in d if x['task']=='$MT'])")" "[('folder', '$MB/mediaservers/jellyfin')]"
check "unknown media server" "$(c GET /api/mediaservers/emby/backups)" "unknown media server"
check "plain users cannot restore" "$(u POST /api/mediaservers/jellyfin/restore -d "{\"path\":\"$MB/mediaservers/jellyfin\"}")" "administrator"
if [ "$(c GET /api/mediaservers | py 'print({x["id"]: x["mode"] for x in d}["jellyfin"])')" != native ]; then
  check "not installed as a package: install first" "$(c POST /api/mediaservers/jellyfin/restore -d "{\"path\":\"$MB/mediaservers/jellyfin\"}")" "from the App Center first"
fi
[ -n "$MT" ] && c DELETE "/api/backups/$MT" >/dev/null
c PUT /api/system/rescue/plan -d '{"enabled":false}' >/dev/null
c DELETE "/api/backups/$OT" >/dev/null
vm "sudo rm -rf $SYS $REPO $MB"
