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
vm "systemd-run --unit=e2e0270-lo python3 -m http.server 18181 --bind 127.0.0.1; systemd-run --unit=e2e0270-net python3 -m http.server 18182"
sleep 3
others=$(c GET /api/system/ports | py 'print([p["host"] for a in d["others"] for p in a["ports"]])')
check "another program listening on the network is listed" "$others" "18182"
check "one listening on this machine only is not" "$(echo "$others" | grep -c 18181)" "0"
vm "systemctl stop e2e0270-lo e2e0270-net"
