# shellcheck shell=bash
# 0.23 new layout, Videos and Music (B9b): the Music app lists the genres
# and the folders of the songs each account may read, and the songs of one
# genre or one folder (a private folder stays hidden, also by its path);
# the Videos and Music apps share the new side-menu frame, served in the
# interface (the browser itself is not driven here).
section "Videos and Music: genres, folders, new layout"

MG=/srv/strata/main/E2EGenres MGP=/srv/strata/main/E2EGenresPriv
py_q() { python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$1"; }
vm "command -v ffmpeg >/dev/null || sudo apt-get install -y -qq ffmpeg >/dev/null 2>&1
sudo mkdir -p '$MG/Band/Jazz album' '$MG/Band/Rock album' '$MGP/Hidden'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=440:duration=2 -metadata title='Jazz one' -metadata artist='Band' -metadata album='Jazz album' -metadata genre='Jazz' '$MG/Band/Jazz album/01.mp3'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=480:duration=2 -metadata title='Jazz two' -metadata artist='Band' -metadata album='Jazz album' -metadata genre='jazz' '$MG/Band/Jazz album/02.mp3'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=520:duration=2 -metadata title='Rock one' -metadata artist='Band' -metadata album='Rock album' -metadata genre='Rock' '$MG/Band/Rock album/01.mp3'
sudo ffmpeg -v error -y -f lavfi -i sine=frequency=560:duration=2 -metadata title='Hidden one' -metadata genre='Secretgenre' '$MGP/Hidden/01.mp3'"
c POST /api/shares -d "{\"name\":\"E2EGenres\",\"path\":\"$MG\",\"smb\":true,\"permissions\":{\"$USER_NAME\":\"ro\"}}" >/dev/null
c POST /api/shares -d "{\"name\":\"E2EGenresPriv\",\"path\":\"$MGP\",\"smb\":true,\"permissions\":{}}" >/dev/null
OLDSHARES=$(c GET /api/music/settings | py 'import json; print(json.dumps(d["shares"]))')
c PUT /api/music/settings -d '{"shares":["E2EGenres","E2EGenresPriv"]}' >/dev/null
for _ in $(seq 1 60); do
  [ "$(c GET /api/music | py 'print(d.get("total", 0) >= 4 and not d["scanning"])')" = True ] && break
  sleep 2
done
check "genres grouped (case ignored), with their songs" "$(c GET /api/music | py 'print(sorted((g["name"].lower(), g["tracks"]) for g in d["genres"]))')" "[('jazz', 2), ('rock', 1), ('secretgenre', 1)]"
check "alice: no genre of the private folder" "$(u GET /api/music | py 'print(sorted(g["name"].lower() for g in d["genres"]))')" "['jazz', 'rock']"
check "alice: the folders she may open" "$(u GET /api/music | py 'print(sorted((x["path"].split("/")[-1], x["tracks"]) for x in d["dirs"]))')" "[('Jazz album', 2), ('Rock album', 1)]"
check "songs of a genre" "$(u GET '/api/music/tracks?genre=JAZZ' | py 'print(sorted(t["title"] for t in d["tracks"]))')" "['Jazz one', 'Jazz two']"
check "songs of a folder" "$(u GET "/api/music/tracks?dir=$(py_q "$MG/Band/Rock album")" | py 'print([t["title"] for t in d["tracks"]])')" "['Rock one']"
check "alice: a private folder by its path gives nothing" "$(u GET "/api/music/tracks?dir=$(py_q "$MGP/Hidden")" | py 'print(len(d["tracks"]))') $(u GET '/api/music/tracks?genre=Secretgenre' | py 'print(len(d["tracks"]))')" "0 0"

# The frame of the two apps is in the interface served by the NAS.
JS=$(curl -sk "$B/" | grep -o '/assets/[^"]*\.js' | head -n1)
SHELL=0
for f in $(curl -sk "$B$JS" | grep -o '[A-Za-z0-9_.-]*\.js' | sort -u | head -n 400) "${JS##*/}"; do
  if curl -sk "$B/assets/$f" | grep -q 'data-media-shell'; then SHELL=1; break; fi
done
check "the new frame of Videos and Music is served" "$SHELL" "1"

c PUT /api/music/settings -d "{\"shares\":$OLDSHARES}" >/dev/null
c DELETE /api/shares/E2EGenres >/dev/null
c DELETE /api/shares/E2EGenresPriv >/dev/null
vm "sudo rm -rf '$MG' '$MGP'"
