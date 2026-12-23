# shellcheck shell=bash
# 0.19.1, the family TV box: profiles on the TV menu (kids filtered by age
# and apps, PIN, own positions and apps row, screen time settings) as the
# kiosk sees them, and the local person and vehicle detection of the
# surveillance (component "detect": ONNX Runtime from Debian, YOLOX-S model
# checked by SHA-256) on the sample photos of vm/testdata/photos.

section "TV family profiles"
TV=/srv/strata/main/Tv191
check "share the TV account reads" "$(c POST /api/shares -d "{\"name\":\"Tv191\",\"path\":\"$TV\",\"smb\":true,\"permissions\":{\"$USER_NAME\":\"rw\"}}")" '"name":"Tv191"'
vm "sudo sh -c 'printf x > \"$TV/Nightfall (2019).mkv\"'"
c POST /api/cinema/scan >/dev/null
for _ in $(seq 1 30); do [ "$(c GET /api/cinema | py 'print(d["running"])')" = False ] && break; sleep 2; done
vm "sudo sh -c 'test -s /var/lib/strata/hdmi.token || (od -An -tx1 -N32 /dev/urandom | tr -d \" \n\" > /var/lib/strata/hdmi.token; chmod 600 /var/lib/strata/hdmi.token)'"
c PUT /api/system/hdmi -d "{\"account\":\"$USER_NAME\"}" >/dev/null
# The kiosk's calls, from the loopback of the NAS (GET, or a JSON body).
tvg() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1'"; }
tvw() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -X $1 -H 'X-Strata: 1' -H 'Content-Type: application/json' -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$2' -d '$3' -w ' %{http_code}'" | tr -d '\n'; }
NF="$TV/Nightfall (2019).mkv"

check "no profile: the TV shows the account's films to all" "$(tvg /api/tv/profiles | py 'print(d["profiles"], repr(d["active"]))'; tvg /api/cinema | py 'print([i["path"].split("/")[-1] for i in d["items"] if "Tv191/" in i["path"]])')" "[] ''
['Nightfall (2019).mkv']"
check "a PIN of 4 digits only" "$(c POST /api/system/hdmi/profiles -d '{"name":"Papa","pin":"12345"}')" "the PIN must have 4 digits"
check "a kids age between 0 and 17" "$(c POST /api/system/hdmi/profiles -d '{"name":"Léa","kids":true,"maxAge":21}')" "between 0 and 17"
PAPA=$(c POST /api/system/hdmi/profiles -d '{"name":"Papa","avatar":"rocket","color":"blue","pin":"4821","allApps":true}' | py 'print(d["id"])')
LEA=$(c POST /api/system/hdmi/profiles -d '{"name":"Léa","avatar":"cat","color":"pink","kids":true,"maxAge":10,"apps":["youtubekids"],"dailyMinutes":45}' | py 'print(d["id"])')
check "profiles listed, the PIN never shown" "$(c GET /api/system/hdmi/profiles | py 'print([(p["name"], p["kids"], p["pin"], p["minutesLeft"]) for p in d["profiles"]], "pinHash" in json.dumps(d))')" "[('Papa', False, True, -1), ('Léa', True, False, 45)] False"
check "members cannot manage the profiles" "$(u GET /api/system/hdmi/profiles -o /dev/null -w '%{http_code}')" "403"
check "members cannot choose the TV's profile" "$(u POST /api/tv/profile -d "{\"id\":\"$PAPA\",\"pin\":\"4821\"}" -o /dev/null -w '%{http_code}')" "403"
check "the kiosk sees who is watching" "$(tvg /api/tv/profiles | py 'print([(p["name"], p["pin"]) for p in d["profiles"]], repr(d["active"]))')" "[('Papa', True), ('Léa', False)] ''"
check "no position recorded before a profile is chosen" "$(tvw PUT /api/cinema/position "{\"path\":\"$NF\",\"at\":30,\"duration\":3000}")" "choose a profile on the TV first"
check "a wrong PIN is refused" "$(tvw POST /api/tv/profile "{\"id\":\"$PAPA\",\"pin\":\"0000\"}")" "wrong PIN\"} 403"
check "the right PIN opens the profile" "$(tvw POST /api/tv/profile "{\"id\":\"$PAPA\",\"pin\":\"4821\"}")" "\"active\":\"$PAPA\"} 200"
check "Papa sees the film" "$(tvg /api/cinema | py 'print([i["path"].split("/")[-1] for i in d["items"] if "Tv191/" in i["path"]])')" "['Nightfall (2019).mkv']"
check "…and records where he stopped" "$(tvw PUT /api/cinema/position "{\"path\":\"$NF\",\"at\":600,\"duration\":6000}")" " 200"
check "Papa's continue watching" "$(tvg /api/cinema | py "print(round(d['positions']['$NF']['at']))")" "600"
check "the account's own positions are untouched" "$(u GET /api/cinema | py "print('$NF' in d['positions'])")" "False"
check "a kids profile opens without a PIN" "$(tvw POST /api/tv/profile "{\"id\":\"$LEA\"}")" " 200"
check "Léa: no film without an age certification, her own positions" "$(tvg /api/cinema | py 'print([i for i in d["items"] if "Tv191/" in i["path"]], d["positions"], d["maxAge"])')" "[] {} 10"
check "Léa's apps: only hers, no store" "$(tvg /api/tv/apps | py 'print([a["id"] for a in d["row"]], d["store"], d["catalog"])')" "['youtubekids'] False []"
check "the kiosk still cannot change the settings" "$(tvw PUT "/api/system/hdmi/profiles/$LEA" '{"name":"Léa","kids":false}')" " 403"
check "the screen time of the day in the settings" "$(c GET /api/system/hdmi/profiles | py 'print([(p["name"], p["usedMinutes"], p["timeUp"]) for p in d["profiles"]], d["active"] != "")')" "[('Papa', 0, False), ('Léa', 0, False)] True"
check "time given back" "$(c POST "/api/system/hdmi/profiles/$LEA/reset-time" -o /dev/null -w '%{http_code}')" "200"
check "an adult profile with its own apps" "$(c PUT "/api/system/hdmi/profiles/$PAPA" -d '{"name":"Papa","avatar":"rocket","color":"blue","allApps":false,"apps":["arte","youtube"]}' >/dev/null; tvw POST /api/tv/profile "{\"id\":\"$PAPA\",\"pin\":\"4821\"}" >/dev/null; tvg /api/tv/apps | py 'print([a["id"] for a in d["row"]], d["store"])')" "['arte', 'youtube'] True"
check "the PIN was kept by the change" "$(c GET /api/system/hdmi/profiles | py 'print([p["pin"] for p in d["profiles"]])')" "[True, False]"
check "leaving the profile: who is watching? again" "$(tvw POST /api/tv/profile '{"id":""}'; tvg /api/tv/profiles | py 'print(repr(d["active"]))')" "''"
check "deleting the profiles" "$(c DELETE "/api/system/hdmi/profiles/$PAPA" -o /dev/null -w '%{http_code}'; c DELETE "/api/system/hdmi/profiles/$LEA" -o /dev/null -w '%{http_code}'; c GET /api/system/hdmi/profiles | py 'print(d["profiles"])')" "200200[]"
c PUT /api/system/hdmi -d '{"enabled":false,"account":"","remote":[]}' >/dev/null
c DELETE /api/shares/Tv191 >/dev/null
vm "sudo rm -rf /srv/strata/main/Tv191"

