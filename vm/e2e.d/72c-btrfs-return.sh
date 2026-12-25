# A Btrfs RAID 1 volume whose missing disk comes back (ux/016 batch 3,
# item 11): while the disk is away the volume is mounted degraded and new
# data gets one copy (single chunks); once the disk is back and the volume
# mounted normally, StrataOS runs a soft balance as a job, with an event,
# and the data has its second copy again. Needs the extra blank disks
# STRATA-VD-10…11 (VM_DISKS=13); skipped otherwise.
section "Btrfs volume whose missing disk comes back"
sdev() { c GET /api/storage/disks | py "l=[x['path'] for x in d if x['serial']=='$1']; print(l[0] if l else '')"; }
R1=$(sdev STRATA-VD-10) R2=$(sdev STRATA-VD-11)
if [ -z "$R2" ]; then
  echo "  (skipped: needs 2 extra disks, VM_DISKS=13)"
else
  # Let the first recovery pass after the daemon start go by (it would mount degraded by itself).
  vm 'while [ $(( $(cut -d. -f1 /proc/uptime) - $(systemctl show strata -p ActiveEnterTimestampMonotonic --value) / 1000000 )) -lt 60 ]; do sleep 5; done'
  br() { c GET /api/storage/volumes | py "v=[v for v in d if v['name']=='br'][0]; $1"; }
  check "Btrfs RAID 1 volume" "$(job "$(c POST /api/storage/volumes -d '{"name":"br","fsType":"btrfs","devices":["'"$R1"'","'"$R2"'"],"dataProfile":"raid1"}')")" "success"
  RID=$(br 'print(v["id"])')
  vm "sudo dd if=/dev/urandom of=/srv/strata/br/blob bs=1M count=16 status=none; sync"
  SUM=$(vm "sudo sha256sum /srv/strata/br/blob" | cut -d' ' -f1)
  N2=$(basename "$R2")
  vm "sudo umount /srv/strata/br; if [ -e /sys/block/$N2/device/delete ]; then echo 1 | sudo tee /sys/block/$N2/device/delete; else echo 1 | sudo tee \$(readlink -f /sys/block/$N2/device/..)/remove; fi >/dev/null; sleep 2; sudo btrfs device scan --forget"
  for _ in $(seq 1 10); do [ "$(br 'print("missing" in v)')" = True ] && break; sleep 2; done
  check "mounted degraded" "$(c POST "/api/storage/volumes/$RID/mount" -d '{"degraded":true}' >/dev/null; br 'print(v["mounted"])')" "True"
  check "degraded period remembered" "$(br 'print(bool(v.get("degradedSince")))')" "True"
  vm "sudo dd if=/dev/urandom of=/srv/strata/br/during bs=1M count=24 status=none; sync"
  SUM2=$(vm "sudo sha256sum /srv/strata/br/during" | cut -d' ' -f1)
  # The disk comes back (not replaced); the volume is mounted normally again.
  vm "sudo umount /srv/strata/br; for h in /sys/class/scsi_host/host*/scan; do echo '- - -' | sudo tee \$h >/dev/null; done; echo 1 | sudo tee /sys/bus/pci/rescan >/dev/null; sleep 3; sudo btrfs device scan >/dev/null"
  check "disk back" "$([ -n "$(sdev STRATA-VD-11)" ] && echo back)" "back"
  for _ in $(seq 1 10); do [ "$(br 'print("missing" in v)')" = False ] && break; sleep 2; done
  check "normal mount" "$(c POST "/api/storage/volumes/$RID/mount" -o /dev/null -w '%{http_code}'; br 'print(v["mounted"])')" "True"
  check "not mounted degraded" "$(vm "findmnt -n -o OPTIONS /srv/strata/br" | grep -c degraded)" "0"
  RJ=""
  for _ in $(seq 1 30); do
    RJ=$(c GET /api/jobs | py 'l=[j["id"] for j in d if j.get("title","").startswith("Restoring the second copy on br")]; print(l[0] if l else "")')
    [ -n "$RJ" ] && break; sleep 2
  done
  check "second copy restored as a job" "$(job "{\"id\":\"$RJ\"}")" "success"
  check "no single chunks left" "$(vm "sudo btrfs filesystem df /srv/strata/br" | grep -cE '^(Data|Metadata), single')" "0"
  check "degraded period cleared" "$(br 'print(bool(v.get("degradedSince")))')" "False"
  check "event logged" "$(c GET '/api/system/events?limit=30' | py 'print(any("second copy again" in e["message"] and "br" in e["message"] for e in d))')" "True"
  check "data intact" "$(vm "sudo sha256sum /srv/strata/br/blob /srv/strata/br/during" | cut -d' ' -f1 | tr '\n' ' ')" "$SUM $SUM2"
  check "scrub done, nothing left to repair" "$(vm "sudo btrfs scrub status /srv/strata/br" | grep -iE 'status|uncorrectable' | tr -s ' ' | tr '\n' ' ')" "finished"
  # The proof: the disk that came back now holds the data written while it
  # was away. The other disk goes, and the file is read from it alone.
  N1=$(basename "$R1")
  vm "sudo umount /srv/strata/br; if [ -e /sys/block/$N1/device/delete ]; then echo 1 | sudo tee /sys/block/$N1/device/delete; else echo 1 | sudo tee \$(readlink -f /sys/block/$N1/device/..)/remove; fi >/dev/null; sleep 2; sudo btrfs device scan --forget"
  for _ in $(seq 1 10); do [ "$(br 'print("missing" in v)')" = True ] && break; sleep 2; done
  c POST "/api/storage/volumes/$RID/mount" -d '{"degraded":true}' >/dev/null
  check "data written while away read from the returned disk alone" "$(vm "sudo sha256sum /srv/strata/br/during /srv/strata/br/blob" | cut -d' ' -f1 | tr '\n' ' ')" "$SUM2 $SUM"
  vm "sudo umount /srv/strata/br; for h in /sys/class/scsi_host/host*/scan; do echo '- - -' | sudo tee \$h >/dev/null; done; echo 1 | sudo tee /sys/bus/pci/rescan >/dev/null; sleep 3; sudo btrfs device scan >/dev/null"
  R1=$(sdev STRATA-VD-10)
  c DELETE "/api/storage/volumes/$RID?wipe=1" -d "{\"password\":\"$ADMIN_PASS\"}" >/dev/null
  for d in "$R1" "$(sdev STRATA-VD-11)"; do [ -n "$d" ] && c POST /api/storage/disks/wipe -d "{\"device\":\"$d\",\"password\":\"$ADMIN_PASS\"}" >/dev/null; done
  check "extra disks free again" "$(for _ in $(seq 1 30); do f=$(c GET /api/storage/disks | py "print(sorted(set(x['usage'] for x in d if x['serial'] in ('STRATA-VD-10','STRATA-VD-11'))))"); [ "$f" = "['free']" ] && break; sleep 2; done; echo "$f")" "['free']"
fi
