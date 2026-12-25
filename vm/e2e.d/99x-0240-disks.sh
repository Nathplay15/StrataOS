# Disk test plans and eject of external disks (0.24). The test plans are the
# scheduled SMART tasks (one scheduler: what the plans page saves is what the
# scheduler runs). The eject uses a blank USB disk plugged into the VM
# (vm.sh usb-plug), made a backup volume with a shared folder on it.
section "0.24 disks: test plans, test now, eject"

# ---- Test plans ----
check "plain users cannot see the test plans" "$(u GET /api/storage/test-plans)" "administrator"
check "plain users cannot read the results" "$(u GET /api/storage/disks/smart-results)" "administrator"
INFO=$(c GET /api/storage/test-plans)
check "disks a plan can test listed, quick-test skip window" "$(echo "$INFO" | py 'print(len(d["disks"]) > 0, d["skipDays"], type(d["spindownMin"]).__name__)')" "True 30 int"
# Every SMART task of the scheduler (those of the recommended maintenance
# plan included) is a test plan.
check "the scheduler's SMART tasks are the test plans" "$(echo "$INFO" | py 'print(sorted(p["id"] for p in d["plans"]))')" "$(c GET /api/schedules | py 'print(sorted(x["id"] for x in d if x["type"] == "smart"))')"
D1=$(echo "$INFO" | py 'print(next((x["id"] for x in d["disks"] if not x.get("external") and x["device"] != "/dev/vda"), ""))')
DEV1=$(echo "$INFO" | py "print(next((x['device'] for x in d['disks'] if x['id'] == '$D1'), ''))")
check "a data disk to test" "${DEV1:-none}" "/dev/"
PLAN=$(c POST /api/schedules -d "{\"name\":\"e2e quick test\",\"type\":\"smart\",\"smartTest\":\"short\",\"targetKind\":\"disks\",\"target\":\"$D1\",\"cron\":\"0 4 * * 1,4\",\"enabled\":true}")
PID=$(echo "$PLAN" | py 'print(d.get("id", ""))')
check "test plan created" "$([ -n "$PID" ] && echo created || echo "$PLAN")" "created"
[ -n "$PID" ] || PID=none
check "listed on the test plans page" "$(c GET /api/storage/test-plans | py "print([(p['smartTest'], p['cron'], p['target']) for p in d['plans'] if p['id'] == '$PID'])")" "('short', '0 4 * * 1,4', '$D1')"
check "it is the scheduler's task (one scheduler)" "$(c GET /api/schedules | py "print([(x['type'], x['targetKind']) for x in d if x['id'] == '$PID'], bool([x for x in d if x['id'] == '$PID' and x.get('nextRun')]))")" "[('smart', 'disks')] True"
check "plan edited: extended test, other days and time" "$(c PUT "/api/schedules/$PID" -d "{\"name\":\"e2e extended test\",\"type\":\"smart\",\"smartTest\":\"long\",\"targetKind\":\"disks\",\"target\":\"$D1\",\"cron\":\"30 2 * * 0,3\",\"enabled\":true}" >/dev/null; c GET /api/storage/test-plans | py "print([(p['name'], p['smartTest'], p['cron']) for p in d['plans'] if p['id'] == '$PID'])")" "('e2e extended test', 'long', '30 2 * * 0,3')"
check "a disk named outside /dev refused" "$(c POST /api/schedules -d '{"name":"bad","type":"smart","smartTest":"short","target":"sda","cron":"0 4 * * 0","enabled":true}')" "invalid disk"
check "plain users cannot change a plan" "$(u PUT "/api/schedules/$PID" -d '{"name":"x","type":"smart","smartTest":"short","target":"all","cron":"0 4 * * 0","enabled":false}')" "administrator"
# Run the plan now: each disk gets a result (virtual disks may refuse SMART
# tests: the result then says "unsupported" and the run fails, both recorded).
job "$(c POST "/api/schedules/$PID/run")" >/dev/null
check "the plan run recorded a result for its disk" "$(c GET /api/storage/disks/smart-results | py "print([(r['planName'], r['kind'], r['device']) for r in d if r.get('plan') == '$PID'][:1])")" "('e2e extended test', 'long', '$DEV1')"
check "and in the scheduler history" "$(c GET /api/schedules | py "print([len(x['history']) for x in d if x['id'] == '$PID'])")" "[1]"
check "the result has a known status" "$(c GET /api/storage/disks/smart-results | py "print([r['status'] in ('running', 'passed', 'failed', 'unsupported') for r in d if r.get('plan') == '$PID'][:1])")" "[True]"
# Test now on a disk row.
c POST /api/storage/disks/smart-test -d "{\"device\":\"$DEV1\",\"type\":\"short\"}" >/dev/null
check "test now recorded a result (no plan)" "$(c GET /api/storage/disks/smart-results | py "print([(r['kind'], r.get('plan', '')) for r in d if r['device'] == '$DEV1'][:1])")" "('short', '')"
check "test now: unknown test type refused" "$(c POST /api/storage/disks/smart-test -d "{\"device\":\"$DEV1\",\"type\":\"conveyance\"}")" "short or long"
check "plain users cannot start a test" "$(u POST /api/storage/disks/smart-test -d "{\"device\":\"$DEV1\",\"type\":\"short\"}")" "administrator"
c DELETE "/api/schedules/$PID" >/dev/null
check "plan deleted, its results kept" "$(c GET /api/storage/test-plans | py "print([p for p in d['plans'] if p['id'] == '$PID'])") $(c GET /api/storage/disks/smart-results | py "print(any(r.get('plan') == '$PID' for r in d))")" "[] True"

