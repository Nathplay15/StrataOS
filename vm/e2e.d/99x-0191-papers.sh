# shellcheck shell=bash
# My papers (0.19.1): a paper added as a PDF is read (its own text), filed
# by its words with its payment date found; a phone scan (JPEG pages) becomes
# a PDF; papers are private (another account and an administrator get 404),
# shared per paper or per category (read only); the search finds words of
# the text; the app can be turned off; a deleted account takes its papers.
section "My papers: add, read, file, share, search"

PJ=$TMP/papers
mkdir -p "$PJ"
# A one-page PDF with real text (offsets of the cross-reference computed).
python3 -I - "$PJ/facture.pdf" <<'PY'
import sys
text = "FACTURE EDF Electricite - Montant TTC 84,20 EUR - A payer avant le 15/01/2031"
content = ("BT /F1 12 Tf 40 780 Td (%s) Tj ET" % text).encode()
objs = [b"<< /Type /Catalog /Pages 2 0 R >>", b"<< /Type /Pages /Count 1 /Kids [3 0 R] >>",
        b"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
        b"<< /Length %d >>\nstream\n" % len(content) + content + b"\nendstream",
        b"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"]
out, offs = b"%PDF-1.4\n", []
for i, o in enumerate(objs):
    offs.append(len(out))
    out += b"%d 0 obj\n" % (i + 1) + o + b"\nendobj\n"
x = len(out)
out += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objs) + 1) + b"".join(b"%010d 00000 n \n" % o for o in offs)
out += b"trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n" % (len(objs) + 1, x)
open(sys.argv[1], "wb").write(out)
PY
echo '/9j/2wCEABALDA4MChAODQ4SERATGCgaGBYWGDEjJR0oOjM9PDkzODdASFxOQERXRTc4UG1RV19iZ2hnPk1xeXBkeFxlZ2MBERISGBUYLxoaL2NCOEJjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY//AAAsIADgAKAEBEQD/xADSAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+v/aAAgBAQAAPwDs6KKKKKKKKKKKKKKKKKKKKKKKKKKKKKKKKKK//9k=' | base64 -d >"$PJ/page.jpg"
printf '<html><script>alert(1)</script></html>' >"$PJ/fake.pdf"
# Multipart uploads (the helpers send JSON).
up() { local jar=$1; shift; curl -s -b "$jar" -c "$jar" -X POST -H 'X-Strata: 1' "$B/api/papers" "$@"; }

P1=$(up "$J2" -F "file=@$PJ/facture.pdf;type=application/pdf" | py 'print(d.get("id",""), d.get("ocr"), d.get("mine"))')
check "PDF added (private, being read)" "$P1" " pending True"
P1=${P1%% *}
PD=""
for _ in $(seq 1 40); do
  PD=$(u GET "/api/papers/$P1" | py 'print(d["ocr"], d["category"], d["due"])')
  case "$PD" in pending*) sleep 3 ;; *) break ;; esac
done
check "its text read, filed in bills, payment date found" "$PD" "done bills 2031-01-15"
check "search finds a word of its text" "$(u GET '/api/papers?q=electricite' | py 'print([p["id"] for p in d["papers"]] == ["'"$P1"'"], "EDF" in d["papers"][0]["snippet"])')" "True True"
check "search without match" "$(u GET '/api/papers?q=passeport' | py 'print(len(d["papers"]))')" "0"
check "file served as PDF, sandboxed" "$(curl -s -D - -o /dev/null -b "$J2" -H 'X-Strata: 1' "$B/api/papers/$P1/file" | tr -d '\r' | grep -iE '^(content-type|content-security-policy):' | tr 'A-Z' 'a-z' | sort | tr '\n' ' ')" "content-security-policy: default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox content-type: application/pdf"

# A scan from a phone: JPEG pages become one PDF.
P2=$(up "$J2" -F "title=Passeport de Lea" -F "page=@$PJ/page.jpg;type=image/jpeg" -F "page=@$PJ/page.jpg;type=image/jpeg" -F "thumb=@$PJ/page.jpg;type=image/jpeg" | py 'print(d.get("id",""), d.get("type"), d.get("pages"), d.get("scan"), d.get("thumb"))')
check "scan saved as a 2-page PDF with its preview" "$P2" " application/pdf 2 True True"
P2=${P2%% *}
check "scan file is a PDF" "$(curl -s -b "$J2" -H 'X-Strata: 1' "$B/api/papers/$P2/file" | head -c 5)" "%PDF-"
check "a web page named .pdf is refused" "$(up "$J2" -F "file=@$PJ/fake.pdf;type=application/pdf")" "PDF, JPEG or PNG only"
check "a page that is not a JPEG is refused" "$(up "$J2" -F "page=@$PJ/fake.pdf;type=image/jpeg")" "not a JPEG"
check "dates set by the owner" "$(u PUT "/api/papers/$P2" -d '{"category":"id","expiry":"2031-03-12","remindDays":90}' | py 'print(d["category"], d["expiry"], d["remindDays"])')" "id 2031-03-12 90"

