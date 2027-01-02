# shellcheck shell=bash
# 0.27 everyday ergonomics: the kinds of notifications turned on and off.
# Every setting changed here is put back.

section "Notifications: on or off per kind"
set0270() { # set0270 <python statement on d>: changes the NAS settings (GET then PUT)
  c GET /api/settings | python3 -c "import sys,json; d=json.load(sys.stdin); $1; print(json.dumps(d))" | c PUT /api/settings -d @- -o /dev/null -w '%{http_code}'
}
check "every kind is on by default" "$(c GET /api/settings | py 'print(d.get("notifyKindsOff"))')" "None"
check "an unknown kind is refused" "$(set0270 'd["notifyKindsOff"]=["nope"]')" "400"
# The test notification of a level is of the kind "system", filtered like a real one.
before=$(c GET /api/notifications | py 'print(max([x["id"] for x in d["items"]] or [0]))')
check "system notifications turned off" "$(set0270 'd["notifyKindsOff"]=["system"]')" "200"
c POST /api/settings/test-notification -d '{"level":"warning"}' >/dev/null
check "a kind turned off does not reach the bell" "$(c GET /api/notifications | py "print(len([x for x in d['items'] if x['id']>$before and x['kind']=='system']))")" "0"
check "and back on" "$(set0270 'd["notifyKindsOff"]=[]')" "200"
c POST /api/settings/test-notification -d '{"level":"warning"}' >/dev/null
check "the bell gets it again" "$(c GET /api/notifications | py "print(len([x for x in d['items'] if x['id']>$before and x['kind']=='system']) >= 1)")" "True"

section "Ports by service (firewall picker, About)"
ports=$(c GET /api/system/ports)
svc() { echo "$ports" | py "print(next((s for s in d['services'] if s['id']=='$1'),{}).get('$2'))"; }
check "the web interface is listed as in use" "$(svc web on)" "True"
check "its ports are the real ones" "$(echo "$ports" | py 'print(next(s for s in d["services"] if s["id"]=="web")["ports"][0]["ports"])')" "7070,7443"
check "the shared folders (SMB) too" "$(svc smb on)" "True"
vm "sudo systemd-run --unit=e2e0270-lo python3 -m http.server 18181 --bind 127.0.0.1; sudo systemd-run --unit=e2e0270-net python3 -m http.server 18182"
sleep 3
others=$(c GET /api/system/ports | py 'print([p["host"] for a in d["others"] for p in a["ports"]])')
check "another program listening on the network is listed" "$others" "18182"
check "one listening on this machine only is not" "$(echo "$others" | grep -c 18181)" "0"
vm "sudo systemctl stop e2e0270-lo e2e0270-net"

section "Task Manager: per network port, drive and volume"
c GET /api/system/stats/devices >/dev/null; sleep 5
dv=$(c GET /api/system/stats/devices)
check "the network ports with their address" "$(echo "$dv" | py 'print(any(p["up"] and p["ips"] and p["rxTotal"]>0 for p in d["ports"]))')" "True"
check "the drives" "$(echo "$dv" | py 'print(len(d["disks"])>0 and all(x["name"] for x in d["disks"]))')" "True"
check "the volume main" "$(echo "$dv" | py 'print([x["name"] for x in d["volumes"]])')" "main"
check "no history without a choice" "$(echo "$dv" | py 'print(len(d["history"]))')" "0"
vm "sudo dd if=/dev/zero of=/srv/strata/main/e2e0270.bin bs=1M count=200 oflag=direct status=none; sudo rm -f /srv/strata/main/e2e0270.bin"
sleep 3
check "writing shows in the history of the volume" "$(c GET '/api/system/stats/devices?volume=main' | py 'print(max([x["b"] for x in d["history"]] or [0]) > 1e6)')" "True"
check "a plain user does not see it" "$(u GET /api/system/stats/devices -o /dev/null -w '%{http_code}')" "403"

section "Low-space warning per volume"
V270=$(c GET /api/storage/volumes | py 'print(next(v["id"] for v in d if v["name"]=="main"))')
full270() { c GET /api/system/overview | py 'print(len([a for a in d["alerts"] if a["message"].startswith("Volume main is")]))'; }
check "a volume follows the level of the NAS by default" "$(c GET /api/storage/volumes | py 'print(next(v.get("fullPct") for v in d if v["name"]=="main"))')" "None"
check "49 % is refused" "$(c PUT "/api/storage/volumes/$V270/settings" -d '{"fullPct":49}' -o /dev/null -w '%{http_code}')" "400"
check "its own level is saved" "$(c PUT "/api/storage/volumes/$V270/settings" -d '{"fullPct":50}' -o /dev/null -w '%{http_code}')" "20"
used270=$(c GET /api/storage/volumes | py 'v=next(v for v in d if v["name"]=="main"); print(v["fullPct"], int(100*v["usage"]["used"]/v["usage"]["total"]>50))')
check "and listed with the volume" "$used270" "50 "
check "the alert follows it" "$(full270)" "${used270#50 }"
check "back to the level of the NAS" "$(c PUT "/api/storage/volumes/$V270/settings" -d '{"fullPct":0}' -o /dev/null -w '%{http_code}')" "20"

