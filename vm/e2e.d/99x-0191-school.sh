# shellcheck shell=bash
# 0.19.1: the School app (Homework and school). A child added by a parent
# (alice) is private: another account, an administrator included, gets 404
# on every route; the child's own linked account sees it and ticks its
# homework, nothing else (403). Shared read only, then with editing. The
# school events go into an Agenda calendar "School · <name>" seen by the
# same people; changed or deleted in the School app, the copy follows.
# Turned off, the app refuses its API and leaves the menus.
section "School app (private child, child's account, homework, timetable, events in the Agenda)"
J5=$(mktemp)
k5() { local m=$1 p=$2; shift 2; curl -s -b "$J5" -c "$J5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"schoolkid","password":"School-Kid-Pass-1","role":"user","groups":[]}' >/dev/null
k5 POST /api/login -d '{"username":"schoolkid","password":"School-Kid-Pass-1"}' >/dev/null

STODAY=$(u GET /api/school | py 'print(d["today"])')
SDAY=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$STODAY') + datetime.timedelta(days=5))")
SID=$(u POST /api/school -d '{"name":"Léa","grade":"CM1","account":"schoolkid"}' | py 'print(d["id"])')
check "child added" "${#SID}" "16"
check "an unknown account cannot be linked" "$(u POST /api/school -d '{"name":"x","account":"nobody-here"}' -o /dev/null -w '%{http_code}')" "400"
check "timetable saved" "$(u PUT "/api/school/$SID/timetable" -d '{"slots":[{"day":1,"start":"08:30","end":"09:30","subject":"Maths"},{"day":4,"start":"10:00","end":"11:00","subject":"Anglais","room":"B12"}]}' | py 'print(len(d["slots"]))')" "2"
check "a lesson ending before it starts is refused" "$(u PUT "/api/school/$SID/timetable" -d '{"slots":[{"day":1,"start":"10:00","end":"09:00","subject":"x"}]}' -o /dev/null -w '%{http_code}')" "400"
HID=$(u POST "/api/school/$SID/homework" -d "{\"subject\":\"Maths\",\"text\":\"<img src=x onerror=alert(1)> exercice 3\",\"due\":\"$SDAY\"}" | py 'print(d["homework"][0]["id"])')
check "homework added" "${#HID}" "12"
EID=$(u POST "/api/school/$SID/events" -d "{\"kind\":\"trip\",\"title\":\"Musée\",\"day\":\"$SDAY\",\"start\":\"08:30\",\"end\":\"16:30\",\"bring\":\"Pique-nique\",\"slip\":true,\"remind\":true}" | py 'print(d["events"][0]["id"])')
check "trip added" "${#EID}" "12"
check "in the Agenda" "$(u GET "/api/school/$SID" | py 'print(d["inAgenda"])')" "True"

check "another account cannot read the child" "$(c GET "/api/school/$SID" -o /dev/null -w '%{http_code}')" "404"
check "nor tick its homework" "$(c PUT "/api/school/$SID/homework/$HID/done" -d '{"done":true}' -o /dev/null -w '%{http_code}')" "404"
check "nor change its events" "$(c PUT "/api/school/$SID/events/$EID" -d "{\"title\":\"x\",\"day\":\"$SDAY\"}" -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(c GET /api/school | py 'print(len(d["children"]))')" "0"
check "nor see the trip in its agenda" "$(c GET "/api/agenda/events?start=$STODAY&end=$SDAY" | py 'print(sum("Musée" in o["title"] for o in d))')" "0"

check "the child sees its profile" "$(k5 GET "/api/school/$SID" | py 'print(d["isMe"], d["canEdit"], d["canTick"])')" "True False True"
check "the homework stays plain text" "$(k5 GET "/api/school/$SID" | py 'print(d["homework"][0]["text"].startswith("<img"))')" "True"
check "the child ticks its homework" "$(k5 PUT "/api/school/$SID/homework/$HID/done" -d '{"done":true}' | py 'print(d["homework"][0]["done"], d["homework"][0]["doneBy"])')" "True schoolkid"
check "the child cannot add homework" "$(k5 POST "/api/school/$SID/homework" -d "{\"text\":\"x\",\"due\":\"$SDAY\"}" -o /dev/null -w '%{http_code}')" "403"
check "nor share the child" "$(k5 PUT "/api/school/$SID/share" -d '{"users":["schoolkid"]}' -o /dev/null -w '%{http_code}')" "403"
check "nor delete it" "$(k5 DELETE "/api/school/$SID" -o /dev/null -w '%{http_code}')" "403"
check "the trip is in the child's agenda" "$(k5 GET "/api/agenda/events?start=$STODAY&end=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$SDAY') + datetime.timedelta(days=1))")" | py 'print([o["title"] for o in d if "Musée" in o["title"]])')" "Léa: "

check "shared read only with the administrator" "$(u PUT "/api/school/$SID/share" -d '{"users":["admin"]}' | py 'print(d["share"]["users"])')" "admin"
check "read only: sees, cannot tick" "$(c PUT "/api/school/$SID/homework/$HID/done" -d '{"done":false}' -o /dev/null -w '%{http_code}')" "403"
REV=$(u GET "/api/school/$SID" | py 'print(d["rev"])')
check "a stale profile save is refused" "$(u PUT "/api/school/$SID" -d "{\"rev\":$((REV - 1)),\"name\":\"x\"}" -o /dev/null -w '%{http_code}')" "409"
u PUT "/api/school/$SID/share" -d '{"users":["admin"],"edit":true}' >/dev/null
check "with editing: the event changes" "$(c PUT "/api/school/$SID/events/$EID" -d "{\"kind\":\"trip\",\"title\":\"Château\",\"day\":\"$SDAY\"}" | py 'print(d["events"][0]["title"])')" "Château"
check "the Agenda copy follows" "$(k5 GET "/api/agenda/events?start=$STODAY&end=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$SDAY') + datetime.timedelta(days=1))")" | py 'print([o["title"] for o in d if "Léa" in o["title"]])')" "Château"
check "an editor cannot delete the child" "$(c DELETE "/api/school/$SID" -o /dev/null -w '%{http_code}')" "403"
check "event deleted" "$(u DELETE "/api/school/$SID/events/$EID" | py 'print(len(d["events"]))')" "0"
check "and gone from the Agenda" "$(k5 GET "/api/agenda/events?start=$STODAY&end=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$SDAY') + datetime.timedelta(days=1))")" | py 'print(sum("Léa" in o["title"] for o in d))')" "0"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/school')" "700"

check "turned off by the administrator" "$(c PUT /api/school/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/school -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "school"
c PUT /api/school/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/school/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its parent" "$(u DELETE "/api/school/$SID" -o /dev/null -w '%{http_code}')" "200"
check "its calendar left the Agenda" "$(k5 GET /api/agenda | py 'print(sum("Léa" in x["name"] for x in d["calendars"]))')" "0"
c DELETE /api/users/schoolkid >/dev/null
rm -f "$J5"
