# Cloud tiering (0.21) (sourced by vm/e2e-test.sh or vm/e2e-section.sh):
# a fake S3 service on the host (vm/test-s3.py, reached at 10.0.2.2), a rule
# on the ext4 volume, placeholders, transparent recall (shell, web), refusal
# of bulk readers, the bucket unreachable, restart and reload of the
# service, bring everything back. Uses the share Media of 002-zfs (the
# dataset's access times are switched on).
section "Cloud tiering"
T=/srv/strata/main/Photos/tier-e2e
mkdir -p "$TMP/s3"
python3 -I vm/test-s3.py "$TMP/s3" --port 8730 --bucket tier > "$TMP/s3.out" 2>&1 &
S3_PID=$!
for _ in $(seq 1 20); do grep -q ready "$TMP/s3.out" 2>/dev/null && break; sleep 0.5; done
# Files: cold ones (changed 400 days ago, 3 MB with a readable marker), a
# recent one, a small one.
vm "sudo mkdir -p $T/sub && for f in a b c d e; do yes STRATA-PLAINTEXT-MARKER-\$f | head -c 3000000 | sudo tee $T/sub/\$f.bin >/dev/null; sudo touch -d '400 days ago' $T/sub/\$f.bin; done; sudo head -c 3000000 /dev/urandom | sudo tee $T/new.bin >/dev/null; echo tiny | sudo tee $T/small.txt >/dev/null; sudo touch -d '400 days ago' $T/small.txt; sudo chown -R $USER_NAME $T"
SUM_A=$(vm "sudo md5sum $T/sub/a.bin" | cut -d' ' -f1)
SUM_B=$(vm "sudo md5sum $T/sub/b.bin" | cut -d' ' -f1)
tier() { c GET /api/tiering; }
waitjob() { for _ in $(seq 1 120); do [ "$(tier | py 'print(d["status"].get("job") is None)')" = True ] && return; sleep 1; done; }

check "not set up" "$(tier | py 'print(d["configured"], d["config"]["rules"])')" "False []"
check "a folder needs the storage first" "$(c POST /api/tiering/rules -d "{\"folder\":\"$T\",\"days\":30}")" "choose the cloud storage first"
check "unknown bucket refused" "$(c PUT /api/tiering/target -d '{"endpoint":"http://10.0.2.2:8730","bucket":"nope","accessKey":"e2e","secretKey":"e2e-secret"}')" "does not exist"
check "public http refused" "$(c PUT /api/tiering/target -d '{"endpoint":"http://s3.example.com","bucket":"tier","accessKey":"e2e","secretKey":"e2e-secret"}')" "private"
check "storage tested and saved" "$(c PUT /api/tiering/target -d '{"endpoint":"http://10.0.2.2:8730","bucket":"tier","prefix":"nas","accessKey":"e2e","secretKey":"e2e-secret"}' | py 'print(d["configured"], d["config"]["target"]["secretKey"])')" "True ********"
check "service running, configuration root-only" "$(vm "systemctl is-active strata-tierd; sudo stat -c '%a %U' /var/lib/strata/tiering/tierd.json")" "active
600 root"
check "the test object was deleted" "$(find "$TMP/s3/tier" -type f | wc -l)" "0"
check "a folder outside the volumes refused" "$(c POST /api/tiering/rules -d '{"folder":"/etc","days":30}')" "inside a volume"
RULE=$(c POST /api/tiering/rules -d "{\"folder\":\"$T\",\"days\":30,\"minSize\":1048576}" | py 'print([r["id"] for r in d["config"]["rules"] if r["folder"]=="'"$T"'"][0])')
check "rule on ext4 (noatime): last change counts" "$(tier | py 'print([r["basis"] for r in d["config"]["rules"]])')" "['changed']"
check "a folder inside a rule refused" "$(c POST /api/tiering/rules -d "{\"folder\":\"$T/sub\",\"days\":30}")" "already in a cloud tiering rule"
check "rule on ZFS: access times switched on" "$(c POST /api/tiering/rules -d '{"folder":"/srv/strata/tank/media","days":30}' | py 'print(sorted(r["basis"] for r in d["config"]["rules"]), end=" ")'; vm "sudo zfs get -H -o value atime,relatime tank/media | tr '\n' ' '")" "['changed', 'opened'] on on"
ZRULE=$(tier | py 'print([r["id"] for r in d["config"]["rules"] if r["folder"]=="/srv/strata/tank/media"][0])')
c DELETE "/api/tiering/rules/$ZRULE" >/dev/null

