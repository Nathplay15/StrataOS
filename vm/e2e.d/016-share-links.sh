# Share links (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Share links"
L3=$(mktemp)  # visitor cookie jar
vm "echo hello-link | sudo tee /srv/strata/main/Photos/link.txt >/dev/null; sudo mkdir -p /srv/strata/main/Photos/drop; sudo chown $USER_NAME /srv/strata/main/Photos/drop"
LF=$(u POST /api/links -d '{"path":"/srv/strata/main/Photos/link.txt","download":true,"password":"pass-1234","expiresDays":1,"maxDownloads":1}' | py 'print(d["id"])')
check "link created by a user" "$(u GET /api/links | py 'print([(l["name"], l["password"], "passwordHash" in l) for l in d])')" "('link.txt', True, False)"
check "visitor sees a protected link" "$(curl -s $B/api/s/$LF)" '"unlocked":false'
check "download refused without the password" "$(curl -s -o /dev/null -w '%{http_code}' $B/api/s/$LF/download)" "401"
check "wrong password refused" "$(curl -s -X POST -H 'X-Strata: 1' $B/api/s/$LF/unlock -d '{"password":"nope"}')" "wrong password"
curl -s -c "$L3" -X POST -H 'X-Strata: 1' $B/api/s/$LF/unlock -d '{"password":"pass-1234"}' >/dev/null
check "download with the password" "$(curl -s -b "$L3" $B/api/s/$LF/download)" "hello-link"
check "download limit enforced" "$(curl -s -b "$L3" $B/api/s/$LF/download)" "download limit"
check "forged cookie refused" "$(curl -s -o /dev/null -w '%{http_code}' -b "strata_link_$LF=00" $B/api/s/$LF/files)" "401"
LD=$(u POST /api/links -d '{"path":"/srv/strata/main/Photos/drop","download":false,"upload":true}' | py 'print(d["id"])')
vm "echo one > /tmp/a.txt"; ./vm/vm.sh ssh 'cat /tmp/a.txt' > "$TMP/a.txt" 2>/dev/null
curl -s -X POST -H 'X-Strata: 1' -F "f=@$TMP/a.txt;filename=a.txt" $B/api/s/$LD/upload >/dev/null
# The answer keeps the name sent (a renamed file would reveal what is there); the disk has both.
check "drop box never overwrites" "$(curl -s -X POST -H 'X-Strata: 1' -F "f=@$TMP/a.txt;filename=../../a.txt" $B/api/s/$LD/upload >/dev/null; vm "sudo ls /srv/strata/main/Photos/drop | tr '\\n' '|'")" 'a (2).txt|a.txt|'
check "dropped files owned by the link owner" "$(vm "sudo stat -c %U '/srv/strata/main/Photos/drop/a (2).txt'")" "$USER_NAME"
check "drop box content stays hidden" "$(curl -s $B/api/s/$LD/files)" '"entries":[]'
check "cross-site upload refused" "$(curl -s -o /dev/null -w '%{http_code}' -X POST -H 'Origin: http://evil.example' -F "f=@$TMP/a.txt" $B/api/s/$LD/upload)" "403"
LP=$(u POST /api/links -d '{"path":"/srv/strata/main/Photos/holidays","download":true}' | py 'print(d["id"])')
check "folder listed" "$(curl -s $B/api/s/$LP/files | py 'print(sorted(e["name"] for e in d["entries"]))')" "img1.jpg"
check "no way out of the folder" "$(curl -s "$B/api/s/$LP/download?path=../../../../etc/passwd" | head -c 200)" "file not found"
check "photo thumbnail through the link" "$(curl -s -o /dev/null -w '%{http_code} %{content_type}' "$B/api/s/$LP/thumb?path=img2.jpg&size=s")" "200 image/jpeg"
check "link to a share the user cannot read refused" "$(u POST /api/links -d '{"path":"/srv/strata/tank/media/photos/secret.png","download":true}')" "access denied"
u DELETE /api/links/$LP >/dev/null
check "removed link stops working" "$(curl -s -o /dev/null -w '%{http_code}' $B/api/s/$LP)" "410"
AL=$(u POST /api/photos/albums -d '{"name":"Été 2018","items":["/srv/strata/main/Photos/holidays/img1.jpg","/srv/strata/main/Photos/holidays/img2.jpg"]}' | py 'print(d["id"])')
check "album created" "$(u GET /api/photos/albums | py 'print([(a["name"], a["count"]) for a in d])')" "('Été 2018', 2)"
check "forbidden photo refused in an album" "$(u PUT /api/photos/albums/$AL -d '{"add":["/srv/strata/tank/media/photos/secret.png"]}')" "photo not found"
check "album content" "$(u GET "/api/photos?album=$AL" | py 'print(d["total"])')" "2"
check "photo search" "$(u GET "/api/photos?q=img" | py 'print(d["total"])')" "2"
check "albums are private" "$(c GET "/api/photos?album=$AL")" "album not found"
LA=$(u POST /api/links -d "{\"album\":\"$AL\"}" | py 'print(d["id"])')
check "shared album opened by a visitor" "$(curl -s $B/api/s/$LA | py 'print(d["album"], d["name"])')" "True Été 2018"
check "album photos listed" "$(curl -s $B/api/s/$LA/files | py 'print(len(d["photos"]))')" "2"
check "album photo downloaded" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/s/$LA/download?path=/srv/strata/main/Photos/holidays/img1.jpg")" "200"
check "photo outside the album refused" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/s/$LA/download?path=/srv/strata/main/Photos/holidays/clip.mp4")" "404"
u DELETE /api/photos/albums/$AL >/dev/null
check "deleting the album removes its link" "$(curl -s -o /dev/null -w '%{http_code}' $B/api/s/$LA)" "410"
# A symlink planted in a folder an administrator shared (SFTP, sync) leads nowhere else.
vm "sudo mkdir -p /srv/strata/main/Photos/adm-link; echo inside | sudo tee /srv/strata/main/Photos/adm-link/in.txt >/dev/null; sudo ln -sfn .. /srv/strata/main/Photos/adm-link/up; sudo ln -sfn ../link.txt /srv/strata/main/Photos/adm-link/up.txt"
LX=$(c POST /api/links -d '{"path":"/srv/strata/main/Photos/adm-link","download":true}' | py 'print(d["id"])')
check "admin folder link serves its own files" "$(curl -s "$B/api/s/$LX/download?path=in.txt")" "inside"
check "symlinked folder in an admin link leads nowhere" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/s/$LX/download?path=up/link.txt")" "404"
check "symlinked file in an admin link leads nowhere" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/s/$LX/download?path=up.txt")" "404"
check "symlinked folder in an admin link not listed through" "$(curl -s "$B/api/s/$LX/files?path=up" | head -c 300)" "error"
c DELETE /api/links/$LX >/dev/null
vm "sudo rm -rf /srv/strata/main/Photos/adm-link"
rm -f "$L3"
