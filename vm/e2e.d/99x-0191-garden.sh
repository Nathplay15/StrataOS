# shellcheck shell=bash
# Plants and garden (0.19.1): a plant with a photo (and its small copy),
# watering recorded by a family member who looks after it, the next date,
# a journal entry about it; private plants stay private, administrators
# included; the vegetables of the account; an administrator turns the app
# off and on; data kept on the system disk, root only.
section "Plants and garden"

c POST /api/users -d '{"username":"e2egardm","password":"Garden-Pass-2026","role":"user"}' >/dev/null
c POST /api/users -d '{"username":"e2egardo","password":"Garden-Pass-2026","role":"user"}' >/dev/null
c POST /api/groups -d "{\"name\":\"e2egardfam\",\"members\":[\"$USER_NAME\",\"e2egardm\"]}" >/dev/null
GJM=$TMP/jgm GJO=$TMP/jgo
for who in "e2egardm:$GJM" "e2egardo:$GJO"; do
  curl -s -c "${who#*:}" -b "${who#*:}" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"${who%%:*}\",\"password\":\"Garden-Pass-2026\"}" >/dev/null
done
gm() { local me=$1 p=$2; shift 2; curl -s -b "$GJM" -c "$GJM" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
go() { local me=$1 p=$2; shift 2; curl -s -b "$GJO" -c "$GJO" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }

check "app on by default" "$(c GET /api/garden/settings)" '"off":false'
LAST=$(date -d '-10 days' +%F)
GP=$(u POST /api/garden/plants -d "{\"name\":\"Monstera e2e\",\"place\":\"Salon\",\"kind\":\"Monstera\",\"waterEvery\":7,\"waterLast\":\"$LAST\"}" | py 'print(d["id"])')
check "plant created" "${#GP}" "16"
check "watering is late" "$(u GET "/api/garden/plants/$GP" | py 'print(d["due"], d["water"]["next"])')" "['water'] $(date -d '-3 days' +%F)"

# A photo (a real PNG): kept, with a small copy for the lists.
python3 -c "
import zlib,struct
w,h=900,600
raw=b''.join(b'\x00'+bytes([40,160,60])*w for _ in range(h))
ch=lambda t,d: struct.pack('>I',len(d))+t+d+struct.pack('>I',zlib.crc32(t+d)&0xffffffff)
open('$TMP/plant.png','wb').write(b'\x89PNG\r\n\x1a\n'+ch(b'IHDR',struct.pack('>IIBBBBB',w,h,8,2,0,0,0))+ch(b'IDAT',zlib.compress(raw))+ch(b'IEND',b''))"
PH=$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$TMP/plant.png" "$B/api/garden/plants/$GP/photos" | py 'print(d["id"])')
check "photo added" "${#PH}" "16"
check "small copy is a JPEG" "$(curl -s -o /dev/null -w '%{content_type}' -b "$J2" -H 'X-Strata: 1' "$B/api/garden/plants/$GP/photos/$PH?thumb=1")" "image/jpeg"
check "a script is not a photo" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' --data-binary '<svg onload=alert(1)>' "$B/api/garden/plants/$GP/photos")" "not a photo"

# Private: nobody else, administrators included.
check "private: another account does not see it" "$(go GET /api/garden | py 'print(len(d["plants"]))')" "0"
check "private: not even an administrator" "$(c GET /api/garden | py 'print([p["name"] for p in d["plants"] if p["name"]=="Monstera e2e"])')" "[]"
check "private: the photo is refused" "$(curl -s -o /dev/null -w '%{http_code}' -b "$J" -H 'X-Strata: 1' "$B/api/garden/plants/$GP/photos/$PH")" "404"
check "private: watering it is refused" "$(go POST "/api/garden/plants/$GP/done" -d '{"care":"water"}')" "Not found"

# Looked after by the family group.
check "unknown group refused" "$(u PUT "/api/garden/plants/$GP/share" -d '{"groups":["nope-e2e"]}')" "unknown group"
u PUT "/api/garden/plants/$GP/share" -d '{"groups":["e2egardfam"],"edit":true}' >/dev/null
check "member waters it" "$(gm POST "/api/garden/plants/$GP/done" -d '{"care":"water"}' | py 'print(d["water"]["lastBy"], d["due"])')" "e2egardm []"
check "next watering in a week" "$(u GET "/api/garden/plants/$GP" | py 'print(d["water"]["next"])')" "$(date -d '+7 days' +%F)"
check "member cannot delete it" "$(gm DELETE "/api/garden/plants/$GP")" "Only its owner"
check "outside the group: still nothing" "$(go GET /api/garden | py 'print(len(d["plants"]))')" "0"

# Journal.
check "journal entry about the plant" "$(gm POST /api/garden/journal -d "{\"text\":\"Nouvelle feuille <b>\",\"plant\":\"$GP\"}" | py 'print(d["plantName"], d["text"])')" "Monstera e2e Nouvelle feuille <b>"
check "owner reads it" "$(u GET "/api/garden/journal?plant=$GP" | py 'print([e["owner"] for e in d["entries"]])')" "['e2egardm']"
check "outsider does not" "$(go GET /api/garden/journal | py 'print(len(d["entries"]))')" "0"
check "future date refused" "$(u POST /api/garden/journal -d '{"text":"x","date":"2999-01-01"}')" "future"

# The vegetables of the account.
check "vegetables saved" "$(u PUT /api/garden/prefs -d '{"veggies":["tomato","carrot"]}' | py 'print(d["veggies"])')" "['tomato', 'carrot']"

# Turned off by an administrator: hidden for users, kept for later.
check "a user cannot turn it off" "$(u PUT /api/garden/settings -d '{"off":true}')" "error"
c PUT /api/garden/settings -d '{"off":true}' >/dev/null
check "off: refused" "$(u GET /api/garden)" "turned off"
check "off: hidden from the user's menus" "$(u GET /api/ui | py 'print(d.get("appsOff"))')" "['garden']"
check "off: kept for the administrator" "$(c GET /api/ui | py 'print("garden" in (d.get("appsOff") or []))')" "True"
c PUT /api/garden/settings -d '{"off":false}' >/dev/null
check "on again: nothing lost" "$(u GET /api/garden | py 'print([p["name"] for p in d["plants"]])')" "Monstera e2e"
check "data kept on the system disk, root only" "$(vm "sudo stat -c %a /var/lib/strata/garden/garden.json")" "600"

# Cleanup: the plant and its photos go; the member's entry stays with them.
u DELETE "/api/garden/plants/$GP" >/dev/null
check "plant deleted" "$(gm GET /api/garden | py 'print(len(d["plants"]))')" "0"
check "photo file deleted" "$(vm "sudo ls /var/lib/strata/garden/photos/ | grep -c $PH")" "0"
c DELETE /api/groups/e2egardfam >/dev/null
c DELETE /api/users/e2egardm >/dev/null
c DELETE /api/users/e2egardo >/dev/null
