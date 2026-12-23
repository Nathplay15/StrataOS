# shellcheck shell=bash
# Family dashboard (0.19.1): the TV/wall-tablet home screen shows only what
# its account may see (a private list of another account never appears),
# the TV kiosk acts as the TV's account and a kids profile does not see the
# state of the NAS; a wall-tablet link (stwall_ token) opens the dashboard
# of its account and nothing else, as a plain user, and stops when removed,
# when the app is turned off or when its account is deleted.
section "Family dashboard"

c POST /api/users -d '{"username":"e2edash","password":"Dash-Pass-2026","role":"user"}' >/dev/null
JD=$TMP/jdash
curl -s -c "$JD" -b "$JD" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2edash","password":"Dash-Pass-2026"}' >/dev/null
dsh() { local me=$1 p=$2; shift 2; curl -s -b "$JD" -c "$JD" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
# A wall tablet: the token only, no cookie.
wall() { curl -s -H "Authorization: Bearer $1" -H 'X-Strata: 1' "$B$2" "${@:3}"; }

check "on by default" "$(u GET /api/dashboard/settings | py 'print(d["off"], d["sections"])')" "False ['agenda', 'weather', 'lists', 'photos', 'status']"
check "kids profiles: NAS state hidden by default" "$(u GET /api/dashboard/settings | py 'print(d["kidsHidden"])')" "['status']"

# Lists shown on the TV: alice's private one, the other account's private one.
LA=$(u POST /api/lists -d '{"name":"Courses dash e2e","kind":"shopping"}' | py 'print(d["id"])')
u POST "/api/lists/$LA/items" -d '{"text":"Pain","qty":"2"}' >/dev/null
u PUT "/api/lists/$LA" -d '{"tv":true}' >/dev/null
LD=$(dsh POST /api/lists -d '{"name":"Secret dash e2e","kind":"shopping"}' | py 'print(d["id"])')
dsh POST "/api/lists/$LD/items" -d '{"text":"Cadeau"}' >/dev/null
dsh PUT "/api/lists/$LD" -d '{"tv":true}' >/dev/null
TODAY=$(date +%F)
LT=$(u POST /api/lists -d '{"name":"Maison dash e2e","kind":"tasks"}' | py 'print(d["id"])')
u POST "/api/lists/$LT/items" -d "{\"text\":\"Arroser\",\"due\":\"$TODAY\"}" >/dev/null
u PUT "/api/lists/$LT" -d '{"tv":true}' >/dev/null

D=$(u GET /api/tv/dashboard)
check "alice: her shopping list" "$(echo "$D" | py 'print([(l["name"], [i["text"] for i in l["items"]]) for l in d.get("shopping", []) if "dash e2e" in l["name"]])')" "[('Courses dash e2e', ['Pain'])]"
check "alice: today's task" "$(echo "$D" | py 'print([t["text"] for t in d.get("tasks", [])])')" "Arroser"
check "alice: never the other account's private list" "$(echo "$D" | grep -c Cadeau)" "0"
check "alice: the NAS state in one word" "$(echo "$D" | py 'print(d["status"] in ("ok", "warning", "error"))')" "True"
check "administrator: not the private lists of others" "$(c GET /api/tv/dashboard | grep -c 'dash e2e')" "0"

# Settings: administrators only.
check "a user cannot change the settings" "$(u PUT /api/dashboard/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"
check "unknown part refused" "$(c PUT /api/dashboard/settings -d '{"hidden":["x"]}')" "unknown part"
c PUT /api/dashboard/settings -d '{"hidden":["weather"]}' >/dev/null
check "a part hidden for everyone" "$(u GET /api/tv/dashboard | py 'print("weather" in d["sections"], "lists" in d["sections"])')" "False True"
c PUT /api/dashboard/settings -d '{"hidden":[]}' >/dev/null

# Wall tablet.
check "wall link: the password is asked again" "$(dsh POST /api/dashboard/screens -d '{"name":"Cuisine","password":"wrong"}')" "incorrect password"
W=$(dsh POST /api/dashboard/screens -d '{"name":"Cuisine","password":"Dash-Pass-2026"}')
WT=$(echo "$W" | py 'print(d["token"])')
WID=$(echo "$W" | py 'print(d["screen"]["id"])')
check "wall link made" "${WT:0:7}" "stwall_"
check "the token is not kept in clear" "$(vm "sudo grep -c '$WT' /var/lib/strata/state.json")" "0"
check "wall: the dashboard of its account" "$(wall "$WT" /api/tv/dashboard | py 'print(d["wall"], d["user"], [l["name"] for l in d.get("shopping", []) if "dash e2e" in l["name"]])')" "True e2edash ['Secret dash e2e']"
check "wall: nothing else of the API" "$(wall "$WT" /api/lists -o /dev/null -w '%{http_code}') $(wall "$WT" /api/me -o /dev/null -w '%{http_code}') $(wall "$WT" /api/system/overview -o /dev/null -w '%{http_code}')" "403 403 403"
check "wall: no change" "$(wall "$WT" /api/dashboard/screens -X POST -H 'Content-Type: application/json' -d '{"name":"x","password":"Dash-Pass-2026"}' -o /dev/null -w '%{http_code}')" "403"
check "wall: a wrong token is refused" "$(wall "stwall_$(printf '0%.0s' $(seq 64))" /api/tv/dashboard -o /dev/null -w '%{http_code}')" "401"
check "others do not see the link" "$(u GET /api/dashboard/screens | grep -c Cuisine)" "0"
check "others cannot remove it" "$(u DELETE "/api/dashboard/screens/$WID" -o /dev/null -w '%{http_code}')" "404"
c PUT /api/dashboard/settings -d '{"off":true}' >/dev/null
check "app off: the link stops" "$(wall "$WT" /api/tv/dashboard -o /dev/null -w '%{http_code}')" "403"
check "app off: out of the users' menus" "$(u GET /api/ui | py 'print("dashboard" in d["appsOff"])')" "True"
c PUT /api/dashboard/settings -d '{"off":false}' >/dev/null
check "on again: the link works" "$(wall "$WT" /api/tv/dashboard -o /dev/null -w '%{http_code}')" "200"
check "removed by its owner" "$(dsh DELETE "/api/dashboard/screens/$WID" -o /dev/null -w '%{http_code}') $(wall "$WT" /api/tv/dashboard -o /dev/null -w '%{http_code}')" "200 401"
WT2=$(dsh POST /api/dashboard/screens -d '{"name":"Entrée","password":"Dash-Pass-2026"}' | py 'print(d["token"])')

# The TV: the kiosk acts as the TV's account; a kids profile sees less.
vm "sudo sh -c 'test -s /var/lib/strata/hdmi.token || (od -An -tx1 -N32 /dev/urandom | tr -d \" \n\" > /var/lib/strata/hdmi.token; chmod 600 /var/lib/strata/hdmi.token)'"
c PUT /api/system/hdmi -d "{\"account\":\"$USER_NAME\"}" >/dev/null
dtv() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1'"; }
dtvw() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -X $1 -H 'X-Strata: 1' -H 'Content-Type: application/json' -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$2' -d '$3' -w ' %{http_code}'"; }
check "TV: the TV account's dashboard" "$(dtv /api/tv/dashboard | py 'print(d["user"], d["kids"], "status" in d["sections"], [l["name"] for l in d.get("shopping", []) if "dash e2e" in l["name"]])')" "$USER_NAME False True ['Courses dash e2e']"
KID=$(c POST /api/system/hdmi/profiles -d '{"name":"Dash kid","kids":true,"maxAge":8}' | py 'print(d["id"])')
check "TV: before someone chose, the kids dashboard" "$(dtv /api/tv/dashboard | py 'print(d["kids"], "status" in d["sections"])')" "True False"
dtvw POST /api/tv/profile "{\"id\":\"$KID\"}" >/dev/null
check "TV: a kids profile does not see the NAS state" "$(dtv /api/tv/dashboard | py 'print(d["kids"], "status" in d["sections"], "agenda" in d["sections"])')" "True False True"
check "TV: the kiosk cannot make a wall link" "$(dtvw POST /api/dashboard/screens '{"name":"x"}')" " 403"
c DELETE "/api/system/hdmi/profiles/$KID" >/dev/null
c PUT /api/system/hdmi -d '{"enabled":false,"account":"","remote":[]}' >/dev/null

# The account is deleted: its links go with it (a new account with the same
# name does not get them).
c DELETE /api/users/e2edash >/dev/null
check "deleted account: its link stops" "$(wall "$WT2" /api/tv/dashboard -o /dev/null -w '%{http_code}')" "401"
check "deleted account: no screen left" "$(vm "sudo python3 -c \"import json; d=json.load(open('/var/lib/strata/state.json')); print(len([s for s in d.get('dashboardApp', {}).get('screens', []) if s['owner']=='e2edash']))\"")" "0"

# Cleanup.
u DELETE "/api/lists/$LA" >/dev/null
u DELETE "/api/lists/$LT" >/dev/null