section "Backup: files left out by a new task, weekday schedules"
P270=/srv/strata/main/e2e0270
vm "sudo mkdir -p $P270 && cd $P270 && sudo touch keep.txt Thumbs.db .DS_Store x.tmp '~\$doc.docx'"
EX270='["Thumbs.db",".DS_Store","*.tmp","~$*"]' # lib/excludes.ts
BK270=$(c POST /api/backups -d "{\"name\":\"e2e0270\",\"kind\":\"rsync\",\"sources\":[\"$P270\"],\"destType\":\"local\",\"destPath\":\"/srv/strata/fast/e2e0270\",\"cron\":\"0 2 * * 1-5\",\"excludes\":$EX270,\"enabled\":true}" | py 'print(d["id"])')
check "the copy leaves them out" "$(job "$(c POST "/api/backups/$BK270/run")")" "success"
check "only the real file is copied" "$(vm "sudo find /srv/strata/fast/e2e0270 -type f -printf '%f '")" "keep.txt "
check "weekdays only in the next runs" "$(c GET '/api/schedules/preview?cron=0%202%20*%20*%201-5' | py 'import datetime; print(all(datetime.date.fromisoformat(x[:10]).weekday()<5 for x in d))')" "True"
check "and weekends" "$(c GET '/api/schedules/preview?cron=0%202%20*%20*%200,6' | py 'import datetime; print(all(datetime.date.fromisoformat(x[:10]).weekday()>4 for x in d))')" "True"
c DELETE "/api/backups/$BK270" >/dev/null
BK270=$(c POST /api/backups -d "{\"name\":\"e2e0270r\",\"kind\":\"restic\",\"sources\":[\"$P270\"],\"destType\":\"local\",\"destPath\":\"/srv/strata/fast/e2e0270r\",\"password\":\"Restic-Test-Pass\",\"cron\":\"\",\"excludes\":$EX270,\"enabled\":true}" | py 'print(d["id"])')
check "a versioned backup too" "$(job "$(c POST "/api/backups/$BK270/run")")" "success"
check "and leaves the same files out" "$(vm "sudo env RESTIC_PASSWORD=Restic-Test-Pass restic -r /srv/strata/fast/e2e0270r ls latest --no-lock 2>/dev/null" | grep -cE 'Thumbs|DS_Store|x.tmp|doc.docx')" "0"
c DELETE "/api/backups/$BK270" >/dev/null
vm "sudo rm -rf $P270 /srv/strata/fast/e2e0270 /srv/strata/fast/e2e0270r"

section "Logs: alert me when"
la270() { c PUT /api/system/log-alert -d "$1" -o /dev/null -w '%{http_code}'; }
check "log alerts are off by default" "$(c GET /api/system/log-alert | py 'print(d["enabled"], d["minLevel"])')" "False warning"
check "an unknown level is refused" "$(la270 '{"enabled":true,"minLevel":"loud"}')" "400"
check "the rule is saved" "$(la270 '{"enabled":true,"minLevel":"info","categories":["shares"],"keyword":"E2eAlert"}')" "20"
before=$(c GET /api/notifications | py 'print(max([x["id"] for x in d["items"]] or [0]))')
c POST /api/shares -d '{"name":"E2eAlert","path":"/srv/strata/main/e2e-alert","smb":true,"browseable":true,"permissions":{}}' >/dev/null
sleep 3
check "a matching event is kept in the last alerts" "$(c GET /api/system/log-alert | py 'print([x["message"] for x in d["recent"]])')" "E2eAlert"
check "and reaches the bell" "$(c GET /api/notifications | py "print(len([x for x in d['items'] if x['id']>$before and 'E2eAlert' in json.dumps(x)]) >= 1)")" "True"
check "a plain user cannot read the rule" "$(u GET /api/system/log-alert -o /dev/null -w '%{http_code}')" "403"
check "log alerts turned off again" "$(la270 '{"enabled":false,"minLevel":"warning"}')" "20"
c DELETE "/api/shares/E2eAlert" >/dev/null
vm "sudo rm -rf /srv/strata/main/e2e-alert"