section "People and vehicles detection (local)"
check "not installed: the check says so" "$(curl -s -b "$J" -H 'X-Strata: 1' --data-binary @vm/testdata/photos/car.jpg "$B/api/nvr/detection/check")" "detection is not installed"
check "runtime and model installed (checksum)" "$(job "$(c POST /api/system/components/detect/install)")" "success"
check "component listed" "$(c GET /api/system/components | py 'print(d["detect"])')" "True"
check "model in place, pinned" "$(vm 'sha256sum /usr/local/lib/strata/detect/models/object_detection_yolox_2022nov_int8.onnx | cut -c1-16')" "01a3b0f400b30bc1"
check "the surveillance sees the built-in model" "$(c GET /api/nvr | py 'x=d["detection"]; print(x["installed"], x["builtin"], x["hook"], x["modelSize"] > 9000000, d["classifierInstalled"])')" "True True False True True"
seen() { curl -s -b "$J" -H 'X-Strata: 1' --data-binary @"vm/testdata/photos/$1" "$B/api/nvr/detection/check" | py 'print(d["label"], d["notify"])'; }
check "a person notifies" "$(seen obama-portrait.jpg)" "person True"
check "a car notifies" "$(seen car.jpg)" "car True"
check "a dog is labeled" "$(seen dog.jpg)" "dog True"
check "a beach does not notify" "$(seen beach.jpg)" " False"
check "not a JPEG: refused" "$(curl -s -b "$J" -H 'X-Strata: 1' --data-binary 'hello' "$B/api/nvr/detection/check")" "send a JPEG picture"
check "the worker is root-owned, read-only for the sandbox" "$(vm 'stat -c "%U %a" /usr/local/lib/strata/detect/worker/detect.py')" "root 644"
# The worker runs as the sandbox user, niced: seen while a check runs.
( curl -s -b "$J" -H 'X-Strata: 1' --data-binary @vm/testdata/photos/obama-office.jpg "$B/api/nvr/detection/check" >/dev/null & )
W=""
for _ in $(seq 1 40); do W=$(vm "ps -o user:20=,ni=,args= -C python3 | grep '[d]etect.py' | head -1"); [ -n "$W" ] && break; sleep 0.1; done
check "worker runs sandboxed and niced" "$W" "strata-preview        19"
check "members cannot use the detection settings" "$(u PUT /api/nvr/detection -d '{"tvAlerts":true}' -o /dev/null -w '%{http_code}')" "403"
check "alerts on the TV turned on" "$(c PUT /api/nvr/detection -d '{"tvAlerts":true}' | py 'print(d["tvAlerts"])')" "True"
check "test alert without a TV menu: said plainly" "$(c POST /api/nvr/detection/test)" "the TV menu is not running"
check "an old alert picture is not served" "$(c GET /api/tv/alerts/999 -o /dev/null -w '%{http_code}')" "404"
c PUT /api/nvr/detection -d '{"tvAlerts":false}' >/dev/null
check "daemon still running" "$(vm 'systemctl is-active strata')" "active"
