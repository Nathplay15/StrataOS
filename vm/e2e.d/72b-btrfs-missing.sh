# A Btrfs RAID 1 volume with a missing disk (F3 of the 0.15.6 walkthrough):
# the disk is taken away from the kernel (sysfs delete), the volume names the
# missing disk, a plain mount is refused with a plain explanation, the
# volume mounts degraded, an alert opens the replacement wizard, and the disk
# is replaced with btrfs replace (then the chunks written while degraded are
# converted back to RAID 1). Needs the extra blank disks STRATA-VD-10…12
# (VM_DISKS=13); skipped otherwise.
section "Btrfs volume with a missing disk"
sdev() { c GET /api/storage/disks | py "l=[x['path'] for x in d if x['serial']=='$1']; print(l[0] if l else '')"; }
B1=$(sdev STRATA-VD-10) B2=$(sdev STRATA-VD-11) B3=$(sdev STRATA-VD-12)
if [ -z "$B3" ]; then
  echo "  (skipped: needs 3 extra disks, VM_DISKS=13)"
else
  # The first recovery pass of the daemon (30 s after it starts, shortly
  # after a boot) mounts such a volume degraded by itself: let it go by.
  vm 'while [ $(( $(cut -d. -f1 /proc/uptime) - $(systemctl show strata -p ActiveEnterTimestampMonotonic --value) / 1000000 )) -lt 60 ]; do sleep 5; done'
  bm() { c GET /api/storage/volumes | py "v=[v for v in d if v['name']=='bm'][0]; $1"; }
  check "Btrfs RAID 1 volume" "$(job "$(c POST /api/storage/volumes -d '{"name":"bm","fsType":"btrfs","devices":["'"$B1"'","'"$B2"'"],"dataProfile":"raid1"}')")" "success"
  VID=$(bm 'print(v["id"])') BUUID=$(bm 'print(v["uuid"].lower())')
  check "disks of the volume recorded" "$(bm 'print(sorted(m.get("serial") for m in v.get("members", [])))')" "['STRATA-VD-10', 'STRATA-VD-11']"
  vm "sudo dd if=/dev/urandom of=/srv/strata/bm/blob bs=1M count=32 status=none; sync"
  SUM=$(vm "sudo sha256sum /srv/strata/bm/blob" | cut -d' ' -f1)
  # The disk goes away: the volume is unmounted, then the kernel forgets the disk.
  # A SCSI disk is deleted, a virtio disk has its PCI device removed.
  N2=$(basename "$B2")
  vm "sudo umount /srv/strata/bm; if [ -e /sys/block/$N2/device/delete ]; then echo 1 | sudo tee /sys/block/$N2/device/delete; else echo 1 | sudo tee \$(readlink -f /sys/block/$N2/device/..)/remove; fi >/dev/null; sleep 2; sudo btrfs device scan --forget"
  check "disk gone from the kernel" "$([ -z "$(sdev STRATA-VD-11)" ] && echo gone)" "gone"
  # The list of Btrfs filesystems is kept 10 s.
  for _ in $(seq 1 10); do [ "$(bm 'print("missing" in v)')" = True ] && break; sleep 2; done
  check "missing disk named by serial" "$(bm 'm=v["missing"]; print(v["health"], m["missing"], m["canMount"], [x.get("serial") for x in m["disks"]])')" "degraded 1 True ['STRATA-VD-11']"
  check "plain mount: explained, not raw" "$(c POST "/api/storage/volumes/$VID/mount")" "Your data is intact on the other disks"
  check "plain mount: error code" "$(c POST "/api/storage/volumes/$VID/mount" | py 'print(d.get("code"), "fsconfig" in d["error"])')" "btrfs-missing False"
  check "plain mount: in French" "$(curl -s -b "$J" -X POST -H 'X-Strata: 1' -H 'Accept-Language: fr' "$B/api/storage/volumes/$VID/mount")" "Vos données sont intactes"
  check "alert on the Overview" "$(c GET /api/system/overview | py "print([(a['level'], (a.get('replace') or {}).get('group')) for a in d['alerts'] if 'volume bm is missing' in a['message']])")" "('error', 'btrfs:$BUUID')"
  check "Overview: volume degraded" "$(c GET /api/system/overview | py "print([v['health'] for v in d['volumes'] if v['name']=='bm'])")" "['degraded']"
  check "mounted in degraded mode" "$(c POST "/api/storage/volumes/$VID/mount" -d '{"degraded":true}' >/dev/null; bm 'print(v["mounted"], v["missing"]["mounted"])')" "True True"
  check "data intact, degraded" "$(vm "sudo sha256sum /srv/strata/bm/blob")" "$SUM"
  vm "sudo dd if=/dev/urandom of=/srv/strata/bm/new bs=1M count=8 status=none; sync"
  plan() { c GET "/api/storage/replace/plan?$1"; }
  check "plan: rebuild the missing disk" "$(plan "group=btrfs:$BUUID" | py 'p=d["plan"]; print(p["mode"], p["left"], p["old"]["state"], p["group"]["kind"], p.get("refusal",""))')" "degraded 0 missing btrfs"
  check "plan: the free disk is offered" "$(plan "group=btrfs:$BUUID" | py "print([c['ok'] for c in d['plan']['candidates'] if c['path']=='$B3'])")" "[True]"
  ID=$(c POST /api/storage/replace -d '{"group":"btrfs:'"$BUUID"'","new":"'"$B3"'","confirm":"'"$(basename "$B3")"'"}' | py 'print(d.get("id") or d)')
  for _ in $(seq 1 120); do
    ph=$(c GET /api/storage/replace | py "print([i['phase'] for i in d['items'] if i['id']=='$ID'][0])" 2>/dev/null)
    case $ph in done | failed) break ;; esac; sleep 3
  done
  check "replacement done" "$(c GET /api/storage/replace | py "i=[i for i in d['items'] if i['id']=='$ID'][0]; print(i['phase'], i.get('error',''))")" "done"
  check "volume complete again" "$(bm 'print(v["health"], v.get("missing"))')" "healthy None"
  check "no single chunks left (balance)" "$(vm "sudo btrfs filesystem df /srv/strata/bm" | grep -cE '^(Data|Metadata), single')" "0"
  check "data intact after the replacement" "$(vm "sudo sha256sum /srv/strata/bm/blob")" "$SUM"
  check "alert gone" "$(c GET /api/system/overview | py "print(len([a for a in d['alerts'] if 'volume bm is missing' in a['message']]))")" "0"
  # The old disk comes back (rescan), then everything is cleaned up.
  vm "for h in /sys/class/scsi_host/host*/scan; do echo '- - -' | sudo tee \$h >/dev/null; done; echo 1 | sudo tee /sys/bus/pci/rescan >/dev/null; sleep 3"
  B2=$(sdev STRATA-VD-11)
  check "old disk detected again" "$([ -n "$B2" ] && echo yes)" "yes"
  c DELETE "/api/storage/volumes/$VID?wipe=1" -d "{\"password\":\"$ADMIN_PASS\"}" >/dev/null
  for d in "$B1" "$B2" "$B3"; do [ -n "$d" ] && c POST /api/storage/disks/wipe -d "{\"device\":\"$d\",\"password\":\"$ADMIN_PASS\"}" >/dev/null; done
  for id in $(c GET /api/storage/replace | py 'print(" ".join(i["id"] for i in d["items"] if not i["running"]))'); do c DELETE "/api/storage/replace/$id" >/dev/null; done
  check "extra disks free again" "$(for _ in $(seq 1 30); do f=$(c GET /api/storage/disks | py "print(sorted(set(x['usage'] for x in d if x['serial'] in ('STRATA-VD-10','STRATA-VD-11','STRATA-VD-12'))))"); [ "$f" = "['free']" ] && break; sleep 2; done; echo "$f")" "['free']"
fi
