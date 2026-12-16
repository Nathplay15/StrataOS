# Backups (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Backups"
vm "sudo mkdir -p $P/2026 && echo souvenir | sudo tee $P/2026/plage.txt >/dev/null"
check "backup source file" "$(vm "sudo cat $P/2026/plage.txt 2>&1")" "souvenir"
BK=$(c POST /api/backups -d "{\"name\":\"copie\",\"kind\":\"rsync\",\"sources\":[\"$P\"],\"destType\":\"local\",\"destPath\":\"/srv/strata/fast/sauvegardes\",\"cron\":\"0 1 * * *\",\"enabled\":true}" | py 'print(d["id"])')
check "rsync copy" "$(job "$(c POST /api/backups/$BK/run)")" "success"
check "copied file" "$(vm "sudo ls -l /srv/strata/fast/sauvegardes/Photos/2026/plage.txt 2>&1; sudo cat /srv/strata/fast/sauvegardes/Photos/2026/plage.txt 2>&1")" "souvenir"
RS=$(c POST /api/backups -d "{\"name\":\"versions\",\"kind\":\"restic\",\"sources\":[\"$P\"],\"destType\":\"local\",\"destPath\":\"/srv/strata/fast/restic\",\"password\":\"Restic-Test-Pass\",\"cron\":\"\",\"enabled\":true}" | py 'print(d["id"])')
check "restic backup" "$(job "$(c POST /api/backups/$RS/run)")" "success"
check "password masked" "$(c GET /api/backups | py "print([b['password'] for b in d if b['id']=='$RS'][0])")" "********"
SNAP=$(c GET /api/backups/$RS/snapshots | py 'print(d[0]["id"])')
check "restic restore" "$(job "$(c POST /api/backups/$RS/restore -d "{\"snapshot\":\"$SNAP\",\"target\":\"/srv/strata/fast/restore\"}")")" "success"
check "restored file" "$(vm "sudo ls -l /srv/strata/fast/restore$P/2026/plage.txt 2>&1; sudo cat /srv/strata/fast/restore$P/2026/plage.txt 2>&1")" "souvenir"
ZR=$(c POST /api/backups -d '{"name":"repl","kind":"zfs","sources":["tank/media"],"destType":"local","destPath":"tank/backup/media","cron":"","enabled":true,"keepLast":2}' | py 'print(d["id"])')
check "ZFS replication (full)" "$(job "$(c POST /api/backups/$ZR/run)")" "success"
sleep 1.2
check "ZFS replication (incremental)" "$(job "$(c POST /api/backups/$ZR/run)")" "success"
check "replica exists" "$(vm "sudo zfs list -H -o name tank/backup/media")" "tank/backup/media"
