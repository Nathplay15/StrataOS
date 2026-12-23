# shellcheck shell=bash
# Music app (0.19.1): the library of two music folders (tags and covers read
# by the sandboxed ffprobe/ffmpeg), every song checked against the share
# permissions (a song of a folder alice cannot open is never listed, played,
# shown or added), favourites per account, playlists private then shared
# (a song the reader cannot open stays hidden and is kept when the reader
# edits), the app turned off (GET /api/ui appsOff), the playlists only in
# the encrypted configuration backup.
section "Music app: library, permissions, player stream, playlists, turned off"

MA=/srv/strata/main/E2EMusic MP=/srv/strata/main/E2EMusicPriv
vm "command -v ffmpeg >/dev/null || sudo apt-get install -y -qq ffmpeg >/dev/null 2>&1
sudo mkdir -p '$MA/Groupe E2E/Album E2E' '$MP/Secret'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=440:duration=3 -metadata title='Chanson e2e' -metadata artist='Groupe E2E' -metadata album='Album E2E' -metadata track=1 '$MA/Groupe E2E/Album E2E/01 - a.mp3'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=550:duration=3 -metadata title='Deuxième e2e' -metadata artist='Groupe E2E' -metadata album='Album E2E' -metadata track=2 '$MA/Groupe E2E/Album E2E/02 - b.mp3'
sudo ffmpeg -v error -y -f lavfi -i testsrc=size=300x300 -frames:v 1 '$MA/Groupe E2E/Album E2E/cover.jpg'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=660:duration=3 -metadata title='Secret e2e' '$MP/Secret/01 - secret.mp3'"
c POST /api/shares -d "{\"name\":\"E2EMusic\",\"path\":\"$MA\",\"smb\":true,\"permissions\":{\"$USER_NAME\":\"ro\"}}" >/dev/null
c POST /api/shares -d "{\"name\":\"E2EMusicPriv\",\"path\":\"$MP\",\"smb\":true,\"permissions\":{}}" >/dev/null
check "music folders chosen" "$(c PUT /api/music/settings -d '{"shares":["E2EMusic","E2EMusicPriv"]}' | py 'print(d["folders"])')" "['E2EMusic', 'E2EMusicPriv']"
for _ in $(seq 1 60); do
  [ "$(c GET /api/music | py 'print(d.get("total", 0) >= 3 and not d["scanning"])')" = True ] && break
  sleep 2
done
check "administrator sees the three songs" "$(c GET /api/music | py 'print(d["count"], len(d["albums"]))')" "3 2"
check "alice sees only the folder she may open" "$(u GET /api/music | py 'print(d["count"], [a["name"] for a in d["albums"]])')" "2 ['Album E2E']"
check "tags read (title, artist, album, number)" "$(u GET '/api/music/tracks?q=chanson' | py 't=d["tracks"][0]; print(t["title"], "|", t["artist"], "|", t["album"], t["track"])')" "Chanson e2e | Groupe E2E | Album E2E 1"
TID=$(u GET '/api/music/tracks?q=chanson' | py 'print(d["tracks"][0]["id"])')
T2=$(u GET '/api/music/tracks?q=deuxieme' | py 'print(d["tracks"][0]["id"] if d["tracks"] else "none")')
SID=$(c GET '/api/music/tracks?q=secret' | py 'print(d["tracks"][0]["id"])')
check "accents ignored in the search" "id length ${#T2}" "id length 16"
check "alice does not find the private song" "$(u GET '/api/music/tracks?q=secret' | py 'print(len(d["tracks"]))')" "0"
check "song streamed to the browser" "$(curl -s -b "$J2" -H 'X-Strata: 1' -H 'Range: bytes=0-99' -D - -o /dev/null "$B/api/music/play/$TID" | tr -d '\r' | grep -iE '^(HTTP|content-type)' | tr '\n' ' ')" "audio/"
check "album cover from the folder picture" "$(curl -s -b "$J2" -H 'X-Strata: 1' -D - -o /dev/null "$B/api/music/cover/$TID" | tr -d '\r' | grep -i '^content-type' | tr '\n' ' ')" "image/jpeg"
rc() {
  local body='{}'
  [ -n "${4:-}" ] && body=$4
  curl -s -o /dev/null -w '%{http_code}' -b "$1" -X "$2" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$3" -d "$body"
}
check "private song: no stream, cover, favourite or playlist for alice" "$(rc "$J2" GET "/api/music/play/$SID") $(rc "$J2" GET "/api/music/cover/$SID") $(rc "$J2" PUT "/api/music/favorites/$SID" '{"on":true}') $(rc "$J2" POST /api/music/playlists "{\"name\":\"x\",\"tracks\":[\"$SID\"]}")" "404 404 404 404"