# ---- Eject ----
check "plain users cannot eject" "$(u POST /api/storage/eject -d '{"device":"/dev/vda"}')" "administrator"
check "an internal disk cannot be ejected" "$(c GET '/api/storage/eject?device=/dev/vda')" "Only USB disks and memory cards"
check "no disk given" "$(c POST /api/storage/eject -d '{}')" "no disk given"
./vm/vm.sh usb-plug >/dev/null
UD=""
for _ in $(seq 1 20); do
  UD=$(c GET /api/backups/sources | py "print(([u['device'] for u in d.get('usb') or [] if u.get('blank')] or [''])[0])")
  [ -n "$UD" ] && break; sleep 2
done
check "blank USB disk found" "${UD:-none}" "/dev/"
check "USB disk prepared as a backup volume" "$(job "$(c POST /api/storage/volumes -d "{\"name\":\"e2eeject\",\"fsType\":\"ext4\",\"devices\":[\"$UD\"]}")")" "success"
UDISK=$(c GET /api/storage/disks | py "print(next((x['path'] for x in d if x['path'] == '$UD' or any(p['path'] == '$UD' for p in x.get('children') or [])), ''))")
check "listed as an external (USB) disk" "$(c GET /api/storage/disks | py "print([x.get('transport') for x in d if x['path'] == '$UDISK'])")" "['usb']"
check "nothing uses it yet, Files opens its volume" "$(c GET "/api/storage/eject?device=$UDISK" | py 'print(d["uses"], d.get("blocked", ""), d["files"], d["volumes"])')" "[]  /srv/strata/e2eeject ['e2eeject']"
c POST /api/shares -d '{"name":"E2eUsb","path":"/srv/strata/e2eeject/E2eUsb","smb":true,"browseable":true}' >/dev/null
check "its shared folder is published" "$(vm "sudo grep -c '^\[E2eUsb\]' /etc/samba/strata-shares.conf")" "1"
check "the eject names the shared folder it stops" "$(c GET "/api/storage/eject?device=$UDISK" | py 'print(d["uses"])')" "[{'kind': 'share', 'name': 'E2eUsb'}]"
check "and asks before stopping it" "$(c POST /api/storage/eject -d "{\"device\":\"$UDISK\"}")" "Confirm to go on"
check "the same disk found from the top bar (mount point)" "$(c GET '/api/storage/eject?mount=/srv/strata/e2eeject' | py 'print(d["device"])')" "$UDISK"

