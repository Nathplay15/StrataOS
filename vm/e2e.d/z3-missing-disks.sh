# Boot with a RAID disk and a ZFS disk missing (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Boot with a RAID disk and a ZFS disk missing"
./vm/vm.sh stop >/dev/null
VM_DETACH="2 8" ./vm/vm.sh start >/dev/null
wait_api
# A boot with missing disks can be slow on a busy runner (the arrays wait
# for their disks first): wait for the signed-in API, up to 5 minutes.
for _ in $(seq 1 100); do c GET /api/me | grep -q "\"username\":\"$ADMIN_USER\"" && break; sleep 3; done
for _ in $(seq 1 60); do [ "$(raid_health)" = degraded ] && break; sleep 3; done
check "RAID started degraded" "$(raid_health)" "degraded"
for _ in $(seq 1 40); do c GET /api/storage/volumes | py 'print([v["mounted"] for v in d if v["name"]=="main"])' | grep -q True && break; sleep 3; done
check "volume on degraded RAID mounted" "$(r=$(c GET /api/storage/volumes); echo "$r" | py 'print([v["mounted"] for v in d if v["name"]=="main"])' 2>/dev/null || echo "raw: ${r:0:200}")" "True"
for _ in $(seq 1 20); do [ "$(vm "systemctl is-active nfs-server")" = active ] && break; sleep 3; done
check "NFS running" "$(vm "systemctl is-active nfs-server")" "active"
check "alert raised" "$(c GET /api/system/overview | py 'print(d["alerts"])')" "is degraded"
check "ZFS pool degraded" "$(c GET /api/storage/zfs | py 'print(d["pools"][0]["health"])')" "DEGRADED"
check "ZFS data still readable" "$(vm "sudo zfs list -H -o mounted tank/media")" "yes"
./vm/vm.sh stop >/dev/null; ./vm/vm.sh replace-disk 2 >/dev/null; ./vm/vm.sh replace-disk 8 >/dev/null; ./vm/vm.sh start >/dev/null
wait_api
for _ in $(seq 1 30); do [ "$(raid_health)" = degraded ] && break; sleep 3; done
NEW=$(c GET /api/storage/disks | py 'print([x["path"] for x in d if x["usage"]=="free" and x["serial"]=="STRATA-HDD-2"][0])')
check "replacement disk added" "$(c POST /api/storage/raid/data/add -d "{\"device\":\"$NEW\"}")" '"ok":true'
for _ in $(seq 1 100); do [ "$(raid_health)" = healthy ] && break; sleep 3; done
check "RAID rebuilt" "$(raid_health)" "healthy"
MISSING=$(c GET /api/storage/zfs | py 'print(d["pools"][0]["problems"][0]["device"])')
NEWZ=$(c GET /api/storage/disks | py 'print([x["path"] for x in d if x["usage"]=="free" and x["serial"]=="STRATA-VD-8"][0])')
check "ZFS replace" "$(c POST /api/storage/zfs/tank/replace -d "{\"device\":\"$MISSING\",\"newDevice\":\"$NEWZ\"}")" '"ok":true'
for _ in $(seq 1 60); do [ "$(c GET /api/storage/zfs | py 'print(d["pools"][0]["health"])')" = ONLINE ] && break; sleep 3; done
check "ZFS resilvered" "$(c GET /api/storage/zfs | py 'print(d["pools"][0]["health"])')" "ONLINE"
