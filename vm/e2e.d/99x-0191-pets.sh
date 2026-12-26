# shellcheck shell=bash
# Pets (0.19.1): a pet shared with a group is filled in by another member;
# private pets stay private, administrators included; a treatment given
# moves to its next time; the weight curve keeps one weighing a day; the
# pet-sitter sheet opens without an account through a guest link that
# shows no private data and stops when removed or when the app is off; a
# photo must be a real picture; an administrator turns the app off and on.
section "Pets"

c POST /api/users -d '{"username":"e2epetm","password":"Pets-Pass-2026","role":"user"}' >/dev/null
c POST /api/users -d '{"username":"e2epeto","password":"Pets-Pass-2026","role":"user"}' >/dev/null
c POST /api/groups -d "{\"name\":\"e2epetfam\",\"members\":[\"$USER_NAME\",\"e2epetm\"]}" >/dev/null
JPM=$TMP/jpm JPO=$TMP/jpo
for who in "e2epetm:$JPM" "e2epeto:$JPO"; do
  curl -s -c "${who#*:}" -b "${who#*:}" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d "{\"username\":\"${who%%:*}\",\"password\":\"Pets-Pass-2026\"}" >/dev/null
done
pm() { local me=$1 p=$2; shift 2; curl -s -b "$JPM" -c "$JPM" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
po() { local me=$1 p=$2; shift 2; curl -s -b "$JPO" -c "$JPO" -X "$me" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
TODAY=$(date +%F)

check "app on by default" "$(u GET /api/pets/settings)" '"enabled":true'
PETID=$(u POST /api/pets -d '{"name":"Rex e2e","species":"dog","breed":"Labrador","notes":"secret e2e note","allergies":"poulet","food":{"what":"Croquettes","amount":"300 g","times":["19:00","8:00"]},"sitter":{"instructions":"Promenade à 8 h","contacts":"Alice 06 00 00 00 00"}}' | py 'print(d["id"])')
check "pet created" "${#PETID}" "16"
check "a kind of animal outside the list is refused" "$(u POST /api/pets -d '{"name":"X","species":"dragon"}')" "invalid kind"
check "private: another account does not see it" "$(po GET /api/pets | py 'print(len(d))')" "0"
check "private: not even an administrator" "$(c GET /api/pets | py 'print([p["name"] for p in d if p["name"]=="Rex e2e"])')" "[]"
check "private: reading it directly is refused" "$(po GET "/api/pets/$PETID")" "not found"
u PUT "/api/pets/$PETID" -d '{"share":{"mode":"group","group":"e2epetfam"}}' >/dev/null
check "shared with the group: member sees it" "$(pm GET /api/pets | py 'print([p["name"] for p in d])')" "Rex e2e"
check "outside the group: still nothing" "$(po GET /api/pets | py 'print(len(d))')" "0"
check "outsider cannot write in the record" "$(po POST "/api/pets/$PETID/weights" -d "{\"date\":\"$TODAY\",\"kg\":30}")" "not found"
check "member cannot delete the pet" "$(pm DELETE "/api/pets/$PETID")" "only the owner"
check "member cannot make the guest link" "$(pm POST "/api/pets/$PETID/link" -d '{"days":3}')" "only the owner"

# Health book, filled in by both.
check "vaccine with its booster" "$(u POST "/api/pets/$PETID/vaccines" -d '{"name":"Rage","date":"2026-03-01","next":"2027-03-01"}' | py 'print(d["name"], d["next"])')" "Rage 2027-03-01"
check "a booster before the vaccination is refused" "$(u POST "/api/pets/$PETID/vaccines" -d '{"name":"Rage","date":"2026-03-01","next":"2026-01-01"}')" "after the vaccination"
check "vet visit" "$(pm POST "/api/pets/$PETID/visits" -d '{"date":"2026-02-01","purpose":"Visite e2e","cost":"45 €"}' | py 'print(d["purpose"])')" "Visite e2e"
T=$(u POST "/api/pets/$PETID/treatments" -d "{\"name\":\"Vermifuge\",\"dose\":\"1 cp\",\"repeat\":{\"every\":3,\"unit\":\"month\"},\"next\":\"$TODAY\"}" | py 'print(d["id"])')
check "today's treatment in the member's coming up" "$(pm GET /api/pets/upcoming | py 'print([u["due"]["text"] for u in d if u["petName"]=="Rex e2e"])')" "Vermifuge"
check "given by the member: next time later" "$(pm POST "/api/pets/$PETID/treatments/$T/given" | py 'print(d["last"]==d["next"], d["lastBy"])')" "False e2epetm"
pm POST "/api/pets/$PETID/weights" -d '{"date":"2026-01-01","kg":30.5}' >/dev/null
u POST "/api/pets/$PETID/weights" -d '{"date":"2026-06-01","kg":31}' >/dev/null
u POST "/api/pets/$PETID/weights" -d '{"date":"2026-06-01","kg":31.2}' >/dev/null
check "weight curve: one weighing a day, by date" "$(u GET "/api/pets/$PETID" | py 'print([w["kg"] for w in d["weights"]])')" "[30.5, 31.2]"
check "food: meal times sorted" "$(u GET "/api/pets/$PETID" | py 'print(d["food"]["times"])')" "['08:00', '19:00']"

# Photo: only a real picture.
check "a file that is not a picture is refused" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: image/svg+xml' --data-binary '<svg onload=alert(1)>' "$B/api/pets/$PETID/photo")" "JPEG or PNG"
PNG=$TMP/pet.png
echo 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==' | base64 -d >"$PNG"
check "a PNG is accepted" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: image/png' --data-binary "@$PNG" "$B/api/pets/$PETID/photo")" '"ok":true'
check "photo served as an image" "$(curl -s -o /dev/null -w '%{content_type}' -b "$J2" "$B/api/pets/$PETID/photo")" "image/png"
check "photo refused to an outsider" "$(curl -s -o /dev/null -w '%{http_code}' -b "$JPO" "$B/api/pets/$PETID/photo")" "404"

# Guest link: the sheet without an account, no private data.
TOK=$(u POST "/api/pets/$PETID/link" -d '{"days":3}' | py 'print(d["token"])')
check "guest link made" "$([ ${#TOK} -ge 30 ] && echo ok)" "ok"
check "a member does not see the token" "$(pm GET "/api/pets/$PETID" | py 'print(d["link"].get("token"))')" "None"
SHEET=$(curl -s "$B/api/pet-sheet/$TOK")
check "sheet without an account" "$(echo "$SHEET" | py 'print(d["name"], d["food"]["what"], d["allergies"])')" "Rex e2e Croquettes poulet"
check "sheet: running treatment" "$(echo "$SHEET" | py 'print([t["name"] for t in d["treatments"]])')" "Vermifuge"
check "sheet: no notes, visits nor sharing" "$(echo "$SHEET" | grep -c -e 'secret e2e note' -e 'Visite e2e' -e e2epetm)" "0"
check "sheet photo without an account" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/pet-sheet/$TOK/photo")" "200"
check "the page opens at /pet/<token>" "$(curl -s -o /dev/null -w '%{http_code}' "$B/pet/$TOK")" "200"
# Change the first character to a different one (a token may start with "x").
BAD=$([ "${TOK:0:1}" = x ] && echo y || echo x)${TOK:1}
check "a wrong token is refused" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/pet-sheet/$BAD")" "410"

# Turned off by an administrator: hidden for users, links stop, nothing lost.
check "a user cannot turn it off" "$(u PUT /api/pets/settings -d '{"enabled":false}')" "error"
c PUT /api/pets/settings -d '{"enabled":false}' >/dev/null
check "off: refused" "$(u GET /api/pets)" "turned off"
check "off: the guest link stops" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/pet-sheet/$TOK")" "410"
check "off: hidden from the user's menus" "$(u GET /api/ui | py 'print("pets" in d["appsOff"])')" "True"
c PUT /api/pets/settings -d '{"enabled":true}' >/dev/null
check "on again: nothing lost" "$(u GET /api/pets | py 'print([p["name"] for p in d if p["name"]=="Rex e2e"])')" "Rex e2e"
u DELETE "/api/pets/$PETID/link" >/dev/null
check "link removed: the sheet stops" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/pet-sheet/$TOK")" "410"
check "data kept on the system disk, root only" "$(vm "sudo stat -c %a /var/lib/strata/pets/pets.json")" "600"

# A deleted account takes its pets away; cleanup.
PO=$(po POST /api/pets -d '{"name":"Chat e2e","species":"cat"}' | py 'print(d["id"])')
c DELETE /api/users/e2epeto >/dev/null
check "deleted account: its pet is gone" "$(vm "sudo grep -c 'Chat e2e' /var/lib/strata/pets/pets.json" | tr -d '\r')" "0"
u DELETE "/api/pets/$PETID" >/dev/null
check "pet deleted" "$(pm GET /api/pets | py 'print(len(d))')" "0"
check "its photo deleted" "$(vm "sudo sh -c 'ls /var/lib/strata/pets/photos | grep -c $PETID'" | tr -d '\r')" "0"
c DELETE /api/groups/e2epetfam >/dev/null
c DELETE /api/users/e2epetm >/dev/null
: "$PO"