# A backup writing to the disk: the eject is refused with the reason.
vm "sudo mkdir -p /srv/strata/main/e2e-eject-src && sudo head -c 41943040 /dev/urandom | sudo tee /srv/strata/main/e2e-eject-src/big.bin >/dev/null"
BT=$(c POST /api/backups -d '{"name":"e2e eject backup","kind":"rsync","sources":["/srv/strata/main/e2e-eject-src"],"destType":"local","destPath":"/srv/strata/e2eeject/bk","bwLimit":"1M","cron":"","enabled":true}' | py 'print(d.get("id",""))')
BJ=$(c POST "/api/backups/$BT/run")
sleep 2
check "the plan says a backup runs on it" "$(c GET "/api/storage/eject?device=$UDISK" | py 'print(d.get("blocked", ""))')" "e2e eject backup"
check "eject refused while the backup runs" "$(c POST /api/storage/eject -d "{\"device\":\"$UDISK\",\"confirm\":true}")" "is running on this disk"
check "the disk is still mounted" "$(vm "mountpoint -q /srv/strata/e2eeject && echo mounted")" "mounted"
c POST "/api/jobs/$(echo "$BJ" | py 'print(d["id"])')/cancel" >/dev/null
job "$BJ" >/dev/null
c DELETE "/api/backups/$BT" >/dev/null
vm "sudo rm -rf /srv/strata/main/e2e-eject-src"

# Eject: the share is closed, every partition unmounted, the disk turned off.
ER=$(c POST /api/storage/eject -d "{\"device\":\"$UDISK\",\"confirm\":true}")
check "ejected: you can unplug it" "$(echo "$ER" | py 'print(d.get("message"), d.get("stopped"))')" "You can unplug it [{'kind': 'share', 'name': 'E2eUsb'}]"
check "its file system is unmounted" "$(vm "mountpoint -q /srv/strata/e2eeject && echo mounted || echo unmounted")" "unmounted"
check "its shared folder is no longer published" "$(vm "sudo grep -c '^\[E2eUsb\]' /etc/samba/strata-shares.conf")" "0"
GONE=""
for _ in $(seq 1 10); do
  GONE=$(c GET /api/storage/disks | py "print('$UDISK' not in [x['path'] for x in d])")
  [ "$GONE" = True ] && break; sleep 1
done
check "the disk is gone from the list (turned off)" "$GONE" "True"
check "the volume stays known, unmounted (top bar leaves it out)" "$(c GET /api/system/overview | py 'print([(v["usb"], v["health"]) for v in d["volumes"] if v["name"] == "e2eeject"])')" "[(True, 'unmounted')]"
check "the shared folder stays configured" "$(c GET /api/shares | py 'print([s["name"] for s in d if s["name"] == "E2eUsb"])')" "['E2eUsb']"
check "written in the log" "$(c GET '/api/system/events?limit=50' | py 'print([x["message"] for x in d if x["message"].startswith("External disk")][:1])')" "ejected"

# Clean up: forget the share and the volume, unplug the disk from the VM.
c DELETE /api/shares/E2eUsb >/dev/null
EV=$(c GET /api/storage/volumes | py 'print(([v["id"] for v in d if v["name"] == "e2eeject"] or [""])[0])')
[ -n "$EV" ] && c DELETE "/api/storage/volumes/$EV" >/dev/null
./vm/vm.sh usb-unplug >/dev/null
check "test volume forgotten" "$(c GET /api/storage/volumes | py 'print([v["name"] for v in d if v["name"] == "e2eeject"])')" "[]"