# Favourites: per account.
check "favourite added" "$(u PUT "/api/music/favorites/$TID" -d '{"on":true}' | py 'print(d["favorite"])')" "True"
check "in alice's favourites" "$(u GET '/api/music/tracks?favorites=1' | py 'print([t["title"] for t in d["tracks"]])')" "['Chanson e2e']"
check "not in the administrator's" "$(c GET '/api/music/tracks?favorites=1' | py 'print(len(d["tracks"]))')" "0"

# Playlists: the administrator's playlist mixes both folders.
PL=$(c POST /api/music/playlists -d "{\"name\":\"Soirée e2e\",\"tracks\":[\"$TID\",\"$SID\"]}" | py 'print(d.get("id",""))')
check "playlist created" "id length ${#PL}" "id length 16"
[ -n "$PL" ] || PL=none
check "private: alice gets not found" "$(rc "$J2" GET "/api/music/playlists/$PL") $(rc "$J2" PUT "/api/music/playlists/$PL" '{"name":"pwned"}') $(rc "$J2" DELETE "/api/music/playlists/$PL") $(rc "$J2" PUT "/api/music/playlists/$PL/share" "{\"users\":[\"$USER_NAME\"]}")" "404 404 404 404"
check "unknown account refused" "$(c PUT "/api/music/playlists/$PL/share" -d '{"users":["nobody-e2e"]}')" "unknown account"
c PUT "/api/music/playlists/$PL/share" -d "{\"users\":[\"$USER_NAME\"],\"edit\":true}" >/dev/null
check "shared: alice hears only her song" "$(u GET "/api/music/playlists/$PL" | py 'print(d["count"], d["hidden"], d["canEdit"], d["mine"], [t["title"] for t in d["tracks"]])')" "1 1 True False ['Chanson e2e']"
check "alice adds a song" "$(u PUT "/api/music/playlists/$PL" -d "{\"add\":[\"$T2\"]}" | py 'print(d["count"])')" "2"
check "the private song is kept for its owner" "$(c GET "/api/music/playlists/$PL" | py 'print(d["count"])')" "3"
check "alice cannot rename, share or delete it" "$(rc "$J2" PUT "/api/music/playlists/$PL" '{"name":"x"}') $(rc "$J2" PUT "/api/music/playlists/$PL/share" '{"users":[]}') $(rc "$J2" DELETE "/api/music/playlists/$PL")" "403 403 403"
check "listed for alice" "$(u GET /api/music/playlists | py 'print([p["name"] for p in d["playlists"]])')" "Soirée e2e"

# In the encrypted configuration backup only.
EXP=$(c POST /api/config/export -d '{"secrets":true,"passphrase":"Music-Backup-2026"}')
check "configuration backup: playlist not in clear" "$(echo "$EXP" | grep -c 'Soirée e2e')" "0"

# Turned off: refused and out of the users' menus; playlists kept.
check "a user cannot change the settings" "$(rc "$J2" PUT /api/music/settings '{"off":true}')" "403"
check "turned off" "$(c PUT /api/music/settings -d '{"off":true}' | py 'print(d["off"], d["playlists"] >= 1)')" "True True"
check "refused while off" "$(rc "$J2" GET /api/music)" "403"
check "out of the users' menus" "$(u GET /api/ui | py 'print("music" in (d.get("appsOff") or []))')" "True"
c PUT /api/music/settings -d '{"off":false}' >/dev/null
check "back on, playlist kept" "$(u GET "/api/music/playlists/$PL" | py 'print(d["name"])')" "Soirée e2e"

# Clean up.
check "playlist deleted by its owner" "$(rc "$J" DELETE "/api/music/playlists/$PL")" "200"
u PUT "/api/music/favorites/$TID" -d '{"on":false}' >/dev/null
c PUT /api/music/settings -d '{"shares":[]}' >/dev/null
c DELETE /api/shares/E2EMusic >/dev/null
c DELETE /api/shares/E2EMusicPriv >/dev/null
vm "sudo rm -rf '$MA' '$MP'"
