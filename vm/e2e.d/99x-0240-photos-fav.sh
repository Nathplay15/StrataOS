# shellcheck shell=bash
# 0.24 favourite photos and videos: a heart per account, kept on the NAS
# (GET/PUT /api/favorites, GET /api/photos?favorites=1). Two accounts:
# alice's favourites never show in the administrator's lists, a file alice
# may not open answers 404, a rename made through the NAS keeps the
# favourite, a deletion drops it. Uses the photo folders and the index of
# 015-photos (holidays/img1.jpg, img2.jpg, clip.mp4 readable by alice;
# tank/media/photos/secret.png closed to her).
section "Photos: favourites per account"
PH=/srv/strata/main/Photos/holidays
SECRET=/srv/strata/tank/media/photos/secret.png
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
fav() { python3 -c "import sys,json; print(sorted(p.rsplit('/',1)[-1] for p in json.load(sys.stdin)['paths']))"; }

check "alice adds two photos and a video" "$(u PUT /api/favorites -d "{\"paths\":[\"$PH/img1.jpg\",\"$PH/img2.jpg\",\"$PH/clip.mp4\"],\"on\":true}" | py 'print(d["changed"])')" "3"
check "alice's favourites" "$(u GET /api/favorites | fav)" "['clip.mp4', 'img1.jpg', 'img2.jpg']"
check "the Favourites view of Photos lists them" "$(u GET '/api/photos?favorites=1' | py 'print(d["total"])')" "3"
check "a file alice may not open: 404" "$(curl -s -b "$J2" -o /dev/null -w '%{http_code}' -X PUT -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/favorites" -d "{\"paths\":[\"$SECRET\"],\"on\":true}")" "404"
check "a file outside the index: 404" "$(curl -s -b "$J2" -o /dev/null -w '%{http_code}' -X PUT -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/favorites" -d '{"paths":["/etc/passwd"],"on":true}')" "404"
check "nothing added by the refused requests" "$(u GET /api/favorites | fav)" "['clip.mp4', 'img1.jpg', 'img2.jpg']"

check "the administrator does not see alice's favourites" "$(c GET /api/favorites | fav)" "[]"
check "nor in her Favourites view" "$(c GET '/api/photos?favorites=1' | py 'print(d["total"])')" "0"
check "the administrator marks her own" "$(c PUT /api/favorites -d "{\"paths\":[\"$SECRET\",\"$PH/img1.jpg\"],\"on\":true}" | fav)" "['img1.jpg', 'secret.png']"
check "alice still has only hers" "$(u GET /api/favorites | fav)" "['clip.mp4', 'img1.jpg', 'img2.jpg']"

check "bulk remove" "$(u PUT /api/favorites -d "{\"paths\":[\"$PH/img2.jpg\",\"$PH/clip.mp4\"],\"on\":false}" | fav)" "['img1.jpg']"
check "the administrator's are untouched" "$(c GET /api/favorites | fav)" "['img1.jpg', 'secret.png']"

# A rename through the NAS keeps the favourite; a deletion drops it.
vm "sudo cp $PH/img2.jpg $PH/fav-a.jpg"
check "reindex (new photo)" "$(job "$(c POST /api/photos/reindex)")" "success"
check "alice marks the new photo" "$(u PUT /api/favorites -d "{\"paths\":[\"$PH/fav-a.jpg\"],\"on\":true}" | fav)" "['fav-a.jpg', 'img1.jpg']"
check "renamed in Files" "$(c POST /api/files/rename -d "{\"from\":\"$PH/fav-a.jpg\",\"to\":\"$PH/fav-b.jpg\"}" -o /dev/null -w '%{http_code}')" "200"
check "reindex (renamed)" "$(job "$(c POST /api/photos/reindex)")" "success"
check "the favourite follows the new name" "$(u GET /api/favorites | fav)" "['fav-b.jpg', 'img1.jpg']"
check "deleted in Files" "$(c POST /api/files/delete -d "{\"paths\":[\"$PH/fav-b.jpg\"]}" -o /dev/null -w '%{http_code}')" "200"
# The same name again is a new file: not a favourite.
vm "sudo cp $PH/img2.jpg $PH/fav-b.jpg"
check "reindex (same name again)" "$(job "$(c POST /api/photos/reindex)")" "success"
check "the deleted favourite is gone" "$(u GET /api/favorites | fav)" "['img1.jpg']"

# Clean up: the photo, alice's and the administrator's favourites.
c POST /api/files/delete -d "{\"paths\":[\"$PH/fav-b.jpg\"]}" >/dev/null
u PUT /api/favorites -d "{\"paths\":[\"$PH/img1.jpg\"],\"on\":false}" >/dev/null
c PUT /api/favorites -d "{\"paths\":[\"$SECRET\",\"$PH/img1.jpg\"],\"on\":false}" >/dev/null
job "$(c POST /api/photos/reindex)" >/dev/null
check "favourites cleaned up" "$(u GET /api/favorites | fav) $(c GET /api/favorites | fav)" "[] []"
