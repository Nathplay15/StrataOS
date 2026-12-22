# shellcheck shell=bash
# Disk health assistant (0.19.1): a disk of the RAID 5 array "data" gets a
# SMART history where damaged sectors keep appearing, and fake readings from
# a smartctl wrapper (the virtual disks have no real wear): its verdict, the
# "thing to look at" of the home status with its page, one notification only
# (also after a restart), told again once it gets worse, "stop reminding me",
# then everything back as it was.
section "Disk health assistant (0.19.1)"
DH_SER=STRATA-HDD-3
DH_DEV=$(c GET /api/storage/disks | py "print([x['path'] for x in d if x['serial']=='$DH_SER'][0])")
DH_FILE=/var/lib/strata/health/disks/$DH_SER.json
DH_RUN=/run/strata-e2e-smart
NOW=$(date +%s)

# What smartctl -j -a says about the disk (pe: pending = offline uncorrectable sectors).
dh_reading() { # dh_reading <reallocated> <pending>
  printf '{"smartctl":{"messages":[]},"model_name":"StrataVirtual HDD 3","serial_number":"%s","firmware_version":"2.5+","smart_support":{"available":true,"enabled":true},"smart_status":{"passed":true},"rotation_rate":7200,"temperature":{"current":38},"power_on_time":{"hours":26700},"power_cycle_count":40,"ata_smart_attributes":{"table":[{"id":5,"name":"Reallocated_Sector_Ct","value":180,"worst":180,"thresh":140,"raw":{"string":"%s"}},{"id":9,"name":"Power_On_Hours","value":70,"worst":70,"thresh":0,"raw":{"string":"26700"}},{"id":194,"name":"Temperature_Celsius","value":112,"worst":100,"thresh":0,"raw":{"string":"38"}},{"id":197,"name":"Current_Pending_Sector","value":200,"worst":200,"thresh":0,"raw":{"string":"%s"}},{"id":198,"name":"Offline_Uncorrectable","value":200,"worst":200,"thresh":0,"raw":{"string":"%s"}},{"id":199,"name":"UDMA_CRC_Error_Count","value":200,"worst":200,"thresh":0,"raw":{"string":"0"}}]}}' "$DH_SER" "$1" "$2" "$2" | base64 -w0
}
dh_set_reading() { vm "echo $(dh_reading "$1" "$2") | base64 -d | sudo tee $DH_RUN/reading.json >/dev/null"; }
# Restarts StrataOS and waits for the first check of the health watcher
# (30 s after the start): the disk alert is back in the home status.
dh_restart() {
  vm "sudo systemctl restart strata"; wait_api
  for _ in $(seq 1 60); do
    c GET /api/system/overview | py "print(any('$DH_SER' in i['key'] for i in d['status']['items']))" 2>/dev/null | grep -q True && return
    sleep 3
  done
}
dh_item() { c GET /api/system/overview | py "print([(i['level'], i.get('action'), i.get('known', False)) for i in d['status']['items'] if '$DH_SER' in i['key']])"; }
dh_notes() { c GET /api/notifications | py "print(sorted(i['level'] for i in d['items'] if i['id'] > $DH_FROM and 'S/N $DH_SER' in i['message']))"; }

# The history of the last weeks (kept to be put back), and the wrapper in
# /usr/local/sbin, first in the PATH of the service.
vm "sudo mkdir -p $DH_RUN /var/lib/strata/health/disks; sudo cp -a $DH_FILE $DH_RUN/history.bak 2>/dev/null; echo $DH_DEV | sudo tee $DH_RUN/target >/dev/null"
vm "echo '{\"key\":\"$DH_SER\",\"points\":[{\"t\":$((NOW - 27 * 86400)),\"re\":0,\"pe\":0,\"un\":0,\"tp\":37},{\"t\":$((NOW - 17 * 86400)),\"re\":8,\"pe\":2,\"un\":2,\"tp\":37},{\"t\":$((NOW - 8 * 86400)),\"re\":24,\"pe\":4,\"un\":4,\"tp\":38},{\"t\":$((NOW - 2 * 3600)),\"re\":32,\"pe\":6,\"un\":6,\"tp\":38}],\"baseline\":{\"re\":32,\"pe\":6,\"un\":6,\"crc\":0}}' | sudo tee $DH_FILE >/dev/null; sudo chmod 600 $DH_FILE"
dh_set_reading 40 8
vm "printf '#!/bin/sh\n# e2e 99x-0191-disk: fake readings of one disk\nfor a in \"\$@\"; do last=\$a; done\nif [ \"\$last\" = \"\$(cat $DH_RUN/target 2>/dev/null)\" ] && [ -f $DH_RUN/reading.json ]; then case \" \$* \" in *\" -j \"*) cat $DH_RUN/reading.json; exit 0 ;; esac; fi\nexec /usr/sbin/smartctl \"\$@\"\n' | sudo tee /usr/local/sbin/smartctl >/dev/null; sudo chmod 755 /usr/local/sbin/smartctl"
DH_FROM=$(c GET /api/notifications | py 'print(max([i["id"] for i in d["items"]] or [0]))')
dh_restart

