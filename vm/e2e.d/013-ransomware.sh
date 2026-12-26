# Locked snapshots and ransomware protection (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Locked snapshots and ransomware protection"
FAST=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="fast"][0])')
LB=$(c POST /api/schedules -d "{\"name\":\"locked\",\"type\":\"snapshot\",\"targetKind\":\"btrfs\",\"target\":\"$FAST\",\"keepCount\":1,\"lockDays\":1,\"cron\":\"0 3 * * *\",\"enabled\":true}" | py 'print(d["id"])')
check "locked Btrfs snapshot" "$(job "$(c POST /api/schedules/$LB/run)")" "success"
LSNAP=$(c GET /api/storage/volumes/$FAST/btrfs | py 'print([s["path"] for s in d["subvolumes"] if s.get("lockedUntil")][0])')
check "API refuses to delete it" "$(c POST /api/storage/volumes/$FAST/btrfs/delete-subvolume -d "{\"path\":\"$LSNAP\"}")" "locked until"
check "even root cannot delete it" "$(vm "sudo btrfs subvolume delete /srv/strata/fast/$LSNAP 2>&1")" "Operation not permitted"
check "volume with locked snapshots cannot be deleted" "$(c DELETE /api/storage/volumes/$FAST)" "locked snapshots"
LZ=$(c POST /api/schedules -d '{"name":"lockedz","type":"snapshot","targetKind":"zfs","target":"tank/media","keepCount":1,"lockDays":1,"cron":"0 3 * * *","enabled":true}' | py 'print(d["id"])')
check "locked ZFS snapshot" "$(job "$(c POST /api/schedules/$LZ/run)")" "success"
ZSNAP=$(c GET /api/storage/zfs-snapshots | py 'print([s["name"] for s in d if s.get("lockedUntil")][0])')
check "ZFS refuses to destroy it" "$(vm "sudo zfs destroy $ZSNAP 2>&1")" "being held"
c DELETE /api/schedules/$LB >/dev/null; c DELETE /api/schedules/$LZ >/dev/null
check "ransomware protection on" "$(c PUT /api/ransomware -d '{"enabled":true,"threshold":20,"block":true}')" '"ok":true'
check "Samba audit enabled" "$(vm "grep -c full_audit /etc/samba/strata-shares.conf")" "1"
CMD=""; for i in $(seq 1 30); do CMD+="put /tmp/f.txt doc$i.txt; rename doc$i.txt doc$i.txt.locked; "; done
vm "echo x > /tmp/f.txt; smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'mkdir attack; cd attack; $CMD' >/dev/null 2>&1"
for _ in $(seq 1 15); do c GET /api/ransomware | grep -q "$USER_NAME" && break; sleep 1; done
check "mass encryption detected, account blocked" "$(c GET /api/ransomware | py 'print(d["blocked"])')" "$USER_NAME"
check "blocked account refused on the shares" "$(vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c ls 2>&1")" "ACCESS_DENIED"
check "ransomware alert" "$(c GET /api/system/events | py '[print(e["message"]) for e in d[:5]]')" "Ransomware suspected"
c POST /api/ransomware/unblock -d "{\"user\":\"$USER_NAME\"}" >/dev/null
for _ in $(seq 1 10); do vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c ls 2>&1" | grep -q attack && break; sleep 1; done
check "account unblocked" "$(vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c ls 2>&1")" "attack"
# SFTP and WebDAV (seen through fanotify and inside StrataOS).
c PUT /api/fileservices -d '{"webdav":true,"ftp":true,"ftpRequireTls":true,"sftp":true}' >/dev/null
Q=""; prev=doc.txt; for i in $(seq 1 25); do Q+=" -Q '-rename /main/Photos/sftpatk/$prev /main/Photos/sftpatk/f$i.locked'"; prev=f$i.locked; done
vm "echo x > /tmp/f.txt; curl -s -k --ftp-create-dirs -T /tmp/f.txt sftp://localhost/main/Photos/sftpatk/doc.txt -u '$USER_NAME:$USER_PASS' $Q >/dev/null 2>&1"
for _ in $(seq 1 15); do c GET /api/ransomware | grep -q "$USER_NAME" && break; sleep 1; done
check "mass renames over SFTP detected" "$(c GET /api/ransomware | py 'print(d["blocked"])')" "$USER_NAME"
check "blocked account refused over SFTP" "$(vm "curl -s -k -o /dev/null -w '%{exitcode}' sftp://localhost/main/Photos/ -u '$USER_NAME:$USER_PASS'")" "67"
c POST /api/ransomware/unblock -d "{\"user\":\"$USER_NAME\"}" >/dev/null
check "SFTP back after unblocking" "$(vm "curl -s -k -o /dev/null -w '%{exitcode}' sftp://localhost/main/Photos/ -u '$USER_NAME:$USER_PASS'")" "0"
echo x > "$TMP/w.txt"; for i in $(seq 1 25); do curl -s -u "$USER_NAME:$USER_PASS" -T "$TMP/w.txt" $B/dav/Photos/w$i.txt >/dev/null; curl -s -u "$USER_NAME:$USER_PASS" -X MOVE -H "Destination: /dav/Photos/w$i.txt.crypt" $B/dav/Photos/w$i.txt >/dev/null; done
for _ in $(seq 1 10); do c GET /api/ransomware | grep -q "$USER_NAME" && break; sleep 1; done
check "mass renames over WebDAV detected" "$(c GET /api/ransomware | py 'print(d["blocked"])')" "$USER_NAME"
check "blocked account refused over WebDAV" "$(curl -s -o /dev/null -w '%{http_code}' -X PROPFIND -u "$USER_NAME:$USER_PASS" $B/dav/Photos/)" "403"
c POST /api/ransomware/unblock -d "{\"user\":\"$USER_NAME\"}" >/dev/null
# Globs expand as root: the share root is closed to the ssh account.
vm "sudo sh -c 'rm -rf /srv/strata/main/Photos/sftpatk /srv/strata/main/Photos/w*.crypt'"
c PUT /api/fileservices -d '{"webdav":false,"ftp":false,"ftpRequireTls":true,"sftp":false}' >/dev/null
# Trap files and NFS.
c PUT /api/ransomware -d '{"enabled":true,"threshold":20,"block":true,"traps":true}' >/dev/null
for _ in $(seq 1 30); do vm "sudo test -f '/srv/strata/main/Photos/!0000 - DO NOT MODIFY (StrataOS).docx'" && break; sleep 1; done
check "trap files placed" "$(vm "sudo ls /srv/strata/main/Photos | grep -c 'DO NOT MODIFY'")" "2"
sleep 2
vm "echo chiffre > /tmp/t.txt; smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'put /tmp/t.txt \"!0000 - DO NOT MODIFY (StrataOS).docx\"' >/dev/null 2>&1"
for _ in $(seq 1 15); do c GET /api/ransomware | grep -q '"frozen":\["Photos"' && break; sleep 1; done
check "touching a trap freezes the share" "$(c GET /api/ransomware | py 'print(d["frozen"])')" "Photos"
check "account behind the trap blocked" "$(c GET /api/ransomware | py 'print(d["blocked"])')" "$USER_NAME"
c POST /api/ransomware/unblock -d "{\"user\":\"$USER_NAME\"}" >/dev/null
check "frozen share read-only over SMB" "$(vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'put /tmp/t.txt x.txt' 2>&1")" "ACCESS_DENIED"
check "frozen share read-only over NFS" "$(vm "sudo exportfs -v | grep -A1 /srv/strata/main/Photos | grep -o ',ro,'")" ",ro,"
check "share released" "$(c POST /api/ransomware/unfreeze -d '{"share":"Photos"}')" '"ok":true'
for _ in $(seq 1 30); do vm "sudo grep -q 'StrataOS trap file' '/srv/strata/main/Photos/!0000 - DO NOT MODIFY (StrataOS).docx'" && break; sleep 1; done
check "trap put back, modified one kept aside" "$(vm "sudo ls /srv/strata/main/Photos | grep -c 'DO NOT MODIFY'")" "3"
# Samba applies the release on its reload: a few seconds of grace.
for _ in $(seq 1 10); do
  WB=$(vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'put /tmp/t.txt x.txt' 2>&1")
  case "$WB" in *"putting file"*) break ;; esac
  sleep 1
