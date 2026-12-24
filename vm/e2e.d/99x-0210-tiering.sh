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
check "rule with files kept" "$(c DELETE "/api/tiering/rules/$RULE")" "bring them back first"
c POST "/api/tiering/rules/$RULE/recall" >/dev/null; waitjob
check "brought everything back" "$(tier | py 'print(d["status"]["totals"].get("'"$RULE"'", {}).get("files", 0))') $(vm "sudo md5sum $T/sub/a.bin" | cut -d' ' -f1)" "0 $SUM_A"
check "cloud copies kept 30 days" "$(tier | py 'print(d["status"]["pendingDeletes"] >= 5)')" "True"
check "rule removed" "$(c DELETE "/api/tiering/rules/$RULE" | py 'print(d["config"]["rules"])')" "[]"
check "configuration backup carries the key as a secret" "$(c GET '/api/config/export' | py 'print("tiering" in d["config"], "e2e-secret" in json.dumps(d))')" "True False"
kill "$S3_PID" 2>/dev/null; wait "$S3_PID" 2>/dev/null; S3_PID=""
vm "sudo rm -rf $T /tmp/tier-rsync.bin"
