# Share quota and monthly report (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Share quota and monthly report"
vm "sudo truncate -s 1200M /srv/strata/main/Photos/big.bin"
SH=$(c GET /api/shares | py 's=[x for x in d if x["name"]=="Photos"][0]; s["quotaGb"]=1; s["quotaBlock"]=True; print(json.dumps(s))')
c PUT /api/shares/Photos -d "$SH" >/dev/null
for _ in $(seq 1 20); do c GET /api/shares | py 'print([x.get("quotaFull") for x in d if x["name"]=="Photos"][0])' | grep -q True && break; sleep 2; done
check "share over quota becomes read-only" "$(c GET /api/shares | py 'print([x.get("quotaFull") for x in d if x["name"]=="Photos"][0])')" "True"
check "SMB writes refused" "$(vm "echo x > /tmp/q.txt; smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'put /tmp/q.txt q.txt' 2>&1")" "ACCESS_DENIED"
check "quota alert" "$(c GET /api/system/events | py '[print(e["message"]) for e in d[:5]]')" "reached its quota"
vm "sudo rm /srv/strata/main/Photos/big.bin"
c PUT /api/shares/Photos -d "$SH" >/dev/null
for _ in $(seq 1 20); do c GET /api/shares | py 'print([x.get("quotaFull") for x in d if x["name"]=="Photos"][0])' | grep -q None && break; sleep 2; done
check "writes back once space is freed" "$(vm "smbclient //localhost/Photos -U '$USER_NAME%$USER_PASS' -c 'put /tmp/q.txt q.txt' 2>&1")" "putting file"
SH=$(c GET /api/shares | py 's=[x for x in d if x["name"]=="Photos"][0]; s["quotaGb"]=0; s["quotaBlock"]=False; print(json.dumps(s))')
c PUT /api/shares/Photos -d "$SH" >/dev/null
check "monthly report" "$(c POST /api/settings/report | py 'print(d["report"])')" "Backups (30 days)"