done
check "writes back after release" "$WB" "putting file"
# The release must not freeze the share or block anyone again (a late event of
# the watcher armed before the freeze used to do both).
sleep 2
check "release freezes and blocks nobody" "$(c GET /api/ransomware | py 'print("blocked=%s frozen=%s" % (d["blocked"], d["frozen"]))')" "blocked=[] frozen=[]"
# NFS squashes root: the "attack" runs as a regular user of the client.
vm "sudo mkdir -p /mnt/nfs && sudo mount -t nfs -o vers=4 10.0.2.15:/srv/strata/main/Photos /mnt/nfs && sudo -u $USER_NAME sh -c 'mkdir -p /mnt/nfs/nfsatk && for i in \$(seq 1 30); do echo x > /mnt/nfs/nfsatk/f\$i.txt; mv /mnt/nfs/nfsatk/f\$i.txt /mnt/nfs/nfsatk/f\$i.txt.locked; done'; sudo umount -l /mnt/nfs"
for _ in $(seq 1 15); do c GET /api/ransomware | grep -q '"nfsPaused":true' && break; sleep 1; done
check "mass renames over NFS suspend NFS" "$(c GET /api/ransomware | py 'print(d.get("nfsPaused"))') $(vm "sudo exportfs -v | grep -c /srv/strata")" "True 0"
check "NFS resumed" "$(c POST /api/ransomware/nfs-resume; vm "sudo exportfs -v | grep -c /srv/strata/main/Photos")" "1"
c PUT /api/ransomware -d '{"enabled":true,"threshold":20,"block":true,"traps":false}' >/dev/null
for _ in $(seq 1 30); do [ "$(vm "sudo ls /srv/strata/main/Photos | grep -c 'DO NOT MODIFY (StrataOS).docx$'")" = 0 ] && break; sleep 1; done
check "traps removed when turned off" "$(vm "sudo ls /srv/strata/main/Photos | grep -c 'DO NOT MODIFY (StrataOS).docx$'")" "0"
vm "sudo sh -c 'rm -rf /srv/strata/main/Photos/nfsatk /srv/strata/main/Photos/x.txt /srv/strata/main/Photos/*modifie-*'"
c PUT /api/ransomware -d '{"enabled":false,"threshold":150,"block":true}' >/dev/null
# Never leave the test account blocked for the next sections.
c POST /api/ransomware/unblock -d "{\"user\":\"$USER_NAME\"}" >/dev/null
vm "sudo rm -rf /srv/strata/main/Photos/attack"
