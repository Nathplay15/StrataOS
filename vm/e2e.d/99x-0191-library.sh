# shellcheck shell=bash
# 0.19.1: the Home library app. An item is private to the account that
# added it (another account, an administrator included, gets 404), shared
# read only or with editing, saved with a revision (a stale save is
# refused). Its barcode or ISBN is checked and kept as digits; a photo of a
# barcode is read by the NAS. Lending it makes a loan of the Loans app,
# "It is back" returns it. The Open Library lookup is not reached here
# (the test VM may have no Internet): turned off, nothing is asked; the
# lookups themselves are covered by the Go tests (library TestLookup*, api
# TestLibraryLookup). Turned off, the app refuses its API.
section "Home library app (private, shared, barcode, lend through Loans)"
J5=$(mktemp)
l5() { local m=$1 p=$2; shift 2; curl -s -b "$J5" -c "$J5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"libbob","password":"Lib-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
l5 POST /api/login -d '{"username":"libbob","password":"Lib-Bob-Pass-1"}' >/dev/null

BID=$(u POST /api/library -d '{"kind":"book","title":"Le Petit Prince","creators":"Antoine de Saint-Exupéry","code":"978-2-07-061275-8","shelf":"Salon"}' | py 'print(d["id"])')
check "item added" "${#BID}" "16"
check "ISBN kept as digits" "$(u GET "/api/library/$BID" | py 'print(d["code"], d["mine"], d["loan"])')" "9782070612758 True None"
check "an ISBN-10 becomes its ISBN-13" "$(u POST /api/library -d '{"title":"x","code":"2-07-061275-9"}' | py 'print(d["code"])')" "9782070612758"
check "a wrong check digit is refused" "$(u POST /api/library -d '{"title":"x","code":"9782070612759"}' -o /dev/null -w '%{http_code}')" "400"
check "a title is needed" "$(u POST /api/library -d '{"title":"  "}' -o /dev/null -w '%{http_code}')" "400"
for X in $(u GET /api/library | py 'print(" ".join(i["id"] for i in d["items"] if i["title"] == "x"))'); do u DELETE "/api/library/$X" >/dev/null; done
check "another account cannot read it" "$(l5 GET "/api/library/$BID" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/library/$BID" -o /dev/null -w '%{http_code}')" "404"
check "nor lend it" "$(l5 POST "/api/library/$BID/lend" -d '{"person":"x"}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(l5 GET /api/library | py 'print(len(d["items"]))')" "0"

# A photo of a barcode (EAN-13 drawn here as a PNG) is read by the NAS.
python3 -I - "$TMP/ean.png" <<'PYEOF'
import struct, sys, zlib
code = "9782070612758"
L = ["3211", "2221", "2122", "1411", "1132", "1231", "1114", "1312", "1213", "3112"]
par = ["LLLLLL", "LLGLGG", "LLGGLG", "LLGGGL", "LGLLGG", "LGGLLG", "LGGGLL", "LGLGLG", "LGLGGL", "LGGLGL"][int(code[0])]
def runs(w, first_bar):
    out, bar = [], first_bar
    for n in w:
        out += [bar] * int(n)
        bar = not bar
    return out
m = runs("111", True)
for i, ch in enumerate(code[1:7]):
    w = L[int(ch)]
    m += runs(w if par[i] == "L" else w[::-1], False)
m += runs("11111", False)
for ch in code[7:]:
    m += runs(L[int(ch)], True)
m += runs("111", True)
mod, quiet, h = 4, 15, 160
row = [255] * (quiet * mod) + [v for b in m for v in [0 if b else 255] * mod] + [255] * (quiet * mod)
raw = b"".join(b"\x00" + bytes(row) for _ in range(h))
def chunk(t, d):
    return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)
png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", len(row), h, 8, 0, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")
open(sys.argv[1], "wb").write(png)
PYEOF
check "a photo of the barcode is read" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/ean.png" "$B/api/library/scan" | py 'print(d["code"])')" "9782070612758"
printf '<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>' > "$TMP/lib.svg"
check "an SVG is not a cover" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/lib.svg" -o /dev/null -w '%{http_code}' "$B/api/library/$BID/cover")" "400"
check "cover stored" "$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/ean.png" "$B/api/library/$BID/cover" | py 'print(len(d["cover"]) > 0)')" "True"
check "cover served as a JPEG" "$(curl -s -b "$J2" -D - -o /dev/null "$B/api/library/$BID/cover?thumb=1" | tr -d '\r' | grep -i '^content-type:' | tr '\n' ' ')" "image/jpeg"
check "another account cannot see the cover" "$(l5 GET "/api/library/$BID/cover" -o /dev/null -w '%{http_code}')" "404"

