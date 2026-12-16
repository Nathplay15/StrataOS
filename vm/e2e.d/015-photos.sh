# Photos (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Photos"
check "photo tools installed" "$(job "$(c POST /api/system/components/photos/install)")" "success"
vm 'sudo mkdir -p /srv/strata/main/Photos/holidays /srv/strata/tank/media/photos; for i in 1 2; do sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=1600x1200 -frames:v 1 /srv/strata/main/Photos/holidays/img$i.jpg; done; sudo touch -d "2018-05-01 12:00" /srv/strata/main/Photos/holidays/img1.jpg; sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=640x360:duration=3 -pix_fmt yuv420p /srv/strata/main/Photos/holidays/clip.mp4; sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=800x600 -frames:v 1 /srv/strata/tank/media/photos/secret.png'
check "photo folders indexed" "$(job "$(c PUT /api/photos/settings -d '{"folders":["/srv/strata/main/Photos","/srv/strata/tank/media"]}')")" "success"
check "photos and videos listed" "$(c GET /api/photos | py 'print(d["total"], sum(1 for i in d["items"] if i.get("video")))')" "4 1"
check "date of the file kept (2018)" "$(c GET /api/photos | py 'import time; print([time.gmtime(i["date"]).tm_year for i in d["items"] if i["path"].endswith("img1.jpg")])')" "2018"
check "photo thumbnail" "$(curl -s -b "$J" -o /dev/null -w '%{http_code} %{content_type}' "$B/api/photos/thumb?path=/srv/strata/main/Photos/holidays/img2.jpg")" "200 image/jpeg"
check "video thumbnail" "$(curl -s -b "$J" -o /dev/null -w '%{http_code}' "$B/api/photos/thumb?path=/srv/strata/main/Photos/holidays/clip.mp4")" "200"
check "no thumbnail outside the index" "$(curl -s -b "$J" -o /dev/null -w '%{http_code}' "$B/api/photos/thumb?path=/etc/passwd")" "404"
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
check "users see only their shares" "$(u GET /api/photos | py 'print(d["total"], any("secret" in i["path"] for i in d["items"]))')" "3 False"
check "no thumbnail of a forbidden share" "$(curl -s -b "$J2" -o /dev/null -w '%{http_code}' "$B/api/photos/thumb?path=/srv/strata/tank/media/photos/secret.png")" "404"
