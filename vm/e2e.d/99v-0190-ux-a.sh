# UX batch A (0.19.0): a USB disk is never used for storage (and is offered
# for backups), one status everywhere counts a failed backup, notifications
# keep their key and arguments to be shown in the reader's language, a web
# deletion goes to the recycle bin, and "Open on my computer" gets a real
# address of the NAS (never localhost).
section "UX A: USB disk, unified status, notification keys, recycle bin, address"

# A blank USB disk plugged in: listed as USB, refused for storage, offered
# (blank) for the backups.
./vm/vm.sh usb-plug >/dev/null
for _ in $(seq 1 20); do [ "$(c GET /api/storage/disks | py "print(any(x['serial']=='STRATA-USB-1' for x in d))")" = True ] && break; sleep 2; done
check "USB disk seen as USB" "$(c GET /api/storage/disks | py "print([x.get('transport') for x in d if x['serial']=='STRATA-USB-1'])")" "['usb']"
UD=$(c GET /api/storage/disks | py "print([x['path'] for x in d if x['serial']=='STRATA-USB-1'][0])")
check "storage refuses the USB disk" "$(c POST /api/storage/plan -d '{"kind":"btrfs-single","name":"usbtest","devices":["'"$UD"'"]}')" "is a USB disk"
check "no volume made on it" "$(c GET /api/storage/volumes | py 'print([v["name"] for v in d if v["name"]=="usbtest"])')" "[]"
check "blank USB disk offered for backups" "$(c GET /api/backups/sources | py "print([u.get('blank') for u in d.get('usb') or [] if u.get('device')=='$UD'])")" "[True]"
./vm/vm.sh usb-unplug >/dev/null

# One status: a backup whose last run failed is one thing to look at, in
# plain words, everywhere (Overview, widget and bell read the same answer).
FB=$(c POST /api/backups -d '{"name":"e2e-ux-fail","kind":"rsync","sources":["/srv/strata/main/Photos"],"destType":"ssh","host":"127.0.0.1","port":1,"user":"nobody","destPath":"/tmp/x","cron":"","enabled":true}' | py 'print(d["id"])')
check "unreachable backup fails" "$(job "$(c POST /api/backups/$FB/run)")" "failed"
check "failure kept as one plain sentence" "$(c GET /api/backups | py "h=[b for b in d if b['id']=='$FB'][0]['history'][0]; print(h['message'], '|', 'rsync' in h['message'], '|', bool(h.get('detail')))")" "refused the connection: nothing answers on that port. Check the port and that the service runs there. | False | True"
check "status counts the failed backup" "$(c GET /api/system/overview | py "s=d['status']; print(s['level'] != 'ok', [(i['key'], i.get('args'), i.get('action')) for i in s['items'] if i['area']=='backup' and i.get('args')==['e2e-ux-fail']])")" "True [('The backup “{0}” failed', ['e2e-ux-fail'], '/backup')]"
# The notification is written by the NAS in the background after the job:
# wait for it (a slow notification channel left by another section, on a
# shard, delays it) rather than read the feed once.
for _ in $(seq 1 30); do
  [ "$(c GET /api/notifications | py "print(any(n.get('args') and n['args'][0]=='e2e-ux-fail' for n in d['items']))")" = True ] && break; sleep 1
done
check "notification keeps its key and arguments" "$(c GET /api/notifications | py "print([(n['messageKey'], n['args'][0]) for n in d['items'] if n.get('args') and n['args'][0]=='e2e-ux-fail'][:1])")" "[('The backup “{0}” failed: {1}', 'e2e-ux-fail')]"
check "its English original kept too" "$(c GET /api/notifications | py "print([n['subjectEn'] for n in d['items'] if n.get('args') and n['args'][0]=='e2e-ux-fail'][:1])")" "['Backup failed']"
c DELETE "/api/backups/$FB" >/dev/null
check "status clears once the task is gone" "$(c GET /api/system/overview | py "print([i for i in d['status']['items'] if i.get('args')==['e2e-ux-fail']])")" "[]"
check "a plain user's status: no backups nor updates" "$(u GET /api/system/overview | py "s=d['status']; print([i['area'] for i in s['items'] if i['area'] in ('backup','update')], 'protection' in s, 'updates' in s)")" "[] False False"
check "status space leaves USB disks out" "$(c GET /api/system/overview | py "s=d['status']['space']; print(s['total'] == sum(v['total'] for v in d['volumes'] if not v.get('usb') and v['health']!='unmounted'))")" "True"

