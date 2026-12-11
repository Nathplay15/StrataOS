# shellcheck shell=bash
# 0.17.1 fixes. App stores: the addresses people paste (a CasaOS archive
# with its store deep inside, an old Portainer list, a ZimaOS store.json or
# its folder), served from the VM itself (no store on the internet is
# contacted), repaired apps, the rejected ones grouped in plain words, the
# key given for an unsigned store, the add keeping the previewed bytes.
# Alerts: told once across a restart and a reinstall, "stop reminding me",
# told again when worse. Seeking in a converted film: the stream restarts
# at the second asked and says where it starts and how long the film is.
section "0.17.1: alternative app stores"
SP=18458
SD=/tmp/e2e-0171
cat > "$TMP/e2e-0171-make.py" <<'EOF'
# Test stores of 99r-0171-stores.sh, written in the folder given.
import json, os, sys, zipfile
out = sys.argv[1]
fixed = """name: e2e-fixed
services:
  web:
    image: traefik/whoami:v1.10
    ports:
      - target: 80
        published: "8196"
        protocol: TCP
    environment:
      ADMIN_PASSWORD: ${E2E_ADMIN_PASSWORD}
      TZ: ${TZ:-Europe/Paris}
    volumes:
      - type: bind
        source: /DATA/AppData/$AppID/data
        target: /data
      - cache:/cache
    deploy:
      replicas: 1
    networks:
      - front
  debug:
    image: busybox:1.36
    profiles: ["debug"]
networks:
  front:
    name: e2e-front
x-casaos:
  main: web
  title:
    en_US: E2E Fixed
  description:
    en_US: Converted with the 0.17.1 repairs.
"""
built = """name: e2e-built
services:
  app:
    build: .
x-casaos:
  main: app
  title:
    en_US: E2E Built
"""
files = """name: e2e-files
services:
  app:
    image: traefik/whoami:v1.10
    env_file: ./app.env
x-casaos:
  main: app
  title:
    en_US: E2E Files
"""
# Like the archive CasaOS itself downloads: the store deep inside.
with zipfile.ZipFile(os.path.join(out, "store.zip"), "w") as z:
    for app, c in (("e2e-fixed", fixed), ("e2e-built", built), ("e2e-files", files)):
        z.writestr(f"store-main/build/sysroot/Apps/{app}/docker-compose.yml", c)
    z.writestr("store-main/README.md", "test store\n")
# An old Portainer list (container templates only: nothing to fetch).
tmpl = {"version": "2", "templates": [
  {"type": 1, "title": "E2E Old", "name": "e2e-old", "description": "Line one.\nLine two.", "image": "traefik/whoami:v1.10",
   "ports": ["8195:80/TCP", "8194:53/UDP"], "volumes": [{"container": "/config", "bind": "/opt/e2e-old/config:ro"}],
   "env": [{"name": "TZ", "label": "Time zone", "default": "UTC"}, {"name": "TZ", "label": "Time zone", "default": "UTC"}]},
]}
open(os.path.join(out, "templates.json"), "w").write(json.dumps(tmpl, indent=1))
# ZimaOS stores: store.json names the store, index.json next to it lists
# the apps (their compose files on an https address the NAS cannot reach
# here: none can be read, which tells the index was found).
for d in ("zima", "zima-noindex"):
    os.makedirs(os.path.join(out, d), exist_ok=True)
    open(os.path.join(out, d, "store.json"), "w").write(json.dumps({"version": 2, "store_id": "e2e", "name": "E2E Zima", "url": "https://192.0.2.10/"}))
open(os.path.join(out, "zima", "index.json"), "w").write(json.dumps({"version": 2, "base_url": "https://127.0.0.1:1", "apps": [
  {"id": "e2e.zima.one", "title": "E2E Zima One", "compose_url": "/apps/e2e.zima.one/docker-compose.yml"}]}))
EOF
vm "rm -rf $SD; mkdir -p $SD/www"
./vm/vm.sh ssh "cat > $SD/make.py" < "$TMP/e2e-0171-make.py" 2>/dev/null
vm "cd $SD && python3 make.py www && cd www && (setsid nohup python3 -m http.server $SP --bind 127.0.0.1 >/dev/null 2>&1 &)"
for _ in $(seq 1 20); do vm "curl -sf http://127.0.0.1:$SP/templates.json >/dev/null" && break; sleep 1; done
SU="http://127.0.0.1:$SP"

