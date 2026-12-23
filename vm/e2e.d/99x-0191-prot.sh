# shellcheck shell=bash
# Protect everything, simply (0.19.1): the 3-2-1 assistant makes the missing
# copy on a USB disk in one call (encrypted versioned backup, generated
# password, first run), the computers backed up to the NAS (a desktop app
# reports its backup, health, alert delay, browse, a file sent back to the
# computer and its answer, download), the scheduled system backup and the
# rescue USB stick, written from the interface and read back (the installer
# image is put in the NAS cache beforehand: no download from the release).
section "Protect everything: 3-2-1 assistant, computers, rescue stick"

# 3-2-1 assistant.
# In the full suite the earlier sections may already meet the rule: then
# nothing is suggested.
check "protection suggests the missing copy" "$(c GET /api/protection | py 's=d["suggest"]; print(True, True, True) if d["rule"]["ok"] and s["need"] == "" and s["left"] == 0 else print(s["need"] in ("offsite", "copy"), len(s["targets"]) > 0, s["left"] >= 1)')" "True True True"
# The assistant backs up every share: an encrypted share left locked by an
# earlier section (019, after a restart) would stop the copy, as it should.
for SH in $(c GET /api/shares | py 'print(" ".join(s["name"] for s in d if s.get("locked")))'); do
  [ "$SH" = Coffre ] && c POST /api/shares/Coffre/unlock -d '{"passphrase":"coffre-secret-1"}' >/dev/null
done
check "assistant: unknown place refused" "$(c POST /api/protection/assistant -d '{"target":"moon"}')" "error"
check "assistant: a folder of the NAS is not a USB disk" "$(c POST /api/protection/assistant -d '{"target":"usb","usbPath":"/srv/strata/main"}')" "choose a USB disk prepared for the backups"
check "assistant: cloud needs https and keys" "$(c POST /api/protection/assistant -d '{"target":"cloud","s3Endpoint":"http://192.0.2.10","bucket":"b","accessKey":"k","secretKey":"s"}')" "give the endpoint"
check "assistant: administrators only" "$(u POST /api/protection/assistant -d '{"target":"usb"}')" "administrator"
./vm/vm.sh usb-plug >/dev/null
UD=""
for _ in $(seq 1 20); do
  UD=$(c GET /api/backups/sources | py "print(([u['device'] for u in d.get('usb') or [] if u.get('blank')] or [''])[0])")
  [ -n "$UD" ] && break; sleep 2
done
check "blank USB disk found" "${UD:-none}" "/dev/"
check "USB disk prepared for the backups" "$(job "$(c POST /api/storage/volumes -d "{\"name\":\"e2eprot\",\"fsType\":\"ext4\",\"devices\":[\"$UD\"]}")")" "success"
AR=$(c POST /api/protection/assistant -d '{"target":"usb","usbPath":"/srv/strata/e2eprot","runNow":true,"name":"e2e 3-2-1 USB"}')
check "assistant made an encrypted versioned backup" "$(echo "$AR" | py 't=d["task"]; print(t["kind"], t["destType"], t["destPath"], t["cron"], t["keepDaily"], t["keepWeekly"], t["keepMonthly"], t.get("password"))')" "restic local /srv/strata/e2eprot/StrataOS backup 0 1 * * * 7 4 12 ********"
check "a strong password, shown once" "$(echo "$AR" | py 'import re; print(bool(re.fullmatch(r"([2-9a-z]{5}-){5}[2-9a-z]{5}", d["password"])))')" "True"
check "every shared folder is backed up" "$(echo "$AR" | py 't=d["task"]; print("/srv/strata/main/Photos" in t["sources"])')" "True"
check "first copy runs at once" "$(job "$(echo "$AR" | py 'print(json.dumps(d["job"]))')")" "success"
AT=$(echo "$AR" | py 'print(d["task"]["id"])')
check "the copy is readable with the password" "$(vm "sudo RESTIC_PASSWORD='$(echo "$AR" | py 'print(d["password"])')' restic -r '/srv/strata/e2eprot/StrataOS backup' snapshots --json" | py 'print(len(d))')" "1"
check "it counts, off-site still missing" "$(c GET /api/protection | py 's=d["suggest"]; print("offsite", ["vault", "cloud"]) if d["rule"]["ok"] else print(s["need"], s["targets"][:2])')" "offsite ['vault', 'cloud']"

