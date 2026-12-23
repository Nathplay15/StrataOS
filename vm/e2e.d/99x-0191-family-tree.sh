# shellcheck shell=bash
# 0.19.1: the Family tree app ("Arbre généalogique"). A tree is private to its
# owner (another account, an administrator included, gets 404), shared read
# only or with changes; a person's photos are paths of Photos the editor can
# read, served to the readers through the tree only; a person's memories are
# Journal entries, shown to a reader only when the Journal lets them read it.
# GEDCOM files come in (untrusted: limits, a new private tree) and go out.
# Uses the photos of 015-photos (main/Photos/holidays, tank/media closed to the user).
section "Family tree app (private, shared, photos, Journal memories, GEDCOM)"
F4=$(mktemp)
G4=$(mktemp)
f4() { local m=$1 p=$2; shift 2; curl -s -b "$F4" -c "$F4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"treebob","password":"Tree-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
f4 POST /api/login -d '{"username":"treebob","password":"Tree-Bob-Pass-1"}' >/dev/null
PH=/srv/strata/main/Photos/holidays/img2.jpg

TID=$(u POST /api/familytree/trees -d '{"name":"Famille Martin"}' | py 'print(d["id"])')
check "tree created" "${#TID}" "16"
T=/api/familytree/trees/$TID
LEA=$(u POST "$T/people" -d '{"given":"Léa","surname":"<b>Martin</b>","sex":"F","birth":{"date":{"y":1990,"m":5,"d":4},"place":"Lyon"}}' | py 'print(d["person"])')
check "first person, the tree opens on her" "$(u GET "$T" | py 'print(d["root"] == d["people"][0]["id"], d["people"][0]["surname"])')" "True <b>Martin</b>"
PAUL=$(u POST "$T/people" -d "{\"given\":\"Paul\",\"sex\":\"M\",\"to\":\"$LEA\",\"as\":\"parent\",\"photos\":[\"$PH\"]}" | py 'print(d["person"])')
u POST "$T/people" -d "{\"given\":\"Anne\",\"sex\":\"F\",\"to\":\"$LEA\",\"as\":\"parent\"}" >/dev/null
check "two parents in one family" "$(u GET "$T" | py 'print(len(d["families"]), len(d["families"][0]["partners"]), len(d["families"][0]["children"]))')" "1 2 1"
check "a third parent is refused" "$(u POST "$T/people" -d "{\"given\":\"X\",\"to\":\"$LEA\",\"as\":\"parent\"}" -o /dev/null -w '%{http_code}')" "400"
check "nobody is their own ancestor" "$(u POST "$T/people/$LEA/links" -d "{\"as\":\"child\",\"other\":\"$PAUL\"}" -o /dev/null -w '%{http_code}')" "400"
check "a photo the editor cannot read is refused" "$(u POST "$T/people" -d '{"given":"Y","photos":["/srv/strata/tank/media/photos/secret.png"]}' -o /dev/null -w '%{http_code}')" "404"
check "an impossible date is refused" "$(u POST "$T/people" -d '{"given":"Y","birth":{"date":{"y":1990,"m":2,"d":30}}}' -o /dev/null -w '%{http_code}')" "400"

check "another account cannot read it" "$(f4 GET "$T" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "$T" -o /dev/null -w '%{http_code}')" "404"
check "nor export it" "$(f4 GET "$T/export" -o /dev/null -w '%{http_code}')" "404"
check "nor get a photo through it" "$(f4 GET "$T/people/$PAUL/photo?path=$PH" -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(f4 GET /api/familytree/trees | py 'print(len(d["trees"]))')" "0"

check "unknown account refused" "$(u PUT "$T/share" -d '{"users":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"
check "shared read only" "$(u PUT "$T/share" -d '{"users":["treebob"]}' | py 'print(d["share"]["users"], d["share"].get("edit", False))')" "['treebob'] False"
check "the reader sees it, not its sharing" "$(f4 GET "$T" | py 'print(d["canEdit"], d.get("share"), len(d["people"]))')" "False None 3"
check "the reader gets the photo" "$(f4 GET "$T/people/$PAUL/photo?path=$PH" -o /dev/null -w '%{http_code} %{content_type}')" "200 image/jpeg"
check "but no other photo through it" "$(f4 GET "$T/people/$PAUL/photo?path=/srv/strata/main/Photos/holidays/img1.jpg" -o /dev/null -w '%{http_code}')" "404"
check "read only: no change" "$(f4 POST "$T/people" -d '{"given":"Bob"}' -o /dev/null -w '%{http_code}')" "403"
check "read only: no delete" "$(f4 DELETE "$T" -o /dev/null -w '%{http_code}')" "403"
check "with changes: the reader adds someone" "$(u PUT "$T/share" -d '{"users":["treebob"],"edit":true}' >/dev/null; f4 POST "$T/people" -d "{\"given\":\"Tom\",\"to\":\"$PAUL\",\"as\":\"child\"}" -o /dev/null -w '%{http_code}')" "200"
check "brother joins the family" "$(u GET "$T" | py 'print(len(d["families"]), len(d["families"][0]["children"]))')" "1 2"
check "but cannot share" "$(f4 PUT "$T/share" -d '{}' -o /dev/null -w '%{http_code}')" "403"

# Journal memories: shown only to who may read them.
DAY=$(date -d '1 year ago' +%F)
JID=$(u POST /api/journal/entries -d "{\"title\":\"Mariage de Léa\",\"day\":\"$DAY\"}" | py 'print(d["id"])')
check "a memory is linked" "$(u PUT "$T/people/$LEA" -d "{\"given\":\"Léa\",\"surname\":\"Martin\",\"journal\":[\"$JID\"]}" | py "print([m['title'] for p in d['people'] if p['id']=='$LEA' for m in p['memories']])")" "['Mariage de Léa']"
check "a private memory stays hidden from a reader" "$(f4 GET "$T" | py "print([len(p['memories']) for p in d['people'] if p['id']=='$LEA'])")" "[0]"
check "the reader cannot link it" "$(f4 POST "$T/people" -d "{\"given\":\"Z\",\"journal\":[\"$JID\"]}" -o /dev/null -w '%{http_code}')" "404"
u PUT "/api/journal/entries/$JID/share" -d '{"users":["treebob"]}' >/dev/null
check "shared in the Journal, the reader sees it" "$(f4 GET "$T" | py "print([len(p['memories']) for p in d['people'] if p['id']=='$LEA'])")" "[1]"

# GEDCOM out and in.
check "export (whole tree)" "$(u GET "$T/export" | grep -c -e '^0 HEAD' -e 'Léa /Martin/' -e '^0 TRLR')" "3"
check "export to share hides the living" "$(u GET "$T/export?living=hide" | grep -c 'Léa')" "0"
check "file name of the export" "$(u GET "$T/export" -o /dev/null -D - | grep -ci 'attachment; filename=.Famille Martin.ged')" "1"
printf '0 HEAD\r\n1 CHAR UTF-8\r\n0 @I1@ INDI\r\n1 NAME Jean /Dupont/\r\n1 BIRT\r\n2 DATE ABT 1850\r\n2 PLAC Saint-Étienne\r\n1 OBJE\r\n2 FILE C:\\x.jpg\r\n0 @I2@ INDI\r\n1 NAME Marie /Dupont/\r\n1 FAMC @F1@\r\n0 @F1@ FAM\r\n1 HUSB @I1@\r\n1 CHIL @I2@\r\n0 @S1@ SOUR\r\n0 TRLR\r\n' >"$G4"
IMP=$(curl -s -b "$J2" -c "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$G4" "$B/api/familytree/import?name=Dupont")
check "GEDCOM imported" "$(echo "$IMP" | py 'r=d["report"]; print(r["people"], r["families"], r["media"], r["skipped"] >= 1)')" "2 1 1 True"
GID=$(echo "$IMP" | py 'print(d["tree"]["id"])')
check "imported tree is private" "$(f4 GET "/api/familytree/trees/$GID" -o /dev/null -w '%{http_code}')" "404"
check "imported date" "$(u GET "/api/familytree/trees/$GID" | py 'p=d["people"][0]; print(p["birth"]["date"], p["birth"]["place"])')" "{'q': 'about', 'y': 1850} Saint-Étienne"
check "not a GEDCOM file" "$(printf '<html>x</html>' | curl -s -b "$J2" -X POST -H 'X-Strata: 1' --data-binary @- "$B/api/familytree/import?name=x" -o /dev/null -w '%{http_code}')" "400"
check "too big a file" "$(head -c 17000000 /dev/zero | curl -s -b "$J2" -X POST -H 'X-Strata: 1' --data-binary @- "$B/api/familytree/import?name=x" -o /dev/null -w '%{http_code}')" "400"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/familytree')" "700"

check "turned off by the administrator" "$(c PUT /api/familytree/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/familytree/trees -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "familytree"
c PUT /api/familytree/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/familytree/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its owner" "$(u DELETE "$T" -o /dev/null -w '%{http_code}')" "200"
u DELETE "/api/familytree/trees/$GID" >/dev/null
check "memory kept in the Journal" "$(u GET "/api/journal/entries/$JID" -o /dev/null -w '%{http_code}')" "200"
check "photo kept in Photos" "$(u GET /api/photos | py "print(any(i['path']=='$PH' for i in d['items']))")" "True"
u DELETE "/api/journal/entries/$JID" >/dev/null
c DELETE /api/users/treebob >/dev/null
rm -f "$F4" "$G4"
