# shellcheck shell=bash
# Lists & home tasks (0.19.1): a shopping list shared with a group is
# checked off by another member and the change reaches a third account
# live (GET /api/lists/events); private lists stay private, administrators
# included; repeating tasks move to their next day; the TV row shows only
# the lists put there; an administrator turns the app off and on.
section "Lists & home tasks"

# A second family member, in a group with alice; another account outside it.
c POST /api/users -d '{"username":"e2elistm","password":"Lists-Pass-2026","role":"user"}' >/dev/null
c POST /api/users -d '{"username":"e2elisto","password":"Lists-Pass-2026","role":"user"}' >/dev/null
c POST /api/groups -d "{\"name\":\"e2elistfam\",\"members\":[\"$USER_NAME\",\"e2elistm\"]}" >/dev/null
JM=$TMP/jlm JO=$TMP/jlo
for who in "e2elistm:$JM" "e2elisto:$JO"; do
  curl -s -c "${who#*:}" -b "${who#*:}" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"${who%%:*}\",\"password\":\"Lists-Pass-2026\"}" >/dev/null
done
m() { local me=$1 p=$2; shift 2; curl -s -b "$JM" -c "$JM" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
o() { local me=$1 p=$2; shift 2; curl -s -b "$JO" -c "$JO" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }

check "app on by default" "$(u GET /api/lists/settings)" '"enabled":true'
LS=$(u POST /api/lists -d '{"name":"Courses e2e","kind":"shopping"}' | py 'print(d["id"])')
check "shopping list created" "${#LS}" "16"
check "product with a quantity" "$(u POST "/api/lists/$LS/items" -d '{"text":"Lait","qty":"2"}' | py 'print(d["text"], d["qty"])')" "Lait 2"
check "private: another account does not see it" "$(o GET /api/lists | py 'print(len(d))')" "0"
check "private: not even an administrator" "$(c GET /api/lists | py 'print([l["name"] for l in d if l["name"]=="Courses e2e"])')" "[]"
check "private: reading it directly is refused" "$(o GET "/api/lists/$LS")" "not found"
check "a group alice is not in is refused" "$(u PUT "/api/lists/$LS" -d '{"share":{"mode":"group","group":"admins-nope"}}')" "group you are a member of"
u PUT "/api/lists/$LS" -d '{"share":{"mode":"group","group":"e2elistfam"}}' >/dev/null
check "shared with the group: member sees it" "$(m GET /api/lists | py 'print([l["name"] for l in d])')" "Courses e2e"
check "outside the group: still nothing" "$(o GET /api/lists | py 'print(len(d))')" "0"
check "outsider cannot add" "$(o POST "/api/lists/$LS/items" -d '{"text":"x"}')" "not found"
check "member cannot delete the list" "$(m DELETE "/api/lists/$LS")" "only the owner"

# Live: alice listens, the other member checks "Lait" off.
IT=$(u GET "/api/lists/$LS" | py 'print([i["id"] for i in d["list"]["items"] if i["text"]=="Lait"][0])')
EV=$TMP/lists-events
curl -s -N --max-time 8 -b "$J2" -H 'X-Strata: 1' "$B/api/lists/events" >"$EV" &
EVP=$!
sleep 1.5
check "member checks it off" "$(m PUT "/api/lists/$LS/items/$IT" -d '{"done":true}' | py 'print(d["done"], d["doneBy"])')" "True e2elistm"
wait "$EVP" 2>/dev/null
check "the change reached alice live" "$(grep '^data:' "$EV" | head -1)" "\"list\":\"$LS\""
check "checked items removed" "$(u POST "/api/lists/$LS/clear" | py 'print(d["removed"])')" "1"
check "bought before, offered again" "$(u GET "/api/lists/$LS" | py 'print(d["list"]["recent"])')" "Lait"

# Tasks: every Tuesday, assigned, with a reminder; done, it moves on.
LT=$(u POST /api/lists -d '{"name":"Maison e2e","kind":"tasks","share":{"mode":"people","users":["e2elistm"]}}' | py 'print(d["id"])')
TODAY=$(date +%F)
DOW=$(date +%w)
check "assignee must have the list" "$(u POST "/api/lists/$LT/items" -d "{\"text\":\"x\",\"due\":\"$TODAY\",\"assignee\":\"e2elisto\"}")" "does not have the list"
T1=$(u POST "/api/lists/$LT/items" -d "{\"text\":\"Sortir les poubelles\",\"due\":\"$TODAY\",\"time\":\"20:00\",\"assignee\":\"e2elistm\",\"remind\":true,\"repeat\":{\"unit\":\"week\",\"every\":1,\"days\":[$DOW]}}" | py 'print(d["id"])')
check "task in the member's day" "$(m GET /api/lists/today | py 'print([t["item"]["text"] for t in d])')" "Sortir les poubelles"
NEXT=$(date -d "$TODAY +7 days" +%F)
check "done: next week, still open" "$(m PUT "/api/lists/$LT/items/$T1" -d '{"done":true}' | py 'print(d["done"], d["due"], d["lastDoneBy"])')" "False $NEXT e2elistm"

# TV row: only the lists their owner put there.
check "TV: nothing yet" "$(c GET /api/tv/lists | py 'print([l["name"] for l in d if l["name"].endswith("e2e")])')" "[]"
check "only the owner puts it on the TV" "$(m PUT "/api/lists/$LS" -d '{"tv":true}')" "only the owner"
u PUT "/api/lists/$LS" -d '{"tv":true}' >/dev/null
u POST "/api/lists/$LS/items" -d '{"text":"Pommes","qty":"1 kg"}' >/dev/null
check "TV: the list and what to buy" "$(c GET /api/tv/lists | py 'print([(l["name"], [i["text"] for i in l["items"]]) for l in d if l["name"]=="Courses e2e"])')" "('Courses e2e', ['Pommes'])"

# Turned off by an administrator: hidden for users, kept for later.
check "a user cannot turn it off" "$(u PUT /api/lists/settings -d '{"enabled":false}')" "error"
c PUT /api/lists/settings -d '{"enabled":false}' >/dev/null
check "off: refused" "$(u GET /api/lists)" "turned off"
check "off: hidden from the user's menus" "$(u GET /api/ui | py 'print(d.get("listsOff"))')" "True"
check "off: kept for the administrator's menu" "$(c GET /api/ui | py 'print(d.get("listsOff"))')" "None"
c PUT /api/lists/settings -d '{"enabled":true}' >/dev/null
check "on again: nothing lost" "$(u GET /api/lists | py 'print(sorted(l["name"] for l in d))')" "['Courses e2e', 'Maison e2e']"
check "data kept on the system disk, root only" "$(vm "sudo stat -c %a /var/lib/strata/lists/lists.json")" "600"

# Cleanup.
u DELETE "/api/lists/$LS" >/dev/null
u DELETE "/api/lists/$LT" >/dev/null
check "lists deleted" "$(m GET /api/lists | py 'print(len(d))')" "0"
c DELETE /api/groups/e2elistfam >/dev/null
c DELETE /api/users/e2elistm >/dev/null
c DELETE /api/users/e2elisto >/dev/null
