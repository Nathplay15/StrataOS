# shellcheck shell=bash
# SAS/SCSI disks and their self-tests (0.25). The VM's disk 9 is a QEMU
# scsi-hd (virtio-scsi, serial STRATA-SSD-1), a SCSI disk like a SAS one:
# it must not be seen asleep (hdparm -C, ATA only, used to call it
# "standby"), and a test on it must end with a clear result within a few
# minutes instead of "aborted: The disk gave no result" after five. QEMU
# keeps no SCSI self-test log, so the expected result is "unsupported"
# with that reason (a real SAS disk gives passed or failed; unit tests read
# real smartctl output of SAS disks). Moving Docker's data back to the
# system disk is checked at the end of 99x-0240-docker-move.sh.
section "SAS/SCSI disks: self-test results (0.25)"

SCSI=$(c GET /api/storage/test-plans | py 'print(([x["device"] + " " + x["key"] + " " + x["id"] for x in d["disks"] if x.get("serial") == "STRATA-SSD-1"] or [""])[0])')
if [ -z "$SCSI" ]; then
  ok "no SCSI disk on this VM (not tried)"
else
  read -r SDEV SKEY SID <<<"$SCSI"
  check "the SCSI disk is a SCSI disk in the VM" "$(vm "readlink /sys/block/$(basename "$SDEV")")" "virtio"
  check "the SCSI disk is not seen asleep" "$(c GET /api/storage/test-plans | py "print([x.get('standby', False) for x in d['disks'] if x['device'] == '$SDEV'])")" "[False]"
  check "smartctl sees it as SCSI" "$(vm "sudo smartctl -j -i $SDEV" | py 'print(d["device"]["protocol"])')" "SCSI"
  R=$(c POST /api/storage/disks/smart-test -d "{\"device\":\"$SDEV\",\"type\":\"short\"}")
  RID=$(echo "$R" | py 'print(d.get("id", ""))' 2>/dev/null)
  if [ -z "$RID" ]; then
    # The disk refused the test at once: recorded as unsupported, said plainly.
    check "test refused with a reason" "$R" "error"
  else
    check "test started and recorded" "$(echo "$R" | py 'print(d["status"], d["disk"])')" "running $SKEY"
    # The results loop runs every 2 minutes.
    ST=""
    for _ in $(seq 1 54); do
      ST=$(c GET "/api/storage/disks/smart-results?disk=$SKEY" | py "print([(r['status'], r.get('message', '')) for r in d if r['id'] == '$RID'][0])")
      case "$ST" in *running*) sleep 5 ;; *) break ;; esac
    done
    check "the test ends with a result within 4.5 minutes" "$(case "$ST" in *passed*|*failed*|*unsupported*) echo yes ;; *) echo "no: $ST" ;; esac)" "yes"
    check "not 'the disk gave no result'" "$(case "$ST" in *"gave no result"*) echo "no: $ST" ;; *) echo yes ;; esac)" "yes"
    case "$ST" in *unsupported*) check "the reason is said" "$ST" "keeps no self-test log" ;; esac
  fi
  # A scheduled quick test does not leave it "asleep": it really runs.
  PLAN=$(c POST /api/schedules -d "{\"name\":\"e2e SCSI quick test\",\"type\":\"smart\",\"smartTest\":\"short\",\"targetKind\":\"disks\",\"target\":\"$SID\",\"cron\":\"0 4 1 1 *\",\"enabled\":false}")
  PID=$(echo "$PLAN" | py 'print(d["id"])')
  job "$(c POST "/api/schedules/$PID/run")" >/dev/null
  check "a scheduled quick test is not skipped as asleep" "$(c GET "/api/storage/disks/smart-results?disk=$SKEY" | py "print([r['status'] for r in d if r.get('plan') == '$PID'][:1])")" "['"
  check "  … its status is not skipped" "$(c GET "/api/storage/disks/smart-results?disk=$SKEY" | py "print([r['status'] != 'skipped' for r in d if r.get('plan') == '$PID'][:1])")" "[True]"
  c DELETE "/api/schedules/$PID" >/dev/null
fi