# Private: an administrator and another account get 404.
c POST /api/users -d '{"username":"e2epapers","password":"Papers-Pass-2026","role":"user"}' >/dev/null
J3=$TMP/papers-j3
curl -s -c "$J3" -b "$J3" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2epapers","password":"Papers-Pass-2026"}' >/dev/null
o() { local m=$1 p=$2; shift 2; curl -s -b "$J3" -c "$J3" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
code() { curl -s -o /dev/null -w '%{http_code}' -b "$1" -X "$2" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$3" -d '{"title":"x"}'; }
check "administrator cannot read, list or delete it" "$(code "$J" GET "/api/papers/$P1") $(code "$J" GET "/api/papers/$P1/file") $(code "$J" DELETE "/api/papers/$P1") $(c GET /api/papers | py 'print(len(d["papers"]))')" "404 404 404 0"
check "another account cannot read or change it" "$(code "$J3" GET "/api/papers/$P1") $(code "$J3" PUT "/api/papers/$P1") $(code "$J3" GET "/api/papers/$P1/text") $(o GET '/api/papers?q=edf' | py 'print(len(d["papers"]))')" "404 404 404 0"

# Shared per paper, read only; then per category.
u PUT "/api/papers/$P1/share" -d '{"users":["e2epapers"],"groups":[]}' >/dev/null
check "shared paper: read, read only" "$(o GET "/api/papers/$P1" | py 'print(d["mine"], d["sharedVia"])') $(code "$J3" PUT "/api/papers/$P1") $(code "$J3" DELETE "/api/papers/$P1")" "False paper 403 403"
check "unknown account refused" "$(u PUT "/api/papers/$P1/share" -d '{"users":["nobody-e2e"]}')" "unknown account"
u PUT "/api/papers/$P1/share" -d '{"users":[],"groups":[]}' >/dev/null
check "made private again" "$(code "$J3" GET "/api/papers/$P1")" "404"
u PUT /api/papers/categories -d '{"id":"id","share":{"users":["e2epapers"],"groups":[]},"keywords":[]}' >/dev/null
check "category shared: its papers only" "$(o GET /api/papers | py 'print(sorted((p["category"], p["sharedVia"]) for p in d["papers"]))')" "[('id', 'category')]"
u PUT /api/papers/categories -d '{"id":"id","share":{"users":[],"groups":[]},"keywords":[]}' >/dev/null

# Turned off by the administrator: refused, and gone from the menus.
c PUT /api/papers/settings -d '{"off":true}' >/dev/null
check "app off: refused, listed in appsOff" "$(code "$J2" GET /api/papers) $(u GET /api/ui | py 'print(d.get("appsOff"))')" "403 ['papers']"
check "settings are for administrators" "$(code "$J2" PUT /api/papers/settings)" "403"
check "folder of the papers on the data volume" "$(c PUT /api/papers/settings -d '{"off":false}' | py 'print(d["dir"].startswith("/srv/strata/"), d["onSystemDisk"])')" "True False"
check "folder readable by root only" "$(vm "sudo stat -c %a $(c GET /api/papers/settings | py 'print(d["dir"])')")" "700"

# A deleted account takes its papers away.
P3=$(curl -s -b "$J3" -c "$J3" -X POST -H 'X-Strata: 1' "$B/api/papers" -F "page=@$PJ/page.jpg;type=image/jpeg" | py 'print(d.get("id",""))')
check "second account adds a paper" "${#P3}" "16"
c DELETE /api/users/e2epapers >/dev/null
check "its papers deleted with it" "$(vm "test -e $(c GET /api/papers/settings | py 'print(d["dir"])')/$P3 && echo left || echo gone")" "gone"
u DELETE "/api/papers/$P1" >/dev/null
u DELETE "/api/papers/$P2" >/dev/null
check "papers deleted" "$(u GET /api/papers | py 'print(len(d["papers"]))')" "0"