check "shared read only" "$(u PUT "/api/library/$BID/share" -d '{"users":["libbob"]}' | py 'print(d["share"]["users"])')" "libbob"
check "the other account sees it" "$(l5 GET "/api/library/$BID" | py 'print(d["title"], d["canEdit"])')" "Le Petit Prince False"
check "read only: cannot lend it" "$(l5 POST "/api/library/$BID/lend" -d '{"person":"x"}' -o /dev/null -w '%{http_code}')" "403"
u PUT "/api/library/$BID/share" -d '{"users":["libbob"],"edit":true}' >/dev/null
REV=$(u GET "/api/library/$BID" | py 'print(d["rev"])')
check "shared with editing: saved" "$(l5 PUT "/api/library/$BID" -d "{\"rev\":$REV,\"kind\":\"book\",\"title\":\"Le Petit Prince\",\"creators\":\"Antoine de Saint-Exupéry\",\"code\":\"9782070612758\",\"shelf\":\"Chambre\"}" | py 'print(d["updatedBy"])')" "libbob"
check "a stale save is refused" "$(u PUT "/api/library/$BID" -d "{\"rev\":$REV,\"title\":\"x\"}" -o /dev/null -w '%{http_code}')" "409"
check "search ignores case and accents" "$(u GET '/api/library?q=CHAMBRE%20exupery' | py 'print(len(d["items"]))')" "1"
check "shelves suggested" "$(u GET /api/library | py 'print(d["shelves"])')" "Chambre"
check "the other account cannot delete it" "$(l5 DELETE "/api/library/$BID" -o /dev/null -w '%{http_code}')" "403"

LTODAY=$(u GET /api/library | py 'print(d["today"])')
LDUE=$(python3 -c "import datetime; print(datetime.date.fromisoformat('$LTODAY') + datetime.timedelta(days=21))")
check "lent" "$(u POST "/api/library/$BID/lend" -d "{\"person\":\"Élise\",\"due\":\"$LDUE\",\"remindDays\":3,\"withSharing\":true}" | py 'print(d["loan"]["person"], d["loan"]["daysLeft"])')" "Élise 21"
LOAN=$(u GET "/api/library/$BID" | py 'print(d["loan"]["id"])')
check "it is a loan of the Loans app, with the cover" "$(u GET "/api/loans/$LOAN" | py 'print(d["what"], d["kind"], d["dir"], len(d["photo"]) > 0)')" "Le Petit Prince book lent True"
check "the other account sees who has it" "$(l5 GET "/api/library/$BID" | py 'print(d["loan"]["person"])')" "Élise"
check "not lent twice" "$(u POST "/api/library/$BID/lend" -d '{"person":"Paul"}' -o /dev/null -w '%{http_code}')" "409"
check "back home" "$(u POST "/api/library/$BID/back" -d '{}' | py 'print(d["loan"])')" "None"
check "the loan is in the history" "$(u GET "/api/loans/$LOAN" | py 'print(d["returned"] == "'"$LTODAY"'")')" "True"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/library')" "700"

check "lookups turned off" "$(c PUT /api/library/settings -d '{"lookup":false}' | py 'print(d["lookup"])')" "False"
check "nothing is looked up" "$(u GET '/api/library/lookup?code=9782070612758' | py 'print(d["found"], d["code"])')" "False 9782070612758"
c PUT /api/library/settings -d '{"lookup":true}' >/dev/null
check "turned off by the administrator" "$(c PUT /api/library/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/library -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "library"
c PUT /api/library/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/library/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"

check "deleted by its owner" "$(u DELETE "/api/library/$BID" -o /dev/null -w '%{http_code}')" "200"
u DELETE "/api/loans/$LOAN" >/dev/null
c DELETE /api/users/libbob >/dev/null
rm -f "$J5" "$TMP/ean.png" "$TMP/lib.svg"