# A pass: the cold big files move, the rest stays.
c POST "/api/tiering/rules/$RULE/run" >/dev/null; waitjob
check "five cold files moved" "$(tier | py 'print(d["status"]["totals"]["'"$RULE"'"]["files"])')" "5"
check "space freed reported" "$(tier | py 'print(d["status"]["totals"]["'"$RULE"'"]["freed"] > 10000000)')" "True"
check "placeholders keep size, date and owner, blocks freed" "$(vm "sudo stat -c '%s %U %Y %b' $T/sub/c.bin" | awk -v old="$(( $(date +%s) - 399*86400 ))" '{print $1, $2, ($3 < old), ($4 < 64)}')" "3000000 $USER_NAME 1 1"
check "recent and small files stay" "$(vm "sudo stat -c '%b' $T/new.bin $T/small.txt | tr '\n' ' '" | awk '{print ($1 > 5000), ($2 > 0)}')" "1 1"
check "files listing marks them" "$(c GET "/api/files?path=$T/sub" | py 'print(sorted(e["name"] for e in d["entries"] if e.get("offline")))')" "['a.bin', 'b.bin', 'c.bin', 'd.bin', 'e.bin']"
check "encrypted in the bucket (no plain text, no names)" "$(find "$TMP/s3/tier/nas" -type f | wc -l) $(grep -rl STRATA-PLAINTEXT-MARKER "$TMP/s3" | wc -l) $(find "$TMP/s3" -name '*.bin' | wc -l)" "5 0 0"

# Transparent recall: a program opening it, the web download.
check "opened by a user: brought back" "$(vm "sudo -u $USER_NAME md5sum $T/sub/a.bin" | cut -d' ' -f1)" "$SUM_A"
check "now a normal file again" "$(vm "sudo stat -c '%b' $T/sub/a.bin" | awk '{print ($1 > 5000)}') $(c GET "/api/files?path=$T/sub" | py 'print([e["name"] for e in d["entries"] if e.get("offline")].count("a.bin"))')" "1 0"
check "web download brings it back" "$(c GET "/api/files/download?path=$T/sub/b.bin" | md5sum | cut -d' ' -f1)" "$SUM_B"
# Bulk readers are refused, the file is not brought back.
check "rsync refused on a placeholder" "$(vm "sudo rsync -a $T/sub/c.bin /tmp/tier-rsync.bin 2>&1; sudo stat -c '%b' $T/sub/c.bin")" "Operation not permitted"
check "…and the file stays in the cloud" "$(vm "sudo stat -c '%b' $T/sub/c.bin" | awk '{print ($1 < 64)}')" "1"

# The bucket unreachable: a clear refusal, nothing lost; back when it is.
kill "$S3_PID" 2>/dev/null; wait "$S3_PID" 2>/dev/null
check "unreachable: the open is refused, never zeros" "$(vm "sudo md5sum $T/sub/c.bin 2>&1")" "Operation not permitted"
check "…the placeholder is intact" "$(vm "sudo stat -c '%s %b' $T/sub/c.bin" | awk '{print $1, ($2 < 64)}')" "3000000 1"
check "…and the event is reported" "$(tier | py 'print([e["kind"] for e in d["status"]["events"]])')" "recall-failed"
python3 -I vm/test-s3.py "$TMP/s3" --port 8730 --bucket tier > "$TMP/s3.out" 2>&1 &
S3_PID=$!
for _ in $(seq 1 20); do grep -q ready "$TMP/s3.out" 2>/dev/null && break; sleep 0.5; done
check "reachable again: it opens" "$(vm "sudo head -c 25 $T/sub/c.bin")" "STRATA-PLAINTEXT-MARKER-c"

