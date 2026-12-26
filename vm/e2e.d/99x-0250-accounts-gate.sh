# shellcheck shell=bash
# 0.25 Accounts gate: while a new password is due (asked by an administrator
# here; an expired password takes the same path, covered by the Go tests), no
# new phone or computer app is paired with the old password, the web session
# can make neither a pairing code nor an API token, an app paired before keeps
# working, and so do the shared folders (SMB) until the change. Once changed
# on the web, pairing works again with the new password. Everything made here
# is removed at the end (the account and its devices).

section "Accounts: no app pairing while a password change is due"
GU=e2egate1 GP1=Gate-E2e-Pass-2026 GP2=Gate-E2e-Renewed-2026
mbg() { local t=$1 m=$2 p=$3; shift 3; curl -s -X "$m" -H "Authorization: Bearer $t" -H 'Content-Type: application/json' "$B$p" "$@"; }
pairg() { curl -s -X POST -H 'Content-Type: application/json' "$B/api/mobile/pair" "$@"; }
check "account made" "$(c POST /api/users -d "{\"username\":\"$GU\",\"password\":\"$GP1\",\"role\":\"user\"}" -o /dev/null -w '%{http_code}')" "200"
GT=$(pairg -d "{\"username\":\"$GU\",\"password\":\"$GP1\",\"deviceName\":\"Gate phone\",\"app\":\"e2e\"}" | py 'print(d.get("token",""))')
check "app paired before the change is asked" "$GT" "stdev_"
check "administrator asks for a new password" "$(c PUT "/api/users/$GU" -d '{"role":"user","mustChange":true}' -o /dev/null -w '%{http_code}')" "200"

R=$(pairg -w ' %{http_code}' -d "{\"username\":\"$GU\",\"password\":\"$GP1\",\"deviceName\":\"Gate laptop\",\"kind\":\"desktop\"}")
check "new pairing refused (403)" "${R##* }" "403"
check "refusal says to use the web interface" "$R" "sign in on the web interface first"
check "refusal carries the reason" "$R" '"passwordChange":"required"'
check "refusal in the app's language" "$(pairg -H 'Accept-Language: fr-FR' -d "{\"username\":\"$GU\",\"password\":\"$GP1\",\"deviceName\":\"Gate laptop\"}")" "connectez-vous d'abord à l'interface web"
check "no device added" "$(c GET /api/devices | py "print(sorted(x['name'] for x in d if x.get('user') == '$GU'))")" "['Gate phone']"
check "refusal logged" "$(c GET /api/system/events | py "print(any(e.get('user') == '$GU' and 'App pairing refused' in e['message'] for e in d))")" "True"
check "app paired before keeps working" "$(mbg "$GT" GET /api/mobile/info -o /dev/null -w '%{http_code}')" "200"
check "shared folders keep the old password until the change" "$(vm "smbclient -L //localhost -U '$GU%$GP1' 2>&1 | grep -q IPC && echo signed-in")" "signed-in"

JG=$(mktemp)
pwg() { local m=$1 p=$2; shift 2; curl -s -b "$JG" -c "$JG" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
check "web sign-in asks for the new password" "$(pwg POST /api/login -d "{\"username\":\"$GU\",\"password\":\"$GP1\"}" | py 'print(d.get("passwordChange"))')" "required"
check "no pairing code meanwhile" "$(pwg POST /api/me/devices/pairing -d "{\"password\":\"$GP1\"}")" '"passwordChange":"required"'
check "no API token meanwhile" "$(pwg POST /api/me/tokens -d "{\"name\":\"gate\",\"scopes\":[\"read\"],\"password\":\"$GP1\"}")" '"passwordChange":"required"'
check "new password chosen on the web" "$(pwg POST /api/me/password -d "{\"current\":\"$GP1\",\"new\":\"$GP2\"}" -o /dev/null -w '%{http_code}')" "200"
check "pairing works again with the new password" "$(pairg -d "{\"username\":\"$GU\",\"password\":\"$GP2\",\"deviceName\":\"Gate laptop\",\"kind\":\"desktop\"}")" '"token":"stdev_'

# Clean up: the account (its devices go with it).
c DELETE "/api/users/$GU?removeHome=1" >/dev/null
check "cleaned up" "$(c GET /api/users | py "print('$GU' in [x['username'] for x in d])")" "False"
rm -f "$JG"