DISK=$(c GET /api/storage/disks)
check "verdict: replace in the coming weeks" "$(echo "$DISK" | py "x=[x for x in d if x['serial']=='$DH_SER'][0]; print(x['health']['level'], x['health']['field'])")" "soon sectors"
check "the reason is one plain sentence" "$(echo "$DISK" | py "x=[x for x in d if x['serial']=='$DH_SER'][0]['health']; print(x['reason'].startswith('Damaged sectors keep appearing') or 'new damaged sectors' in x['reason'])")" "True"
check "where the disk is plugged in" "$(echo "$DISK" | py "print([x.get('port','').split(':')[0] for x in d if x['serial']=='$DH_SER'])")" "['sata']"
check "the other disks stay fine" "$(echo "$DISK" | py "print(sorted(set(x['health']['level'] for x in d if x.get('health') and x['serial'] in ('STRATA-HDD-1','STRATA-HDD-2'))) in (['ok'], ['unknown'], ['ok','unknown']))")" "True"
check "history gives the same verdict" "$(c GET "/api/storage/disks/history?device=$DH_DEV" | py 'print(d["verdict"]["level"], len(d["points"]) >= 4)')" "soon True"
check "a thing to look at, with its page" "$(dh_item)" "[('warning', '/storage/disks', False)]"
check "status says it in plain words" "$(c GET /api/system/overview | py "print([i['key'] for i in d['status']['items'] if '$DH_SER' in i['key']][0].split(':')[0])")" "Disk StrataVirtual HDD 3 (S/N STRATA-HDD-3) should be replaced in the coming weeks"
check "a plain user sees no warning of the disks" "$(u GET /api/system/overview | py "print([i for i in d['status']['items'] if '$DH_SER' in i['key']])")" "[]"
check "one notification" "$(dh_notes)" "['warning']"

# A restart (an update) does not tell it again.
dh_restart
check "still a thing to look at after a restart" "$(dh_item)" "[('warning', '/storage/disks', False)]"
check "not told again after a restart" "$(dh_notes)" "['warning']"

# Many sectors can no longer be read: replace now, told once more.
dh_set_reading 48 150
dh_restart
check "verdict: replace now" "$(c GET /api/storage/disks | py "x=[x for x in d if x['serial']=='$DH_SER'][0]['health']; print(x['level'], x['reason'], x['args'])")" "now {0} sectors can no longer be read ['150']"
check "red: data at risk" "$(c GET /api/system/overview | py 'print(d["status"]["level"])')" "error"
check "told again because it got worse" "$(dh_notes)" "['error', 'warning']"

# "I know, stop reminding me": still listed, no longer counted.
check "stop reminding me" "$(c POST /api/alerts/known -d "{\"id\":\"disk-replace:$DH_SER\",\"known\":true}")" '"ok":true'
check "the item is marked known" "$(dh_item)" "[('error', '/storage/disks', True)]"
c POST /api/alerts/known -d "{\"id\":\"disk-replace:$DH_SER\",\"known\":false}" >/dev/null

# Everything back: no wrapper, the former history.
vm "sudo rm -f /usr/local/sbin/smartctl $DH_FILE; if [ -f $DH_RUN/history.bak ]; then sudo cp -a $DH_RUN/history.bak $DH_FILE; fi; sudo rm -rf $DH_RUN"
vm "sudo systemctl restart strata"; wait_api
for _ in $(seq 1 40); do c GET /api/system/overview | py "print(any('$DH_SER' in i['key'] for i in d['status']['items']))" 2>/dev/null | grep -q False && break; sleep 3; done
check "disk back to its own readings" "$(c GET /api/storage/disks | py "print([x.get('health',{}).get('level') in (None,'ok','unknown') for x in d if x['serial']=='$DH_SER'])")" "[True]"
check "nothing left to look at for it" "$(dh_item)" "[]"
