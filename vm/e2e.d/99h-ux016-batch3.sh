# shellcheck shell=bash
# ux/016 batch 3: the remaining confusing and cosmetic findings (sourced by
# vm/e2e-test.sh or vm/e2e-section.sh).

section "Uploads picked up by the video library and Photos"
# The smoke run has no photo folder yet: choosing one installs the picture
# tools by itself (no "Install" button any more), then indexes.
PF_OLD=$(c GET /api/photos | py 'print(json.dumps(d.get("folders") or []))')
if [ "$PF_OLD" = "[]" ]; then
  check "first photo folder: tools installed, then indexed" "$(job "$(c PUT /api/photos/settings -d "{\"folders\":[\"$P\"]}")")" "success"
  check "picture tools present" "$(c GET /api/photos | py 'print(d["installed"], d["preparing"])')" "True False"
fi
vm 'sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=320x240 -frames:v 1 /tmp/e2e-upload.jpg' && vm 'cat /tmp/e2e-upload.jpg' > "$TMP/e2e-upload.jpg"
printf 'x' > "$TMP/film.mkv"
check "photo uploaded" "$(curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/e2e-upload.jpg;filename=e2e-upload-b3.jpg" "$B/api/files/upload?path=$P&keep=1")" '"uploaded":1'
check "video uploaded" "$(curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/film.mkv;filename=E2E Upload Film (2001).mkv" "$B/api/files/upload?path=$P")" '"uploaded":1'
for _ in $(seq 1 45); do
  c GET '/api/photos?limit=1000' | grep -q e2e-upload-b3.jpg && c GET /api/cinema | grep -q 'E2E Upload Film' && break
  sleep 2
done
check "photo indexed after the upload" "$(c GET '/api/photos?limit=1000' | py 'print(any(i["path"].endswith("/e2e-upload-b3.jpg") for i in d["items"]))')" "True"
check "video in the library after the upload" "$(c GET /api/cinema | py 'print(any("E2E Upload Film" in i["path"] for i in d["items"]))')" "True"
check "upload left the file as sent" "$(vm "sudo cat '$P/E2E Upload Film (2001).mkv'")" "x"
check "import folders named by their share" "$(c GET /api/photos | py 'print([f["name"] for f in d["importTo"]], any(f["name"].startswith("/") for f in d["importTo"]))')" "False"
check "user import folders" "$(u GET /api/photos | py 'print("importTo" in d)')" "True"
c POST /api/files/delete -d "{\"paths\":[\"$P/e2e-upload-b3.jpg\",\"$P/E2E Upload Film (2001).mkv\"]}" >/dev/null
[ "$PF_OLD" = "[]" ] && c PUT /api/photos/settings -d '{"folders":[]}' >/dev/null

section "First backup"
check "backup onto its own disks refused" "$(c POST /api/backups -d '{"name":"b3 same","kind":"rsync","sources":["/srv/strata/main/Photos"],"destType":"local","destPath":"/srv/strata/main/b3-copy","cron":"","enabled":true}')" "same disks as Photos"
check "same disks also refused by the test" "$(c POST /api/backups/test -d '{"name":"b3 same","kind":"rsync","sources":["/srv/strata/main/Photos"],"destType":"local","destPath":"/srv/strata/main/b3-copy"}')" "same disks"
B3OK=$(c POST /api/backups -d '{"name":"b3 other volume","kind":"rsync","sources":["/srv/strata/main/Photos"],"destType":"local","destPath":"/srv/strata/fast/b3-copy","cron":"","enabled":false}' | py 'print(d.get("id",""))')
check "backup onto another volume accepted" "$([ -n "$B3OK" ] && echo created)" "created"
[ -n "$B3OK" ] && c DELETE "/api/backups/$B3OK" >/dev/null
check "USB disks listed for the backup" "$(c GET /api/backups/sources | py 'print(type(d.get("usb")).__name__)')" "list"

section "Shared folders"
check "share name with an accent" "$(c POST /api/shares -d '{"name":"Vidéos b3","path":"/srv/strata/main/Vidéos b3","smb":true,"browseable":true,"recycleBin":true,"permissions":{"admin":"rw"}}' -o /dev/null -w '%{http_code}')" "200"
check "accented share served by Samba" "$(vm 'sudo testparm -s 2>/dev/null | grep -c "^\[Vidéos b3\]"')" "1"
check "share name rule said" "$(c POST /api/shares -d '{"name":"Mes photos!","path":"/srv/strata/main/x","smb":true,"permissions":{}}')" "up to 63 letters"
check "only the people picked" "$(vm "sudo getfacl -p '/srv/strata/main/Vidéos b3' 2>/dev/null | grep -E '^(group|user:alice)' | tr '\n' ' '")" "group::---"
c DELETE "/api/shares/$(python3 -c 'import urllib.parse;print(urllib.parse.quote("Vidéos b3"))')" >/dev/null

section "Users"
check "login name rule said" "$(c POST /api/users -d '{"username":"alice martin","fullName":"Alice Martin","password":"Alice-Pass-1","role":"user","groups":[]}')" "no spaces"
check "backup sources named by kind and name" "$(c GET /api/backups/sources | py 'print([(f["kind"], f["name"]) for f in d["folders"] if f["path"]=="/srv/strata/main/Photos"])')" "('share', 'Photos')"