# The protection survives a restart (marks from the index) and a reload
# (the new binary keeps the fanotify group).
vm "sudo systemctl restart strata-tierd"
check "after a restart: still brought back" "$(vm "sudo head -c 25 $T/sub/d.bin")" "STRATA-PLAINTEXT-MARKER-d"
vm "sudo systemctl reload strata-tierd"; sleep 2
check "after a reload: same process, still protected" "$(vm "systemctl is-active strata-tierd; sudo head -c 25 $T/sub/e.bin")" "STRATA-PLAINTEXT-MARKER-e"

# A rule with files in the cloud cannot go; bring everything back.
vm "sudo touch -d '400 days ago' $T/sub/a.bin"
c POST "/api/tiering/rules/$RULE/run" >/dev/null; waitjob
check "moved again" "$(tier | py 'print(d["status"]["totals"]["'"$RULE"'"]["files"])')" "1"

# ---- Harder: SMB, NFS, the service stopped, killed or upgraded, backups ----
hsum() { yes "STRATA-HARD-$1" | head -c 2000000 | md5sum | cut -d' ' -f1; }
H=$T/hard
vm "sudo mkdir -p $H && for f in 1 2 3 4 5 6 7; do yes STRATA-HARD-\$f | head -c 2000000 | sudo tee $H/h\$f.bin >/dev/null; sudo touch -d '400 days ago' $H/h\$f.bin; done; sudo chown -R $USER_NAME $H"
c POST "/api/tiering/rules/$RULE/run" >/dev/null; waitjob
check "seven more placeholders" "$(vm "sudo sh -c 'stat -c %b $H/h*.bin'" | awk '$1 < 64' | wc -l)" "7"
check "SMB: brought back for the client" "$(vm "smbclient //localhost/Photos -U $USER_NAME%$USER_PASS -c 'get tier-e2e/hard/h1.bin /tmp/tier-h1.bin' >/dev/null 2>&1; md5sum /tmp/tier-h1.bin; rm -f /tmp/tier-h1.bin" | cut -d' ' -f1)" "$(hsum 1)"
check "NFS: brought back for the client" "$(vm "sudo mkdir -p /mnt/e2e-nfs && sudo mount -t nfs \$(hostname -I | awk '{print \$1}'):/srv/strata/main/Photos /mnt/e2e-nfs && sudo -u $USER_NAME md5sum /mnt/e2e-nfs/tier-e2e/hard/h2.bin; sudo umount /mnt/e2e-nfs" | cut -d' ' -f1)" "$(hsum 2)"
# Service stopped: systemd keeps the protection, an open waits (never zeros).
check "service stopped: an open waits, no zeros" "$(vm "sudo systemctl stop strata-tierd; sudo timeout 5 head -c 13 $H/h3.bin | od -An -c | head -1; echo rc=\${PIPESTATUS[0]}")" "rc=124"
check "…the placeholder is untouched" "$(vm "sudo stat -c '%b' $H/h3.bin" | awk '{print ($1 < 64)}')" "1"
check "…and the main daemon starts it again" "$(for _ in $(seq 1 50); do st=$(vm "systemctl is-active strata-tierd"); [ "$st" = active ] && break; sleep 5; done; echo "$st")" "active"
check "…then it opens" "$(vm "sudo head -c 13 $H/h3.bin")" "STRATA-HARD-3"
# Killed: restarted by systemd with the group it kept; the open waits.
check "service killed: the open waits for the restart" "$(vm "sudo systemctl kill -s KILL strata-tierd; sleep 0.3; sudo timeout 30 head -c 13 $H/h4.bin")" "STRATA-HARD-4"
# The package installed again (an upgrade): a reload, a read during it.
if vm "test -f /tmp/strataos.deb"; then
  PID1=$(vm "systemctl show -p MainPID --value strata-tierd")
  check "upgrade with placeholders: same protection, a read during it" "$(vm "(sudo -u $USER_NAME md5sum $H/h6.bin > /tmp/tier-h6.sum 2>&1 &) ; sudo DEBIAN_FRONTEND=noninteractive dpkg -i /tmp/strataos.deb >/dev/null 2>&1; sleep 3; systemctl is-active strata-tierd; systemctl show -p MainPID --value strata-tierd; sudo head -c 13 $H/h5.bin; echo; cat /tmp/tier-h6.sum" | tr '\n' ' ')" "active $PID1 STRATA-HARD-5 $(hsum 6)"
