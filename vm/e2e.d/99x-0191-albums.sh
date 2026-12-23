# Family albums (0.19.1): an album shared with a person who adds her photos
# and a group that views it; comments, likes, the activity feed; nobody
# outside sees anything; a contributor never adds a photo she cannot read;
# the public link shows a contributor's photos; family albums can be turned
# off. Needs the photos and the user of 015-photos.
section "Family albums"

ALP=/srv/strata/main/Photos/holidays
SECRET=/srv/strata/tank/media/photos/secret.png
JB=$(mktemp) JE=$(mktemp)
b() { local m=$1 p=$2; shift 2; curl -s -b "$JB" -c "$JB" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
e() { local m=$1 p=$2; shift 2; curl -s -b "$JE" -c "$JE" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"e2ebob","fullName":"Bob","password":"Bob-Pass-2026","role":"user"}' >/dev/null
c POST /api/users -d '{"username":"e2eeve","password":"Eve-Pass-2026","role":"user"}' >/dev/null
c POST /api/groups -d '{"name":"e2efam","members":["e2ebob"]}' >/dev/null
b POST /api/login -d '{"username":"e2ebob","password":"Bob-Pass-2026"}' >/dev/null
e POST /api/login -d '{"username":"e2eeve","password":"Eve-Pass-2026"}' >/dev/null
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null

check "family albums on by default" "$(u GET /api/photos/albums/settings)" '"family":true'
check "people and groups to share with" "$(c GET /api/photos/albums/people | py 'print("e2ebob" in [x["name"] for x in d["users"]], "e2efam" in d["groups"])')" "True True"

# The administrator's album: one photo of hers that alice cannot read.
FA=$(c POST /api/photos/albums -d "{\"name\":\"Vacances 2026\",\"items\":[\"$ALP/img1.jpg\",\"$SECRET\"]}" | py 'print(d["id"])')
check "unknown group refused" "$(c PUT /api/photos/albums/$FA/share -d '{"members":[{"name":"nogroup","group":true,"role":"view"}]}')" "unknown group"
check "album shared with alice (add) and a group (view)" "$(c PUT /api/photos/albums/$FA/share -d "{\"members\":[{\"name\":\"$USER_NAME\",\"role\":\"add\"},{\"name\":\"e2efam\",\"group\":true,\"role\":\"view\"}]}" | py 'print(len(d["members"]))')" "2"
check "roles as listed" "$(for f in u b e; do $f GET /api/photos/albums | py "print([a['role'] for a in d if a['id']=='$FA'] or ['none'])"; done | tr '\n' ' ')" "['add'] ['view'] ['none']"

# Contributions: alice adds her photo, not one she cannot read; bob adds nothing.
check "contributor adds her photo" "$(u PUT /api/photos/albums/$FA -d "{\"add\":[\"$ALP/img2.jpg\"]}" -o /dev/null -w '%{http_code}')" "200"
check "contributor cannot add a photo she cannot read" "$(u PUT /api/photos/albums/$FA -d "{\"add\":[\"$SECRET\"]}")" "photo not found"
check "viewer cannot add" "$(b PUT /api/photos/albums/$FA -d "{\"add\":[\"$ALP/img2.jpg\"]}")" "only the owner"
check "contributor cannot rename" "$(u PUT /api/photos/albums/$FA -d '{"name":"Mine"}')" "only the owner"
check "viewer sees the album photos" "$(b GET "/api/photos?album=$FA" | py 'print(d["total"])')" "3"
check "viewer gets an album photo thumbnail" "$(curl -s -b "$JB" -o /dev/null -w '%{http_code}' "$B/api/photos/thumb?path=$ALP/img2.jpg")" "200"
check "outsider: no album photos" "$(e GET "/api/photos?album=$FA")" "album not found"
check "outsider: no thumbnail of an album photo" "$(curl -s -b "$JE" -o /dev/null -w '%{http_code}' "$B/api/photos/thumb?path=$ALP/img2.jpg")" "404"
check "outsider: no comments" "$(e GET /api/photos/albums/$FA/comments)" "album not found"

# Comments and likes; plain text kept as typed.
check "viewer comments a photo" "$(b POST /api/photos/albums/$FA/comments -d "{\"photo\":\"$ALP/img2.jpg\",\"text\":\"<b>Superbe</b> !\"}" | py 'print(d["text"])')" "<b>Superbe</b> !"
check "viewer likes it" "$(b PUT /api/photos/albums/$FA/like -d "{\"photo\":\"$ALP/img2.jpg\",\"on\":true}" | py 'print(d["likes"])')" "1"
check "comment on a photo outside the album refused" "$(b POST /api/photos/albums/$FA/comments -d "{\"photo\":\"$ALP/clip.mp4\",\"text\":\"x\"}")" "photo not found"
check "contributor reads the comment and the like" "$(u GET "/api/photos/albums/$FA/comments?photo=$ALP/img2.jpg" | py 'print(d["comments"][0]["userName"], d["likes"], d["likedBy"])')" "Bob 1 ['Bob']"
CID=$(u GET "/api/photos/albums/$FA/comments?photo=$ALP/img2.jpg" | py 'print(d["comments"][0]["id"])')
check "another member cannot delete it" "$(u DELETE /api/photos/albums/$FA/comments/$CID)" "only its author"

# The activity feed of the owner: what alice and bob did, unread.
check "feed tells the owner" "$(c GET /api/photos/activity | py 'print([(x["kind"], x["albumName"]) for x in d["items"]][:3], d["unread"] >= 3)')" "[('like', 'Vacances 2026'), ('comment', 'Vacances 2026'), ('add', 'Vacances 2026')] True"
check "feed read" "$(c POST /api/photos/activity/read -d '{}' >/dev/null; c GET /api/photos/activity | py 'print(d["unread"])')" "0"
check "outsider's feed is empty" "$(e GET /api/photos/activity | py 'print(len(d["items"]))')" "0"

# A public link of the album shows the contributor's photo too, while she
# can read it.
FL=$(c POST /api/links -d "{\"album\":\"$FA\"}" | py 'print(d["id"])')
check "public link lists the family's photos" "$(curl -s $B/api/s/$FL/files | py 'print(len(d["photos"]))')" "3"
check "contributor's photo downloaded by link" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/s/$FL/download?path=$ALP/img2.jpg")" "200"

# alice leaves the album: her photo goes with her, for everyone.
c PUT /api/photos/albums/$FA/share -d '{"members":[{"name":"e2efam","group":true,"role":"view"}]}' >/dev/null
check "contributor gone: her photo hidden" "$(b GET "/api/photos?album=$FA" | py 'print(d["total"], any(i["path"].endswith("img2.jpg") for i in d["items"]))')" "2 False"
check "contributor gone: no longer reaches the album" "$(u GET "/api/photos?album=$FA")" "album not found"

# Turned off by an administrator: received albums close, the owner keeps hers.
check "family albums turned off" "$(c PUT /api/photos/albums/settings -d '{"family":false}')" '"family":false'
check "off: the group no longer sees it" "$(b GET /api/photos/albums | py "print([a for a in d if a['id']=='$FA'])")" "[]"
check "off: the owner keeps her album" "$(c GET "/api/photos?album=$FA" | py 'print(d["total"])')" "2"
check "a plain user cannot turn them back on" "$(u PUT /api/photos/albums/settings -d '{"family":true}' -o /dev/null -w '%{http_code}')" "403"
c PUT /api/photos/albums/settings -d '{"family":true}' >/dev/null

# Albums travel with the configuration backup.
check "albums in the configuration export" "$(c GET /api/config/export | py "print([a['name'] for a in d['config'].get('albums', []) if a['id']=='$FA'])")" "['Vacances 2026']"

c DELETE /api/photos/albums/$FA >/dev/null
check "deleted album: its link and its feed are gone" "$(curl -s -o /dev/null -w '%{http_code}' $B/api/s/$FL; c GET /api/photos/activity | py "print(' feed', len([x for x in d['items'] if x['album']=='$FA']))")" "410 feed 0"
c DELETE /api/groups/e2efam >/dev/null
c DELETE /api/users/e2ebob >/dev/null
c DELETE /api/users/e2eeve >/dev/null
rm -f "$JB" "$JE"