# Rescue of the NAS: system backup.
check "rescue offered on this machine" "$(c GET /api/system/rescue | py 'print(d["supported"], d["raspberryPi"], d["isoName"].endswith("-amd64.iso"), d["isoUrl"].startswith("https://github.com/"), d["plan"].get("enabled", False))')" "True False True True False"
check "the USB disk with a volume is not offered as is" "$(c GET /api/system/rescue | py "print([x['why'] for x in d['disks'] if x['device']=='$UD'])")" "volume of the NAS"
check "a system backup folder on the system disk refused" "$(c PUT /api/system/rescue/plan -d '{"enabled":true,"folder":"/srv/strata"}')" "data volume"
vm "sudo mkdir -p /srv/strata/main/e2e-sysbackups"
check "an off-site task must go off site" "$(c PUT /api/system/rescue/plan -d "{\"enabled\":true,\"folder\":\"/srv/strata/main/e2e-sysbackups\",\"offsite\":\"$AT\"}")" "choose a versioned backup that goes off-site"
check "weekly system backup planned" "$(c PUT /api/system/rescue/plan -d '{"enabled":true,"folder":"/srv/strata/main/e2e-sysbackups","keep":1}' >/dev/null; c GET /api/system/rescue | py 'p=d["plan"]; print(p["enabled"], p["folder"], p["cron"], d["keep"])')" "True /srv/strata/main/e2e-sysbackups 30 4 * * 0 1"
check "system backup now" "$(job "$(c POST /api/system/rescue/backup)")" "success"
check "listed with its checksum" "$(c GET /api/system/rescue | py 'b=d["backups"][0]; print(b["path"].startswith("/srv/strata/main/e2e-sysbackups/strataos-system-backup/"), len(b["sha256"]))')" "True 64"
check "the signed manifest is there" "$(vm "sudo sh -c 'ls /srv/strata/main/e2e-sysbackups/strataos-system-backup/*/'")" "manifest.json"
check "a second one replaces the first (keep 1)" "$(job "$(c POST /api/system/rescue/backup)" >/dev/null; vm "sudo ls /srv/strata/main/e2e-sysbackups/strataos-system-backup | wc -l")" "1"
c PUT /api/system/rescue/plan -d '{"enabled":false}' >/dev/null
vm "sudo rm -rf /srv/strata/main/e2e-sysbackups"

# Rescue USB stick, from the installer image in the NAS cache (a small
# stand-in: the real one is downloaded from the release and its signed
# checksums checked, see the unit tests of internal/rescue).
c DELETE "/api/backups/$AT" >/dev/null
PV=$(c GET /api/storage/volumes | py 'print(([v["id"] for v in d if v["name"]=="e2eprot"] or [""])[0])')
[ -n "$PV" ] && c DELETE "/api/storage/volumes/$PV" >/dev/null
check "USB test volume forgotten" "$(c GET /api/storage/volumes | py 'print([v["name"] for v in d if v["name"]=="e2eprot"])')" "[]"
ISO=$(c GET /api/system/rescue | py 'print(d["isoName"])')
check "no image on the NAS yet" "$(curl -s -b "$J" -H 'X-Strata: 1' "$B/api/system/rescue/iso")" "not on the NAS yet"
vm "sudo sh -c 'mkdir -p /var/cache/strata/rescue && cd /var/cache/strata/rescue && head -c 12582912 /dev/urandom > $ISO && sha256sum $ISO | cut -d\" \" -f1 > $ISO.sha256'"
check "the image in the NAS cache is offered" "$(c GET /api/system/rescue | py 'print(d.get("cached"))')" "12582912"
check "image downloaded from the NAS" "$(curl -s -b "$J" -H 'X-Strata: 1' "$B/api/system/rescue/iso" | sha256sum | cut -d' ' -f1)" "$(vm "sudo cat /var/cache/strata/rescue/$ISO.sha256")"
check "the freed USB disk is offered" "$(c GET /api/system/rescue | py "print([(x['device'], x.get('why','')) for x in d['disks'] if x['device']=='$UD'])")" "('$UD', '')"
check "the system disk is never offered" "$(c POST /api/system/rescue/usb -d '{"device":"/dev/vda"}')" "USB disk not found"
check "plain users cannot write a stick" "$(u POST /api/system/rescue/usb -d "{\"device\":\"$UD\"}")" "administrator"
check "rescue stick written and read back" "$(job "$(c POST /api/system/rescue/usb -d "{\"device\":\"$UD\"}")")" "success"
check "the stick holds the image" "$(vm "sudo cmp -n 12582912 $UD /var/cache/strata/rescue/$ISO && echo same")" "same"
check "written in the log" "$(c GET '/api/system/events?limit=50' | py 'print([x["message"] for x in d if x["message"].startswith("Rescue USB stick written")][:1])')" "Rescue USB stick written"
vm "sudo rm -rf /var/cache/strata/rescue"
./vm/vm.sh usb-unplug >/dev/null

