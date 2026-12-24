# shellcheck shell=bash
# Ceph across sites (0.21), on a single NAS without Ceph: the Sites API
# answers and refuses cleanly before a Ceph cluster exists, the mirroring
# routes validate their input, the link measure works without a cluster,
# and a plain user gets nothing. The real thing (sites, stretch mode,
# erasure coding, mirroring between two clusters) needs several NAS:
# SITES=1 vm/ceph-test.sh covers three sites with three VMs.
section "Ceph across sites (single NAS)"

check "sites need a Ceph node" "$(c GET /api/ceph/sites)" "not a Ceph node"
check "placing in sites needs a Ceph node" "$(c POST /api/ceph/sites -d '{"sites":[{"name":"a","hosts":["x"]},{"name":"b","hosts":["y"]}],"tiebreaker":"z"}')" "not a Ceph node"
check "erasure-coded pool needs a Ceph node" "$(c POST /api/ceph/sites/ec-pools -d '{"name":"ec","k":3,"m":3}')" "not a Ceph node"
check "link measure without a cluster" "$(c GET /api/ceph/sites/links | py 'print(d["links"], d["worst"], repr(d["recommend"]), d["maxRtt"])')" "[] -1 '' 10"
check "RBD mirroring needs a Ceph node" "$(c POST /api/ceph/mirror/rbd/rbd -d '{"site":"office"}')" "not a Ceph node"
check "mirroring token needs a Ceph node" "$(c POST /api/ceph/mirror/rbd/rbd/token -d '{}')" "not a Ceph node"
check "unknown mirroring action" "$(c POST /api/ceph/mirror/rbd/rbd/explode -d '{}')" "unknown action"
check "failover needs a Ceph node" "$(c POST /api/ceph/mirror/rbd/rbd/promote -d '{"force":true}')" "not a Ceph node"
check "interval of an unknown mirror" "$(c PUT /api/ceph/mirror/rbd/rbd -d '{"every":30}')" "not mirrored from this NAS"
check "CephFS token needs a Ceph node" "$(c POST /api/ceph/mirror/fs/cephfs/token -d '{"site":"office"}')" "not a Ceph node"
check "CephFS mirroring needs a Ceph node" "$(c POST /api/ceph/mirror/fs/cephfs -d '{"token":"x","paths":["/"]}')" "not a Ceph node"
check "stopping a mirror needs a Ceph node" "$(c DELETE /api/ceph/mirror/rbd/rbd) $(c DELETE /api/ceph/mirror/fs/cephfs)" "not a Ceph node"
check "user cannot read the sites" "$(u GET /api/ceph/sites)" "error"
check "user cannot measure the links" "$(u GET /api/ceph/sites/links)" "error"
check "user cannot fail over" "$(u POST /api/ceph/mirror/rbd/rbd/promote -d '{}')" "error"
check "no mirror daemon running" "$(vm 'systemctl list-units --no-legend "ceph-rbd-mirror@*" "cephfs-mirror@*" | wc -l')" "0"