ZC=$(c POST /api/apps/sources -d "{\"url\":\"$SU/store.zip\"}")
check "CasaOS archive with its store deep inside: read" "$(echo "$ZC" | py 'c=d["confirm"]; print(c["apps"], sorted(x["id"] for x in c["invalid"]))')" "1 ['e2e-built', 'e2e-files']"
check "rejected apps grouped, in plain words" "$(echo "$ZC" | py 'print(sorted((g["reason"].split(":")[0], g["count"], g["apps"]) for g in d["confirm"]["rejected"]))')" "[('Built from source code on the NAS', 1, ['e2e-built']), ('Read extra files next to the compose file', 1, ['e2e-files'])]"
ZSHA=$(echo "$ZC" | py 'print(d["confirm"]["sha256"])')
check "a key for an unsigned store: said plainly" "$(c POST /api/apps/sources -d "{\"url\":\"$SU/store.zip\",\"publicKey\":\"ed25519:$(python3 -c 'import base64,os; print(base64.b64encode(os.urandom(32)).decode())')\"}")" "this store is not signed"
check "the add keeps the previewed store (same checksum)" "$(c POST /api/apps/sources -d "{\"url\":\"$SU/store.zip\",\"sha256\":\"$ZSHA\"}" | py 'print(d.get("sha256", "")=="'"$ZSHA"'" or d)')" "True"
ZSRC=$(c GET /api/apps/sources | py 'print([s["id"] for s in d if s["url"].endswith("/store.zip")][0])')
check "the source lists its rejected apps" "$(c GET /api/apps/sources | py 'print([sum(g["count"] for g in s["rejected"]) for s in d if s["id"]=="'"$ZSRC"'"])')" "[2]"
check "repaired app: profile, replicas and network name dropped, password asked" "$(c GET /api/apps/community | py 'a=[x for x in d["apps"] if x["id"]=="e2e-fixed"][0]; cmp=a["compose"]; print("debug" in cmp, "replicas" in cmp, "e2e-front" in cmp, [v["type"] for v in a["vars"] if v["key"]=="E2E_ADMIN_PASSWORD"])')" "False False False ['password']"
check "it needs no approval" "$(c POST "/api/apps/community/$ZSRC/e2e-fixed/check" -d '{}' | py 'print(d["required"])')" "{}"
c DELETE "/api/apps/sources/$ZSRC" >/dev/null

check "old Portainer list: UDP in capitals, a :ro bind, a variable twice" "$(c POST /api/apps/sources -d "{\"url\":\"$SU/templates.json\"}" | py 'c=d["confirm"]; print(c["apps"], c["invalid"])')" "1 []"
check "ZimaOS store.json: its index.json read (its compose files are out of reach here)" "$(c POST /api/apps/sources -d "{\"url\":\"$SU/zima/store.json\"}")" "no app of the store could be read"
check "ZimaOS store folder: the same" "$(c POST /api/apps/sources -d "{\"url\":\"$SU/zima/\"}")" "no app of the store could be read"
check "store.json without an index: said plainly" "$(c POST /api/apps/sources -d "{\"url\":\"$SU/zima-noindex/store.json\"}")" "no index.json next to its store.json"
check "nothing saved by the refusals" "$(c GET /api/apps/sources | py 'print([s["url"] for s in d if "'"$SP"'" in s["url"]])')" "[]"
vm "pkill -f 'http.server $SP'; rm -rf $SD"

