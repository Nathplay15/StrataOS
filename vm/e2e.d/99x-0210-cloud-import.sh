# shellcheck shell=bash
# 0.21: cloud import. Google Photos Takeout: a broken part stops the import
# and the folder says so, a good part makes it go on (parts already
# extracted are skipped), the album and the favourites become albums of
# Photos, a description and a place go to an .xmp sidecar, a photo of
# Google's bin is left out, a photo already on the NAS under another name
# is not imported again, "start over" forgets a stopped import. Dropbox:
# the PKCE sign-in address and the refusals (no real Dropbox account here;
# the code exchange has unit tests against a fake token endpoint).

section "Google Photos import: albums, descriptions, resume (0.21)"
python3 - "$TMP" <<'PY'
import sys, zipfile
d = sys.argv[1]
gp = "Takeout/Google Photos/"
with zipfile.ZipFile(d + "/takeout-0210-001.zip", "w") as z:
    z.writestr(gp + "Photos from 2019/IMG_E21.jpg", "photo e21")
    z.writestr(gp + "Photos from 2019/IMG_E22.jpg", "already on the nas")
    z.writestr(gp + "Trip E2E/IMG_E21.jpg", "photo e21")
    z.writestr(gp + "Trip E2E/metadata.json", '{"title":"Trip E2E 0210","description":"Rome"}')
    z.writestr(gp + "Bin/IMG_E29.jpg", "in the bin")
    z.writestr(gp + "Bin/IMG_E29.jpg.json", '{"title":"IMG_E29.jpg","photoTakenTime":{"timestamp":"1561975200"},"trashed":true}')
with zipfile.ZipFile(d + "/takeout-0210-002.zip", "w") as z:
    z.writestr(gp + "Photos from 2019/IMG_E21.jpg.supplemental-metadata.json",
               '{"title":"IMG_E21.jpg","description":"At the Colosseum","photoTakenTime":{"timestamp":"1561975200"},"geoData":{"latitude":41.89,"longitude":12.49},"favorited":true}')
    z.writestr(gp + "Photos from 2019/IMG_E22.jpg.json", '{"title":"IMG_E22.jpg","photoTakenTime":{"timestamp":"1561975200"}}')
    z.writestr(gp + "Trip E2E/IMG_E21.jpg.json", '{"title":"IMG_E21.jpg","photoTakenTime":{"timestamp":"1561975200"}}')
open(d + "/takeout-0210-broken.zip", "wb").write(b"PK this is not a zip")
PY
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-0210-src\"}" >/dev/null
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-0210\"}" >/dev/null
c POST /api/files/mkdir -d "{\"path\":\"$P/e2e-0210/Phone\"}" >/dev/null
printf 'already on the nas' > "$TMP/20190701_120000.jpg"
curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/20190701_120000.jpg" "$B/api/files/upload?path=$P/e2e-0210/Phone" >/dev/null
# The broken part has the name the good second part will have, as after a
# download cut short.
cp "$TMP/takeout-0210-broken.zip" "$TMP/takeout-0210-002-broken.zip"
for f in takeout-0210-001.zip takeout-0210-002-broken.zip; do
  check "Takeout part $f uploaded" "$(curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/$f" "$B/api/files/upload?path=$P/e2e-0210-src")" '"uploaded":1'
