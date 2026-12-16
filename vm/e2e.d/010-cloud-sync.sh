# Cloud sync (rclone, local WebDAV server) (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Cloud sync (rclone, local WebDAV server)"
DAVPASS=$(head -c 12 /dev/urandom | base64 | tr -d '/+=')
# Five tracked files after the first merge: deleting one is 20%, under the
# 25% bisync deletion guard (one of two would be refused, by design).
vm "sudo mkdir -p /tmp/davroot/bi && echo cloud | sudo tee /tmp/davroot/bi/from-cloud.txt >/dev/null && sudo systemd-run --unit=e2e-dav rclone serve webdav /tmp/davroot --addr 127.0.0.1:8088 --user dav --pass '$DAVPASS' --dir-cache-time 1s >/dev/null 2>&1; sudo mkdir -p /srv/strata/main/Photos/bi && echo nas | sudo tee /srv/strata/main/Photos/bi/from-nas.txt >/dev/null && for i in 1 2 3; do echo keep | sudo tee /srv/strata/main/Photos/bi/keep\$i.txt >/dev/null; done"
check "rclone installed with the package" "$(c GET /api/cloudsync | py 'print(d["installed"])')" "True"
DAV='"provider":"webdav","params":{"url":"http://127.0.0.1:8088","vendor":"owncloud","user":"dav"}'
check "connection test" "$(c POST /api/cloudsync/test -d "{\"name\":\"t\",$DAV,\"secrets\":{\"pass\":\"$DAVPASS\"},\"localPath\":\"/srv/strata/main/Photos\",\"remotePath\":\"up\",\"direction\":\"upload\"}")" "Connection successful"
check "wrong password rejected" "$(c POST /api/cloudsync/test -d "{\"name\":\"t\",$DAV,\"secrets\":{\"pass\":\"wrong\"},\"localPath\":\"/srv/strata/main/Photos\",\"remotePath\":\"up\",\"direction\":\"upload\"}")" "error"
check "local folder confined" "$(c POST /api/cloudsync -d "{\"name\":\"t\",$DAV,\"secrets\":{\"pass\":\"x\"},\"localPath\":\"/etc\",\"remotePath\":\"up\",\"direction\":\"upload\"}")" "inside a volume"
UP=$(c POST /api/cloudsync -d "{\"name\":\"up\",$DAV,\"secrets\":{\"pass\":\"$DAVPASS\"},\"localPath\":\"/srv/strata/main/Photos/album\",\"remotePath\":\"up\",\"direction\":\"upload\",\"mirror\":true,\"cron\":\"0 */6 * * *\",\"enabled\":true}" | py 'print(d["id"])')
check "secrets never sent back" "$(c GET /api/cloudsync | py 'print([t["secrets"] for t in d["tasks"]])')" "'pass': '********'"
check "upload sync" "$(job "$(c POST /api/cloudsync/$UP/run)")" "success"
check "files in the cloud" "$(vm "sudo find /tmp/davroot/up -type f")" "photo.txt"
BI=$(c POST /api/cloudsync -d "{\"name\":\"bi\",$DAV,\"secrets\":{\"pass\":\"$DAVPASS\"},\"localPath\":\"/srv/strata/main/Photos/bi\",\"remotePath\":\"bi\",\"direction\":\"bisync\",\"cron\":\"\",\"enabled\":true}" | py 'print(d["id"])')
check "two-way sync: first merge" "$(job "$(c POST /api/cloudsync/$BI/run)")" "success"
check "both sides merged" "$(vm "sudo ls /srv/strata/main/Photos/bi /tmp/davroot/bi | sort -u | tr '\n' ' '")" "from-cloud.txt from-nas.txt keep1.txt keep2.txt keep3.txt"
vm "sudo rm /srv/strata/main/Photos/bi/from-nas.txt; echo new | sudo tee /tmp/davroot/bi/new-cloud.txt >/dev/null"
sleep 2
check "two-way sync: changes" "$(job "$(c POST /api/cloudsync/$BI/run)")" "success"
check "deletion propagated to the cloud" "$(vm "sudo ls /tmp/davroot/bi | tr '\n' ' '")" "from-cloud.txt keep1.txt keep2.txt keep3.txt new-cloud.txt "
check "new cloud file on the NAS, share ACL inherited" "$(vm "sudo getfacl -p /srv/strata/main/Photos/bi/new-cloud.txt | grep famille")" "group:famille:rw"
c DELETE /api/cloudsync/$UP >/dev/null; c DELETE /api/cloudsync/$BI >/dev/null
check "tasks deleted, files kept" "$(c GET /api/cloudsync | py 'print(len(d["tasks"]))') $(vm "sudo ls /srv/strata/main/Photos/bi | wc -l")" "0 5"
vm "sudo systemctl stop e2e-dav"
