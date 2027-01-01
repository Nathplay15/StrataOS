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
