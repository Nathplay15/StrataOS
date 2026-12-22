# shellcheck shell=bash
# Warranties and invoices (0.19.1): the home inventory of a family. An item
# with its photo and invoice, private to its owner (another account and an
# administrator get "not found"), shared read only then with editing, the
# warranty days left, the PDF and spreadsheet exports for the insurance, and
# the app turned off by an administrator (hidden from the menus, API refused).
section "Warranties and invoices: inventory, sharing, export"

WJ=$TMP/jw
c POST /api/users -d '{"username":"e2ewarranty","password":"Warranty-Pass-2026","role":"user"}' >/dev/null
curl -s -c "$WJ" -b "$WJ" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"e2ewarranty","password":"Warranty-Pass-2026"}' >/dev/null
w3() { local m=$1 p=$2; shift 2; curl -s -b "$WJ" -c "$WJ" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
# Raw upload as alice (u's cookie jar).
wup() { curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary "@$2" "$B$1"; }

END=$(vm "date -d '+10 days' +%F")  # the NAS's day
WI=$(u POST /api/warranty -d "{\"name\":\"Lave-linge e2e\",\"room\":\"Buanderie\",\"purchased\":\"2025-06-01\",\"price\":49990,\"currency\":\"EUR\",\"warrantyEnd\":\"$END\",\"serial\":\"E2E-SN-4242\"}" | py 'print(d.get("id",""))')
check "item added" "$(printf %s "$WI" | wc -c)" "16"
check "days left of its warranty" "$(u GET "/api/warranty/$WI" | py 'print(d["daysLeft"], d["mine"])')" "10 True"
check "an item needs a name" "$(u POST /api/warranty -d '{"name":""}')" "give the item a name"
echo '/9j/2wCEABALDA4MChAODQ4SERATGCgaGBYWGDEjJR0oOjM9PDkzODdASFxOQERXRTc4UG1RV19iZ2hnPk1xeXBkeFxlZ2MBERISGBUYLxoaL2NCOEJjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY2NjY//AABEIAAgACAMBIgACEQEDEQH/xAGiAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+gEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoLEQACAQIEBAMEBwUEBAABAncAAQIDEQQFITEGEkFRB2FxEyIygQgUQpGhscEJIzNS8BVictEKFiQ04SXxFxgZGiYnKCkqNTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqCg4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2dri4+Tl5ufo6ery8/T19vf4+fr/2gAMAwEAAhEDEQA/AK1FFFeYe8f/2Q==' | base64 -d >"$TMP/w.jpg"
printf '%%PDF-1.4\n%%%%EOF\n' >"$TMP/w.pdf"
printf '<html><script>alert(1)</script>' >"$TMP/w.html"
check "photo added" "$(wup "/api/warranty/$WI/files?kind=photo&name=face.jpg" "$TMP/w.jpg" | py 'print(d["kind"], d["type"])')" "photo image/jpeg"
check "invoice added" "$(wup "/api/warranty/$WI/files?kind=invoice&name=facture.pdf" "$TMP/w.pdf" | py 'print(d["kind"], d["type"])')" "invoice application/pdf"
check "a page is not a photo" "$(wup "/api/warranty/$WI/files?kind=photo&name=x.jpg" "$TMP/w.html")" "not a photo"
HF=$(wup "/api/warranty/$WI/files?kind=other&name=x.html" "$TMP/w.html" | py 'print(d["id"])')
check "an HTML file is only downloaded" "$(u GET "/api/warranty/$WI/files/$HF" -D - -o /dev/null | tr -d '\r' | grep -iE '^content-(type|disposition)' | sort | tr '\n' ' ')" "Content-Disposition: attachment"
PH=$(u GET "/api/warranty/$WI" | py 'print(d["cover"])')
check "small copy of the photo" "$(u GET "/api/warranty/$WI/files/$PH?thumb=1" -o /dev/null -w '%{http_code} %{content_type}')" "200 image/jpeg"

# Private: neither another account nor an administrator sees it.
check "another account: not found" "$(w3 GET "/api/warranty/$WI" -o /dev/null -w '%{http_code}')" "404"
check "an administrator: not found" "$(c GET "/api/warranty/$WI" -o /dev/null -w '%{http_code}')" "404"
check "nor its photo" "$(c GET "/api/warranty/$WI/files/$PH" -o /dev/null -w '%{http_code}')" "404"
check "nor in their list or export" "$(w3 GET /api/warranty | py 'print(len(d["items"]))'; w3 GET /api/warranty/export.csv | grep -c E2E-SN-4242)" "0
0"

# Shared read only, then with editing.
check "shared with an account" "$(u PUT "/api/warranty/$WI/share" -d '{"users":["e2ewarranty"]}' | py 'print(d["shared"])')" "True"
check "they see it, read only" "$(w3 GET "/api/warranty/$WI" | py 'print(d["canEdit"], d["share"]["users"])')" "False []"
check "they cannot change it" "$(w3 PUT "/api/warranty/$WI" -d '{"room":"Cave"}' -o /dev/null -w '%{http_code}')" "403"
u PUT "/api/warranty/$WI/share" -d '{"users":["e2ewarranty"],"edit":true}' >/dev/null
check "with editing they change it" "$(w3 PUT "/api/warranty/$WI" -d '{"room":"Cave"}' | py 'print(d["room"], d["updatedBy"])')" "Cave e2ewarranty"
check "but not delete it" "$(w3 DELETE "/api/warranty/$WI" -o /dev/null -w '%{http_code}')" "403"

# Exports for the insurance.
check "PDF with the photo" "$(u GET "/api/warranty/export.pdf?lang=fr" -o "$TMP/w-out.pdf" -w '%{http_code} %{content_type}'; echo; head -c 8 "$TMP/w-out.pdf"; grep -aq DCTDecode "$TMP/w-out.pdf" && echo " photo")" "200 application/pdf
%PDF-1.4 photo"
check "spreadsheet with the serial number and price" "$(u GET /api/warranty/export.csv | grep E2E-SN-4242 | cut -d, -f4,7,8)" "E2E-SN-4242,499.90,EUR"
check "export of one room" "$(u GET '/api/warranty/export.csv?room=Salon' | grep -c E2E-SN-4242)" "0"

# Turned off by an administrator: out of the menus, API refused; back on.
c PUT /api/warranty/settings -d '{"off":true}' >/dev/null
check "app off: in appsOff" "$(u GET /api/ui | py 'print(d.get("appsOff"))')" "['warranty']"
check "app off: API refused" "$(u GET /api/warranty -o /dev/null -w '%{http_code}')" "403"
check "settings for administrators only" "$(u PUT /api/warranty/settings -d '{"off":false}' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/warranty/settings -d '{"off":false}' >/dev/null
check "app on again" "$(u GET /api/warranty | py 'print(len(d["items"]) >= 1)')" "True"

# Clean up: the owner deletes; the account goes.
check "owner deletes the item" "$(u DELETE "/api/warranty/$WI" -o /dev/null -w '%{http_code}')" "200"
check "gone for the share too" "$(w3 GET "/api/warranty/$WI" -o /dev/null -w '%{http_code}')" "404"
c DELETE /api/users/e2ewarranty >/dev/null