# Computers backed up to the NAS: the desktop app (a desktop device token)
# reports its backup; the NAS asks it to restore a file.
pc() { curl -s -X POST "$B/api/mobile/pair" -H 'Content-Type: application/json' -d "$1"; }
SC=$(u POST /api/me/devices/pairing -d "{\"password\":\"$USER_PASS\"}" | py 'print(d.get("short",""))')
DT=$(pc "{\"pairingCode\":\"$SC\",\"deviceName\":\"e2e-pc\",\"kind\":\"desktop\",\"os\":\"Windows 11\"}" | py 'print(d.get("token",""))')
check "a computer paired" "$DT" "stdev_"
dv() { local m=$1 p=$2; shift 2; curl -s -X "$m" -H "Authorization: Bearer $DT" -H 'Content-Type: application/json' "$B$p" "$@"; }
CD=/srv/strata/main/Photos/Computers/e2e-pc
vm "sudo mkdir -p '$CD/Documents' '$CD/StrataOS versions' && echo 'from the NAS' | sudo tee '$CD/Documents/report.txt' >/dev/null"
NOW=$(date -u +%Y-%m-%dT%H:%M:%SZ) OLD=$(date -u -d '-10 days' +%Y-%m-%dT%H:%M:%SZ)
rep() { dv POST /api/sync/backup-report -d "{\"name\":\"e2e-pc\",\"os\":\"Windows 11\",\"app\":\"0.19.1\",\"dest\":\"$CD\",\"folders\":[\"Documents\"],\"enabled\":true,\"lastRun\":\"$1\",\"lastOk\":\"$1\",\"files\":1,\"bytes\":13,\"restore\":true}"; }
check "the app reports its backup" "$(rep "$NOW")" '"restores":[]'
check "a backup folder outside the NAS refused" "$(dv POST /api/sync/backup-report -d '{"dest":"/etc"}')" "must be on the NAS"
check "a browser session cannot report" "$(u POST /api/sync/backup-report -d '{}' -o /dev/null -w '%{http_code}')" "40"
CL=$(c GET /api/computers)
CID=$(echo "$CL" | py 'print([x["id"] for x in d["computers"] if x["name"]=="e2e-pc"][0])')
check "listed with its health" "$(echo "$CL" | py 'x=[x for x in d["computers"] if x["name"]=="e2e-pc"][0]; print(x["kind"], x["user"], x["health"], x["size"], x["folders"], x["restore"], x["paired"])')" "app $USER_NAME ok 13 ['Documents'] True True"
check "default alert after 7 days" "$(echo "$CL" | py 'print(d["alertDays"])')" "7"
check "not for plain users" "$(u GET /api/computers)" "administrator"
check "alert delay changed" "$(c PUT /api/computers/settings -d '{"alertDays":14}' >/dev/null; c GET /api/computers | py 'print(d["alertDays"])')" "14"
check "alert delay out of range refused" "$(c PUT /api/computers/settings -d '{"alertDays":400}')" "choose between 1 and 365 days"
c PUT /api/computers/settings -d '{"alertDays":7}' >/dev/null
check "10 days without backup: late" "$(rep "$OLD" >/dev/null; c GET /api/computers | py 'print([x["health"] for x in d["computers"] if x["name"]=="e2e-pc"])')" "['late']"
rep "$NOW" >/dev/null
check "browse its backup" "$(c GET "/api/computers/$CID/files?path=Documents" | py 'print([(f["name"], f["size"]) for f in d["entries"]])')" "('report.txt', 13)"
check "the history folder stays hidden" "$(c GET "/api/computers/$CID/files" | py 'print([f["name"] for f in d["entries"]])')" "['Documents']"
check "no way out of its folder" "$(c GET "/api/computers/$CID/files?path=../../../../etc" -o /dev/null -w '%{http_code}')" "404"
check "download a file of its backup" "$(curl -s -b "$J" -H 'X-Strata: 1' "$B/api/computers/$CID/download?path=Documents/report.txt")" "from the NAS"
check "restore asked" "$(c POST "/api/computers/$CID/restore" -d '{"path":"Documents/report.txt"}' | py 'print(d["status"], d["path"])')" "pending $CD/Documents/report.txt"
RQ=$(rep "$NOW")
check "the app gets the request with its next report" "$(echo "$RQ" | py 'print([x["path"] for x in d["restores"]])')" "['$CD/Documents/report.txt']"
RID=$(echo "$RQ" | py 'print(d["restores"][0]["id"])')
check "in progress on the NAS" "$(c GET /api/computers | py "print([r['status'] for r in d['restores'] if r['id']=='$RID'])")" "['sent']"
check "the app answers" "$(dv POST "/api/sync/backup-restores/$RID" -d '{"ok":true}')" '"ok":true'
check "restored" "$(c GET /api/computers | py "print([(r['status'], r['user']) for r in d['restores'] if r['id']=='$RID'])")" "('done', '$USER_NAME')"
check "nothing more to restore" "$(rep "$NOW")" '"restores":[]'
check "forget the computer" "$(c DELETE "/api/computers/$CID")" '"ok":true'
check "gone from the list, its files kept" "$(c GET /api/computers | py 'print([x["name"] for x in d["computers"] if x["name"]=="e2e-pc"])'; vm "sudo cat '$CD/Documents/report.txt'")" "[]
from the NAS"
DID=$(u GET /api/me/devices | py 'print([x["id"] for x in d if x["name"]=="e2e-pc"][0])')
u DELETE "/api/me/devices/$DID" >/dev/null
vm "sudo rm -rf /srv/strata/main/Photos/Computers"