else
  echo "  (no /tmp/strataos.deb on the VM: the upgrade check is skipped)"
fi
# Backups leave the placeholders out and bring nothing back.
TB=/srv/strata/fast/e2e-tier-bk  # another volume (a copy on the same disks is refused)
BKT=$(c POST /api/backups -d "{\"name\":\"e2e tier copy\",\"kind\":\"rsync\",\"sources\":[\"$H\"],\"destType\":\"local\",\"destPath\":\"$TB\",\"cron\":\"\",\"enabled\":true}" | py 'print(d["id"])')
check "rsync backup with placeholders" "$(job "$(c POST "/api/backups/$BKT/run")")" "success"
check "…copies the files on the NAS, not the placeholder" "$(vm "sudo ls $TB/hard/ | tr '\n' ' '")" "h1.bin h2.bin h3.bin h4.bin h5.bin h6.bin "
check "…and h7 stays in the cloud" "$(vm "sudo stat -c '%b' $H/h7.bin" | awk '{print ($1 < 64)}')" "1"
RBT=$(c POST /api/backups -d "{\"name\":\"e2e tier restic\",\"kind\":\"restic\",\"sources\":[\"$H\"],\"destType\":\"local\",\"destPath\":\"$TB-restic\",\"password\":\"Restic-Tier-2026\",\"cron\":\"\",\"enabled\":true}" | py 'print(d["id"])')
check "restic backup with placeholders" "$(job "$(c POST "/api/backups/$RBT/run")")" "success"
check "…h7 still in the cloud, nothing refused" "$(vm "sudo stat -c '%b' $H/h7.bin" | awk '{print ($1 < 64)}') $(tier | py 'print(sum(1 for e in d["status"]["events"] if e["kind"]=="refused" and "/hard/" in e["path"]))')" "1 0"
c DELETE "/api/backups/$BKT" >/dev/null; c DELETE "/api/backups/$RBT" >/dev/null
vm "sudo rm -rf $TB $TB-restic"

check "rule with files kept" "$(c DELETE "/api/tiering/rules/$RULE")" "bring them back first"
c POST "/api/tiering/rules/$RULE/recall" >/dev/null; waitjob
check "brought everything back" "$(tier | py 'print(d["status"]["totals"].get("'"$RULE"'", {}).get("files", 0))') $(vm "sudo md5sum $T/sub/a.bin" | cut -d' ' -f1)" "0 $SUM_A"
check "cloud copies kept 30 days" "$(tier | py 'print(d["status"]["pendingDeletes"] >= 5)')" "True"
check "rule removed" "$(c DELETE "/api/tiering/rules/$RULE" | py 'print(d["config"]["rules"])')" "[]"
check "configuration backup carries the key as a secret" "$(c GET '/api/config/export' | py 'print("tiering" in d["config"], "e2e-secret" in json.dumps(d))')" "True False"
kill "$S3_PID" 2>/dev/null; wait "$S3_PID" 2>/dev/null; S3_PID=""
vm "sudo rm -rf $T /tmp/tier-rsync.bin"
