# shellcheck shell=bash
# 0.24 Accounts: the password rules (refused over the API and the CSV
# import, which sends one POST /api/users per line), an expired password
# that blocks a web session until it is changed, and the invitation links
# (an account created at once, the approval flow, revoked, expired and
# used-up links refused). The rules in force before are put back at the end.

section "Accounts: password rules and invitation links"
PW_SAVED=$(c GET /api/accounts/password-policy | py 'print(json.dumps(d["policy"]))')
check "password rules readable" "$PW_SAVED" "{"
# A new NAS refuses the common passwords from the start.
check "common passwords refused on a new NAS" "$(echo "$PW_SAVED" | py 'print(d.get("noCommon"))')" "True"
check "stricter rules saved" "$(c PUT /api/accounts/password-policy -d '{"minLength":12,"mixed":true,"noName":true,"noCommon":true}' | py 'print(d["minLength"], d["policy"]["mixed"])')" "12 True"
check "rules out of range refused" "$(c PUT /api/accounts/password-policy -d '{"minLength":4}' -o /dev/null -w '%{http_code}')" "400"
check "rules shown to a user (hints)" "$(u GET /api/password-policy | py 'print(d["minLength"], d["mixed"], d["noName"])')" "12 True True"
# The CSV import: each line is a POST /api/users; weak lines are refused by the server.
check "too short refused (import line)" "$(c POST /api/users -d '{"username":"e2epw1","password":"Ab-1234","role":"user"}')" "at least 12"
check "one kind refused (import line)" "$(c POST /api/users -d '{"username":"e2epw1","password":"alllowercaseonly","role":"user"}')" "three kinds"
check "login name inside refused" "$(c POST /api/users -d '{"username":"e2epw1","password":"My-e2epw1-Pass","role":"user"}')" "login name"
check "common password refused" "$(c POST /api/users -d '{"username":"e2epw1","password":"Password123!","role":"user"}')" "too common"
check "no account made by refused lines" "$(c GET /api/users | py 'print("e2epw1" in [x["username"] for x in d])')" "False"
check "rules translated" "$(curl -s -b "$J" -X POST -H 'X-Strata: 1' -H 'Accept-Language: fr' -H 'Content-Type: application/json' "$B/api/users" -d '{"username":"e2epw1","password":"Ab-1234","role":"user"}')" "au moins 12"
check "strong password accepted, change asked at first sign-in" "$(c POST /api/users -d '{"username":"e2epw1","password":"Strong-E2e-Pass-2026","role":"user","mustChange":true}' -o /dev/null -w '%{http_code}')" "200"
check "Samba password set with it" "$(vm "smbclient -L //localhost -U 'e2epw1%Strong-E2e-Pass-2026' 2>&1 | grep -q IPC && echo signed-in")" "signed-in"
# Change asked at the first sign-in: only the password change answers.
JP=$(mktemp)
pw() { local m=$1 p=$2; shift 2; curl -s -b "$JP" -c "$JP" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
check "sign-in says a new password is needed" "$(pw POST /api/login -d '{"username":"e2epw1","password":"Strong-E2e-Pass-2026"}' | py 'print(d.get("passwordChange"))')" "required"
check "nothing else answers meanwhile" "$(pw GET /api/shares)" '"passwordChange":"required"'
check "weak new password refused" "$(pw POST /api/me/password -d '{"current":"Strong-E2e-Pass-2026","new":"weakweakweak"}')" "three kinds"
check "own password chosen" "$(pw POST /api/me/password -d '{"current":"Strong-E2e-Pass-2026","new":"Own-E2e-Pass-2026"}' -o /dev/null -w '%{http_code}')" "200"
check "everything answers again" "$(pw GET /api/shares -o /dev/null -w '%{http_code}')" "200"
check "Samba follows the new password" "$(vm "smbclient -L //localhost -U 'e2epw1%Own-E2e-Pass-2026' 2>&1 | grep -q IPC && echo signed-in")" "signed-in"

# Expiry: on for 30 days, then the clock of e2epw1 is moved 60 days back
# (in the state file, StrataOS stopped); every other account is set as
# just changed so the rest of the suite is not stopped.
c PUT /api/accounts/password-policy -d '{"minLength":12,"mixed":true,"noName":true,"noCommon":true,"expiryDays":30,"warnDays":7}' >/dev/null
check "expiry not due right after turning it on" "$(pw GET /api/shares -o /dev/null -w '%{http_code}')" "200"
vm "sudo systemctl stop strata; sudo python3 -c '
import json, datetime
p = \"/var/lib/strata/state.json\"
d = json.load(open(p))
now = datetime.datetime.now(datetime.timezone.utc)
old = (now - datetime.timedelta(days=60)).strftime(\"%Y-%m-%dT%H:%M:%SZ\")
d[\"settings\"][\"passwordPolicy\"][\"expirySince\"] = old
for u in d[\"users\"]:
    u[\"passwordChanged\"] = old if u[\"username\"] == \"e2epw1\" else now.strftime(\"%Y-%m-%dT%H:%M:%SZ\")
json.dump(d, open(p, \"w\"))
'; sudo systemctl start strata"
wait_api
c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" >/dev/null
check "expired password listed for administrators" "$(c GET /api/users | py 'print([x.get("passwordState") for x in d if x["username"]=="e2epw1"])')" "expired"
check "expired password: sign-in asks for a new one" "$(pw POST /api/login -d '{"username":"e2epw1","password":"Own-E2e-Pass-2026"}' | py 'print(d.get("passwordChange"))')" "expired"
check "expired password blocks the web session" "$(pw GET /api/shares -o /dev/null -w '%{http_code}')" "403"
check "new password after expiry" "$(pw POST /api/me/password -d '{"current":"Own-E2e-Pass-2026","new":"Renewed-E2e-Pass-2026"}' -o /dev/null -w '%{http_code}')" "200"
check "session free again" "$(pw GET /api/shares -o /dev/null -w '%{http_code}')" "200"
check "other accounts not stopped" "$(c GET /api/shares -o /dev/null -w '%{http_code}')" "200"

# Invitation links.
GRP=e2einv
c POST /api/groups -d "{\"name\":\"$GRP\",\"members\":[]}" >/dev/null
check "invitation needs the administrator's password" "$(c POST /api/accounts/invites -d '{"days":2,"uses":2,"password":"wrong"}' -o /dev/null -w '%{http_code}')" "400"
check "privileged group refused in an invitation" "$(c POST /api/accounts/invites -d "{\"days\":2,\"uses\":1,\"groups\":[\"docker\"],\"password\":\"$ADMIN_PASS\"}")" "cannot be given"
R=$(c POST /api/accounts/invites -d "{\"days\":2,\"uses\":2,\"groups\":[\"$GRP\"],\"approval\":false,\"note\":\"e2e direct\",\"password\":\"$ADMIN_PASS\"}")
TOK=$(echo "$R" | py 'print(d["token"])') ID1=$(echo "$R" | py 'print(d["invite"]["id"])')
check "invitation link made" "${#TOK}" "43"
check "token kept only as a hash" "$(vm "sudo grep -c '$TOK' /var/lib/strata/state.json")" "0"
check "invitation page answers without an account" "$(curl -s "$B/api/invite/$TOK" | py 'print(d["approval"], d["policy"]["minLength"], "groups" in d or "note" in d)')" "False 12 False"
check "weak password refused on the invitation page" "$(curl -s -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK" -d '{"username":"e2einv1","password":"weakweakweak"}')" "three kinds"
check "invitation link creates an account" "$(curl -s -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK" -d '{"username":"e2einv1","password":"Invited-E2e-Pass-1","fullName":"Invited One"}' | py 'print(d["status"])')" "created"
JI=$(mktemp)
check "invited account signs in" "$(curl -s -c "$JI" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2einv1","password":"Invited-E2e-Pass-1"}' | py 'print(d["role"])')" "user"
check "invited account in the chosen group, nothing more" "$(c GET /api/users | py 'u=[x for x in d if x["username"]=="e2einv1"][0]; print(u["groups"], u["ssh"], u["docker"], u["role"])')" "['$GRP'] False False user"
check "invited account has its Samba password" "$(vm "smbclient -L //localhost -U 'e2einv1%Invited-E2e-Pass-1' 2>&1 | grep -q IPC && echo signed-in")" "signed-in"
check "second use of the link" "$(curl -s -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK" -d '{"username":"e2einv2","password":"Invited-E2e-Pass-2"}' | py 'print(d["status"])')" "created"
check "used-up link refused" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK" -d '{"username":"e2einv3","password":"Invited-E2e-Pass-3"}')" "410"
check "used-up link listed as used" "$(c GET /api/accounts/invites | py "print([(v['state'], v['uses']) for v in d['invites'] if v['id']=='$ID1'])")" "('used', 2)"
check "event logged" "$(c GET /api/system/events | py 'print(any("through an invitation link" in e["message"] for e in d))')" "True"

# Approval flow.
R=$(c POST /api/accounts/invites -d "{\"days\":1,\"uses\":3,\"approval\":true,\"password\":\"$ADMIN_PASS\"}")
TOK2=$(echo "$R" | py 'print(d["token"])')
check "request sent for approval" "$(curl -s -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK2" -d '{"username":"e2eapp1","password":"Applied-E2e-Pass-1","email":"app1@example.org"}' | py 'print(d["status"])')" "pending"
curl -s -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK2" -d '{"username":"e2eapp2","password":"Applied-E2e-Pass-2"}' >/dev/null
check "no account before approval" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2eapp1","password":"Applied-E2e-Pass-1"}')" "401"
check "password of the request sealed" "$(vm "sudo grep -c 'Applied-E2e-Pass-1' /var/lib/strata/state.json")" "0"
APPS=$(c GET /api/accounts/invites)
check "requests listed for administrators" "$(echo "$APPS" | py 'print(sorted(a["username"] for a in d["applications"]), any("sealed" in a for a in d["applications"]))')" "['e2eapp1', 'e2eapp2'] False"
A1=$(echo "$APPS" | py 'print([a["id"] for a in d["applications"] if a["username"]=="e2eapp1"][0])')
A2=$(echo "$APPS" | py 'print([a["id"] for a in d["applications"] if a["username"]=="e2eapp2"][0])')
check "a user cannot answer requests" "$(u POST "/api/accounts/applications/$A1/approve" -o /dev/null -w '%{http_code}')" "403"
check "request approved" "$(c POST "/api/accounts/applications/$A1/approve" -o /dev/null -w '%{http_code}')" "200"
check "approved account signs in" "$(curl -s -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2eapp1","password":"Applied-E2e-Pass-1"}' | py 'print(d["username"])')" "e2eapp1"
check "request refused" "$(c DELETE "/api/accounts/applications/$A2" -o /dev/null -w '%{http_code}')" "200"
check "refused account not created" "$(c GET /api/users | py 'print("e2eapp2" in [x["username"] for x in d])') $(c GET /api/accounts/invites | py 'print(len(d["applications"]))')" "False 0"

# Revoked, expired, unknown.
ID2=$(c GET /api/accounts/invites | py "print([v['id'] for v in d['invites'] if v['state']=='active' and v['approval']][0])")
check "link revoked" "$(c DELETE "/api/accounts/invites/$ID2" -o /dev/null -w '%{http_code}')" "200"
check "revoked link refused" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/invite/$TOK2")" "410"
check "revoked link cannot make an account" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$B/api/invite/$TOK2" -d '{"username":"e2eapp3","password":"Applied-E2e-Pass-3"}')" "410"
R=$(c POST /api/accounts/invites -d "{\"days\":1,\"uses\":1,\"password\":\"$ADMIN_PASS\"}")
TOK3=$(echo "$R" | py 'print(d["token"])') ID3=$(echo "$R" | py 'print(d["invite"]["id"])')
vm "sudo systemctl stop strata; sudo python3 -c '
import json
p = \"/var/lib/strata/state.json\"
d = json.load(open(p))
for v in d.get(\"invites\", []):
    if v[\"id\"] == \"$ID3\":
        v[\"expires\"] = \"2020-01-01T00:00:00Z\"
json.dump(d, open(p, \"w\"))
'; sudo systemctl start strata"
wait_api
c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" >/dev/null
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
check "expired link refused" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/invite/$TOK3")" "410"
check "unknown link refused" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/invite/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")" "410"
check "invitation page served by the interface" "$(curl -s "$B/invite/$TOK3" | grep -c 'id=.root')" "1"

# Clean up: accounts, group, rules as before.
for n in e2epw1 e2einv1 e2einv2 e2eapp1; do c DELETE "/api/users/$n?removeHome=1" >/dev/null; done
c DELETE "/api/groups/$GRP" >/dev/null
c PUT /api/accounts/password-policy -d "$PW_SAVED" >/dev/null
check "rules put back" "$(c GET /api/accounts/password-policy | py 'print(d["policy"].get("expiryDays", 0), d["minLength"])')" "0 8"
check "cleaned up" "$(c GET /api/users | py 'print(sorted(set(["e2epw1","e2einv1","e2einv2","e2eapp1"]) & set(x["username"] for x in d)))')" "[]"
rm -f "$JP" "$JI"
