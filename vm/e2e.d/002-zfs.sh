# ZFS (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "ZFS"
check "install ZFS (DKMS build)" "$(job "$(c POST /api/system/components/zfs/install)")" "success"
VD7=$(c GET /api/storage/disks | py 'print([x["path"] for x in d if x["serial"]=="STRATA-VD-7"][0])')
VD8=$(c GET /api/storage/disks | py 'print([x["path"] for x in d if x["serial"]=="STRATA-VD-8"][0])')
check "ZFS mirror pool" "$(job "$(c POST /api/storage/zfs -d "{\"name\":\"tank\",\"vdevs\":[{\"type\":\"mirror\",\"disks\":[\"$VD7\",\"$VD8\"]}]}")")" "success"
check "pool online" "$(c GET /api/storage/zfs | py 'print(d["pools"][0]["health"])')" "ONLINE"
check "dataset" "$(c POST /api/storage/zfs-datasets -d '{"name":"tank/media","compression":"zstd"}')" '"ok":true'
ZID=$(c POST /api/schedules -d '{"name":"z","type":"snapshot","cron":"0 * * * *","enabled":true,"targetKind":"zfs","target":"tank/media","keepCount":2}' | py 'print(d["id"])')
for _ in 1 2 3; do job "$(c POST /api/schedules/$ZID/run)" >/dev/null; sleep 1.1; done
check "ZFS retention keeps 2" "$(c GET '/api/storage/zfs-snapshots?pool=tank' | py 'print(sum(1 for x in d if "@auto-" in x["name"]))')" "2"
check "ZFS scrub task" "$(job "$(c POST /api/schedules/$(c POST /api/schedules -d '{"name":"zs","type":"scrub","cron":"0 2 8 * *","enabled":true,"targetKind":"zfs","target":"tank"}' | py 'print(d["id"])')/run)")" "success"
check "share on ZFS dataset" "$(c POST /api/shares -d '{"name":"Media","path":"/srv/strata/tank/media","smb":true,"browseable":true}')" '"name":"Media"'
