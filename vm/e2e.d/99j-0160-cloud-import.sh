# shellcheck shell=bash
# 0.16: Google Photos import from a crafted Takeout archive (two parts,
# JSON sidecars, an album copy, a "../" entry that must be refused, a file
# already there that must not be replaced). Dropbox has unit tests with a
# fake rclone (no real account here).

section "Import from Google Photos (Takeout)"
python3 - "$TMP" <<'PY'
import sys, zipfile, io, tarfile, time
d = sys.argv[1]
with zipfile.ZipFile(d + "/takeout-001.zip", "w") as z:
    z.writestr("Takeout/Google Photos/Photos from 2019/IMG_E2E1.jpg", "photo one")
    z.writestr("Takeout/Google Photos/Photos from 2019/IMG_E2E1.jpg.supplemental-metadata.json", '{"title":"IMG_E2E1.jpg","photoTakenTime":{"timestamp":"1561975200"}}')
    z.writestr("Takeout/Google Photos/Photos from 2019/IMG_E2E2.jpg", "photo two")
    z.writestr("Takeout/Google Photos/Photos from 2019/IMG_E2E2.jpg.json", '{"title":"IMG_E2E2.jpg","photoTakenTime":{"timestamp":"1562000000"}}')
    z.writestr("../../e2e-escape.jpg", "evil")
    z.writestr("Takeout/archive_browser.html", "<html></html>")
buf = io.BytesIO()
with tarfile.open(d + "/takeout-002.tgz", "w:gz") as t:
    for name, body in [("Takeout/Google Photos/Holidays/IMG_E2E1.jpg", b"photo one"),
                       ("Takeout/Google Photos/Holidays/IMG_E2E1.jpg.json", b'{"title":"IMG_E2E1.jpg","photoTakenTime":{"timestamp":"1561975200"}}'),
                       ("Takeout/Google Photos/Holidays/VID_E2E3.mp4", b"video three"),
                       ("Takeout/Google Photos/Holidays/VID_E2E3.mp4.json", b'{"title":"VID_E2E3.mp4","photoTakenTime":{"timestamp":"1609459200"}}')]:
        ti = tarfile.TarInfo(name); ti.size = len(body); ti.mtime = time.time()
        t.addfile(ti, io.BytesIO(body))
    ln = tarfile.TarInfo("Takeout/Google Photos/Holidays/link.jpg"); ln.type = tarfile.SYMTYPE; ln.linkname = "/etc/shadow"
    t.addfile(ln)
PY
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-takeout-src\"}" >/dev/null
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-takeout\"}" >/dev/null
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-takeout/2019\"}" >/dev/null
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-takeout/2019/07\"}" >/dev/null
printf 'mine' > "$TMP/IMG_E2E2.jpg"
curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/IMG_E2E2.jpg" "$B/api/files/upload?path=$P/e2e-takeout/2019/07" >/dev/null
for f in takeout-001.zip takeout-002.tgz; do
  check "Takeout part $f uploaded" "$(curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/$f" "$B/api/files/upload?path=$P/e2e-takeout-src")" '"uploaded":1'
done
check "a non-archive is refused" "$(c POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-takeout/2019/07/IMG_E2E2.jpg\"],\"dest\":\"$P/e2e-takeout\"}")" ".zip or .tgz"
TJ=$(c POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-takeout-src/takeout-001.zip\",\"$P/e2e-takeout-src/takeout-002.tgz\"],\"dest\":\"$P/e2e-takeout\"}")
check "Takeout imported" "$(job "$TJ")" "success"
TID=$(echo "$TJ" | py 'print(d.get("id",""))')
TLOG=$(c GET "/api/jobs/$TID" | py 'print(d.get("log",""))')
check "counts reported" "$TLOG" "Imported: 3 photos and videos"
check "duplicates counted" "$TLOG" "Duplicates skipped: 1"
check "unsafe entries refused" "$TLOG" "entries of the archive were refused"
check "photo sorted by year and month with its date" "$(vm "sudo stat -c %Y $P/e2e-takeout/2019/07/IMG_E2E1.jpg")" "1561975200"
check "video sorted too" "$(vm "sudo test -f $P/e2e-takeout/2021/01/VID_E2E3.mp4 && echo yes")" "yes"
check "existing photo never replaced" "$(vm "sudo cat $P/e2e-takeout/2019/07/IMG_E2E2.jpg")" "mine"
check "the import got another name" "$(vm "sudo cat '$P/e2e-takeout/2019/07/IMG_E2E2 (2).jpg'")" "photo two"
check "the ../ entry did not escape" "$(vm "sudo find /srv/strata -name e2e-escape.jpg | wc -l")" "0"
check "no link extracted" "$(vm "sudo find $P/e2e-takeout -type l | wc -l")" "0"
check "staging folder removed" "$(vm "sudo find $P/e2e-takeout -maxdepth 1 -name '.strata-takeout-*' | wc -l")" "0"
check "second import adds nothing" "$(job "$(c POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-takeout-src/takeout-001.zip\",\"$P/e2e-takeout-src/takeout-002.tgz\"],\"dest\":\"$P/e2e-takeout\"}")"; vm "sudo find $P/e2e-takeout -type f | wc -l")" "4"
check "member import into a folder it cannot write refused" "$(u POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-takeout-src/takeout-001.zip\"],\"dest\":\"/srv/strata/tank/media\"}" -o /dev/null -w '%{http_code}')" "403"
c POST /api/files/delete -d "{\"paths\":[\"$P/e2e-takeout\",\"$P/e2e-takeout-src\"]}" >/dev/null

section "Import from Dropbox (cloud sync import)"
check "an import task is a one-way copy" "$(c POST /api/cloudsync -d '{"name":"e2e dropbox","provider":"dropbox","params":{},"secrets":{"token":"{\"access_token\":\"x\"}"},"localPath":"/srv/strata/main/Photos/e2e-dropbox","remotePath":"Photos","direction":"upload","mirror":true,"import":true,"enabled":true,"cron":""}' | py 'print(d["direction"], d["mirror"], d["import"])')" "download False True"
DID=$(c GET /api/cloudsync | py 'print(next((t["id"] for t in d["tasks"] if t["name"]=="e2e dropbox"), ""))')
[ -n "$DID" ] && c DELETE "/api/cloudsync/$DID" >/dev/null