# A deletion from the web Files: into the recycle bin of the share.
SP=/srv/strata/main/Photos
vm "printf web | sudo tee $SP/e2e-ux-del.txt >/dev/null && sudo chown $USER_NAME $SP/e2e-ux-del.txt"
check "web delete moves to the recycle bin" "$(u POST /api/files/trash -d "{\"paths\":[\"$SP/e2e-ux-del.txt\"]}" >/dev/null; u GET "/api/files/recycle?share=$SP" | py 'print([i["origin"].split("/Photos/")[1] for i in d["items"] if i["origin"].endswith("e2e-ux-del.txt")])')" "['e2e-ux-del.txt']"
check "the file left the folder" "$(vm "sudo test -e $SP/e2e-ux-del.txt && echo there || echo gone")" "gone"
u POST /api/files/recycle/empty -d "{\"share\":\"$SP\"}" >/dev/null

# "Open on my computer": the NAS name and its LAN addresses, never localhost.
check "address of the NAS for a plain user" "$(u GET /api/connect | py 'print(d["hostname"], bool(d["ips"]), any(i.startswith("127.") or i=="localhost" for i in d["ips"]))')" "strata-vm True False"

# The storage of the setup wizard is made by the NAS: with the tab closed
# (nobody polls the job), the wizard still moves on to its folders, and it
# finds the job again on the next sign-in. The setup is reopened for this.
FD=$(c GET /api/storage/disks | py "print(([x['path'] for x in d if x['usage']=='free' and x.get('transport')!='usb' and x['serial']!='STRATA-SSD-1'] or [''])[0])")
check "a free disk for the wizard test" "${FD:-none}" "/dev/"
c PUT /api/setup/progress -d '{"done":false,"postponed":false,"step":2}' >/dev/null
SJ=$(c POST /api/storage/plan -d '{"kind":"btrfs-single","name":"e2eresume","devices":["'"$FD"'"],"setup":true}' | py 'print(d.get("id",""))')
check "wizard remembers its storage job" "$(c GET /api/me | py 'print(d["setup"].get("storageJob"))')" "$SJ"
for _ in $(seq 1 90); do [ "$(c GET /api/me | py 'print(d["setup"]["step"])')" = 3 ] && break; sleep 2; done
check "wizard moved on without the browser" "$(c GET /api/me | py 'print(d["setup"]["step"], d["setup"]["volumePath"], d["setup"].get("storageJob", ""))')" "3 /srv/strata/e2eresume "
check "storage job finished" "$(job "{\"id\":\"$SJ\"}")" "success"
check "its volume is mounted" "$(c GET /api/storage/volumes | py 'print([v["mounted"] for v in d if v["name"]=="e2eresume"])')" "[True]"
c PUT /api/setup/progress -d '{"step":5,"done":true}' >/dev/null
RV=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="e2eresume"][0])')
check "wizard test volume removed" "$(c DELETE "/api/storage/volumes/$RV?wipe=1" -d "{\"password\":\"$ADMIN_PASS\"}")" '"ok":true'
for _ in $(seq 1 15); do [ "$(c GET /api/storage/disks | py "print([x['usage'] for x in d if x['path']=='$FD'])")" = "['free']" ] && break; sleep 2; done
check "its disk is free again" "$(c GET /api/storage/disks | py "print([x['usage'] for x in d if x['path']=='$FD'])")" "['free']"
check "setup finished again" "$(c GET /api/me | py 'print("setup" in d)')" "False"