section "0.17.1: an alert is told once"
# The volume main over a low "full" threshold (50 %): a warning. Then
# nearly full (98 %): an error, told again even after "stop reminding me".
nset() { c GET /api/settings | py "$1; print(json.dumps(d))" | c PUT /api/settings -d @- >/dev/null; }
told() { c GET /api/notifications | py 'print(len([i for i in d["items"] if i["message"].startswith("Volume main is")]))'; }
fill_to() { # fill_to PCT: fills main up to PCT % with a file
  local need
  need=$(c GET /api/storage/volumes | py 'v=[x for x in d if x["name"]=="main"][0]; u=v.get("usage") or v; print(max(0, int(u["total"]*'"$1"'/100) - u["used"]))')
  [ "$need" -gt 0 ] && vm "sudo fallocate -l $need /srv/strata/main/e2e-0171-fill-$1"
}
wait_told() { # wait_told N: until N notifications about main (3 minutes at most)
  for _ in $(seq 1 36); do [ "$(told)" -ge "$1" ] && break; sleep 5; done; told
}
relogin() { wait_api; c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" >/dev/null; }
restart_api() { vm "sudo systemctl restart strata"; relogin; }
seen() { vm 'sudo cat /var/lib/strata/alerts-told.json 2>/dev/null' | py 'print(d["volume-full:main"]["seen"])' 2>/dev/null; }
checked_after() { # checked_after SEEN: until the watcher checked again (3 minutes at most), then the notifications are sent
  for _ in $(seq 1 36); do [ "$(seen)" != "$1" ] && break; sleep 5; done; sleep 5
}
N0=$(told)
nset 'd.update(volumeFullPct=50)'
fill_to 60
restart_api # the watcher checks 30 s after the start
check "a full volume: told once" "$(wait_told $((N0 + 1)))" "$((N0 + 1))"
check "the alert has an id for \"stop reminding me\"" "$(c GET /api/system/overview | py 'print([(a["id"], a.get("known", False)) for a in d["alerts"] if a["message"].startswith("Volume main")])')" "[('volume-full:main', False)]"
check "told in the memory file" "$(vm 'sudo cat /var/lib/strata/alerts-told.json' | py 'print(d["volume-full:main"]["level"])')" "warning"
S=$(seen); restart_api; checked_after "$S"
check "service restarted: not told again" "$(told)" "$((N0 + 1))"
V=$(curl -s "$B/api/setup" | py 'print(d["version"])')
S=$(seen); ./vm/vm.sh deploy "dist/strataos_${V}_amd64.deb" >/dev/null 2>&1
relogin; checked_after "$S"
check "StrataOS reinstalled: not told again" "$(told)" "$((N0 + 1))"
check "stop reminding me" "$(c POST /api/alerts/known -d '{"id":"volume-full:main","known":true}')" '"ok":true'
check "shown as known" "$(c GET /api/system/overview | py 'print([a.get("known") for a in d["alerts"] if a["message"].startswith("Volume main")])')" "[True]"
check "an alert that is not there: refused" "$(c POST /api/alerts/known -d '{"id":"volume-full:nope","known":true}' -w ' %{http_code}' | tr -d '\n')" "never sent\"} 404"
check "members cannot silence alerts" "$(u POST /api/alerts/known -d '{"id":"volume-full:main","known":true}' -o /dev/null -w '%{http_code}')" "403"
fill_to 99
restart_api
check "nearly full (worse): told again, known or not" "$(wait_told $((N0 + 2)))" "$((N0 + 2))"
check "as an error, no longer known" "$(c GET /api/system/overview | py 'print([(a["level"], a.get("known", False)) for a in d["alerts"] if a["message"].startswith("Volume main")])')" "[('error', False)]"
vm "sudo rm -f /srv/strata/main/e2e-0171-fill-60 /srv/strata/main/e2e-0171-fill-99"
nset 'd.update(volumeFullPct=0)'

section "0.17.1: seeking in a converted film"
SK=/srv/strata/main/e2e-0171-seek
vm "sudo mkdir -p $SK && sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=160x120:rate=10:duration=60 -c:v mpeg4 -q:v 10 $SK/film.avi && sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=160x120:rate=10:duration=4 -pix_fmt yuv420p -c:v libx264 $SK/native.mp4"
check "an AVI film is converted while played" "$(c GET "/api/files/probe?path=$SK/film.avi" | py 'print(d["plan"]["mode"], round(d["duration"]))')" "transcode 60"
hdr() { curl -s -m 60 -b "$J" -H 'X-Strata: 1' -D - -o "$TMP/seek.mp4" "$B$1" | tr -d '\r' | grep -i '^x-strata-' | sort | tr '\n' ' '; }
check "the stream says where it starts and how long the film is" "$(hdr "/api/files/play?path=$SK/film.avi&start=40")" "X-Strata-Duration: 60.000 X-Strata-Start: 40.000"
./vm/vm.sh ssh "cat > /tmp/e2e-seek.mp4" < "$TMP/seek.mp4" 2>/dev/null
# 10 frames a second: about 200 frames from 40 s to the end.
check "it starts at that second: 20 s of film left" "$(vm "ffprobe -v error -count_packets -select_streams v:0 -show_entries stream=nb_read_packets -of csv=p=0 /tmp/e2e-seek.mp4; rm -f /tmp/e2e-seek.mp4" | py 'print("about-20s" if 170 <= d <= 215 else d)' 2>/dev/null || echo bad)" "about-20s"
check "a file played as it is: native seeking (Range), no stream headers" "$(curl -s -b "$J" -H 'X-Strata: 1' -r 0-9 -D - -o /dev/null "$B/api/files/play?path=$SK/native.mp4" | tr -d '\r' | grep -ci '^x-strata-'; curl -s -b "$J" -H 'X-Strata: 1' -r 0-9 -o /dev/null -w '%{http_code}' "$B/api/files/play?path=$SK/native.mp4")" "0
206"
vm "sudo rm -rf $SK"