done
DEST="$P/e2e-0210"
QDEST=$(python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1]))' "$DEST")
check "a broken part stops the import" "$(job "$(c POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-0210-src/takeout-0210-001.zip\",\"$P/e2e-0210-src/takeout-0210-002-broken.zip\"],\"dest\":\"$DEST\"}")")" "failed"
check "the folder has a stopped import" "$(c GET "/api/migrations/takeout?dest=$QDEST" | py 'print(d["stopped"], d["running"], d["parts"])')" "True False ['takeout-0210-001.zip']"
check "the staging folder is kept" "$(vm "sudo test -f $DEST/.strata-takeout/state.json && echo yes")" "yes"
check "Takeout part 2 uploaded" "$(curl -s -b "$J" -H 'X-Strata: 1' -F "file=@$TMP/takeout-0210-002.zip" "$B/api/files/upload?path=$P/e2e-0210-src")" '"uploaded":1'
TJ=$(c POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-0210-src/takeout-0210-001.zip\",\"$P/e2e-0210-src/takeout-0210-002.zip\"],\"dest\":\"$DEST\"}")
check "the import goes on" "$(job "$TJ")" "success"
TID=$(echo "$TJ" | py 'print(d.get("id",""))')
TLOG=$(c GET "/api/jobs/$TID" | py 'print(d.get("log",""))')
check "part 1 not extracted again" "$TLOG" "Part 1 of 2 already extracted"
check "imported once" "$TLOG" "Imported: 1 photos and videos"
check "bin left out" "$TLOG" "Google Photos' bin: 1"
check "albums made" "$TLOG" "Albums in Photos: 2"
check "photo dated from the sidecar of the other part" "$(vm "sudo stat -c %Y $DEST/2019/07/IMG_E21.jpg")" "1561975200"
check "description kept in the xmp sidecar" "$(vm "sudo cat $DEST/2019/07/IMG_E21.jpg.xmp")" "At the Colosseum"
check "place kept in the xmp sidecar" "$(vm "sudo cat $DEST/2019/07/IMG_E21.jpg.xmp")" "<exif:GPSLatitude>41,53.4"
check "photo already on the NAS not imported again" "$(vm "sudo test -e $DEST/2019/07/IMG_E22.jpg && echo again || echo once")" "once"
check "photo of the bin not imported" "$(vm "sudo find $DEST -name 'IMG_E29*' | wc -l")" "0"
check "staging folder removed after success" "$(vm "sudo test -e $DEST/.strata-takeout && echo left || echo gone")" "gone"
ALBUMS=$(c GET /api/photos/albums)
check "Google Photos album in Photos" "$(echo "$ALBUMS" | py 'print([a["name"] for a in d if a["name"]=="Trip E2E 0210"])')" "['Trip E2E 0210']"
check "favourites album in Photos" "$(echo "$ALBUMS" | py 'print(len([a for a in d if "Google" in a["name"]]))')" "1"
check "no stopped import left" "$(c GET "/api/migrations/takeout?dest=$QDEST" | py 'print(d["stopped"])')" "False"
check "a second import adds no album" "$(job "$(c POST /api/migrations/takeout -d "{\"archives\":[\"$P/e2e-0210-src/takeout-0210-001.zip\",\"$P/e2e-0210-src/takeout-0210-002.zip\"],\"dest\":\"$DEST\"}")"; c GET /api/photos/albums | py 'print(len([a for a in d if a["name"]=="Trip E2E 0210"]))')" "1"
vm "sudo mkdir -p $DEST/.strata-takeout/part-x"
check "start over forgets a stopped import" "$(c DELETE "/api/migrations/takeout?dest=$QDEST" -o /dev/null -w '%{http_code}'; vm "sudo test -e $DEST/.strata-takeout && echo left || echo gone")" "200gone"
check "a member cannot start over in a folder she cannot write" "$(u DELETE "/api/migrations/takeout?dest=$(python3 -c 'import urllib.parse; print(urllib.parse.quote("/srv/strata/fast"))')" -o /dev/null -w '%{http_code}')" "403"
for id in $(c GET /api/photos/albums | py 'print(" ".join(a["id"] for a in d if a["name"]=="Trip E2E 0210" or "Google" in a["name"]))'); do
  c DELETE "/api/photos/albums/$id" >/dev/null
done
c POST /api/files/delete -d "{\"paths\":[\"$DEST\",\"$P/e2e-0210-src\"]}" >/dev/null

section "Dropbox sign-in in the browser (0.21)"
check "no built-in app key: the assistant asks for one" "$(c GET /api/migrations/dropbox | py 'print(d["builtinKey"])')" "False"
check "an app key is required" "$(c POST /api/migrations/dropbox/auth -d '{"appKey":""}' -o /dev/null -w '%{http_code}')" "400"
DA=$(c POST /api/migrations/dropbox/auth -d '{"appKey":"e2eappkey012345"}')
check "PKCE sign-in address" "$(echo "$DA" | py 'import urllib.parse as u; p=u.urlparse(d["url"]); q=u.parse_qs(p.query); print(p.netloc, q["client_id"][0], q["code_challenge_method"][0], q["token_access_type"][0], "redirect_uri" in q)')" "www.dropbox.com e2eappkey012345 S256 offline False"
DS=$(echo "$DA" | py 'print(d["state"])')
check "another account cannot finish the sign-in" "$(u POST /api/migrations/dropbox/token -d "{\"state\":\"$DS\",\"code\":\"abcdefghijkl\"}" -o /dev/null -w '%{http_code}')" "400"
check "a bad code is refused before Dropbox" "$(c POST /api/migrations/dropbox/token -d "{\"state\":\"$DS\",\"code\":\"x y\"}")" "paste the code"
check "an unknown sign-in is refused" "$(c POST /api/migrations/dropbox/token -d '{"state":"nope","code":"abcdefghijkl"}')" "expired"
check "the app key is kept by an import task" "$(c POST /api/cloudsync -d '{"name":"e2e dropbox 0210","provider":"dropbox","params":{"client_id":"e2eappkey012345"},"secrets":{"token":"{\"access_token\":\"x\",\"refresh_token\":\"y\",\"token_type\":\"bearer\"}"},"localPath":"/srv/strata/main/Photos/e2e-dropbox-0210","remotePath":"Photos","direction":"download","import":true,"enabled":true,"cron":""}' | py 'print(d["params"].get("client_id"), d["import"])')" "e2eappkey012345 True"
check "a bad app key is refused" "$(c POST /api/cloudsync -d '{"name":"e2e dropbox bad","provider":"dropbox","params":{"client_id":"bad key"},"secrets":{"token":"{\"access_token\":\"x\"}"},"localPath":"/srv/strata/main/Photos/x","remotePath":"","direction":"download","import":true,"enabled":true,"cron":""}')" "invalid App key"
DID=$(c GET /api/cloudsync | py 'print(next((t["id"] for t in d["tasks"] if t["name"]=="e2e dropbox 0210"), ""))')
[ -n "$DID" ] && c DELETE "/api/cloudsync/$DID" >/dev/null
