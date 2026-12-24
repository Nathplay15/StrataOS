# shellcheck shell=bash
# 0.21, real local detection of the surveillance: alert rules by camera,
# zone and hours ("someone at the door between 22:00 and 07:00") checked
# with the sample photos of vm/testdata/photos, the light (CPU-limited)
# mode, and the opt-in face recognition (component "faces": YuNet and SFace
# checked by SHA-256): taught from a photo, named, recognized, a camera's
# faces deleted when it is turned off, every face deleted when turned off,
# and with the component's uninstall. No real camera is needed: the check
# endpoint runs the same analysis as a movement event.

section "Local detection: alert rules, light mode, faces (0.21)"
pic() { curl -s -b "$J" -H 'X-Strata: 1' --data-binary @"vm/testdata/photos/$1" "$B$2"; }
check "detection installed (checksum)" "$(job "$(c POST /api/system/components/detect/install)")" "success"
c PUT /api/nvr/faces -d '{"enabled":false}' >/dev/null
check "faces: not installed, refused" "$(vm 'sudo rm -rf /usr/local/lib/strata/detect/faces'; c PUT /api/nvr/faces -d '{"enabled":true}')" "face recognition is not installed"
CAM=$(c POST /api/nvr/cameras -d '{"name":"E2E porte","url":"rtsp://192.0.2.10:554/s","enabled":false,"motion":true,"keepDays":1}')
CID=$(echo "$CAM" | py 'print(d["id"])')
check "camera added (not recorded)" "$([ -n "$CID" ] && echo yes)" "yes"

# Alert rules.
check "rule with an unknown object refused" "$(c PUT /api/nvr/detection/rules -d '{"rules":[{"enabled":true,"objects":["unicorn"]}]}')" "unknown object"
check "zones without a camera refused" "$(c PUT /api/nvr/detection/rules -d '{"rules":[{"enabled":true,"objects":["person"],"zones":"[{\"x\":0,\"y\":0,\"w\":1,\"h\":1}]"}]}')" "zones need one camera"
check "one hour only refused" "$(c PUT /api/nvr/detection/rules -d '{"rules":[{"enabled":true,"objects":["person"],"from":"22:00"}]}')" "give both hours"
check "members cannot change the rules" "$(u PUT /api/nvr/detection/rules -d '{"rules":[]}' -o /dev/null -w '%{http_code}')" "403"
RULE='{"name":"Someone at the door","enabled":true,"camera":"'$CID'","objects":["person"],"zones":"[{\"x\":0,\"y\":0,\"w\":1,\"h\":1}]","from":"22:00","to":"7:00"}'
check "night rule saved, hours normalized" "$(c PUT /api/nvr/detection/rules -d "{\"rules\":[$RULE]}" | py 'r=d["rules"][0]; print(r["from"], r["to"], len(r["id"]) > 0)')" "22:00 07:00 True"
alert() { pic "$1" "/api/nvr/detection/check?camera=$CID&at=$2" | py 'print(d["notify"], d["subject"], "|", d["message"])'; }
check "a person at the door at night: the rule's title" "$(alert obama-portrait.jpg 23:30)" "True Someone at the door | Someone in front of camera E2E porte"
check "after midnight: still the night" "$(alert obama-portrait.jpg 03:00)" "True Someone at the door"
check "in the day: no alert" "$(alert obama-portrait.jpg 12:00)" "False"
check "a car at night: not this rule" "$(alert car.jpg 23:30)" "False"
check "a beach: nothing" "$(alert beach.jpg 23:30)" "False"
check "objects come with their box" "$(pic car.jpg "/api/nvr/detection/check" | py 'o=d["objects"][0]; b=o["box"]; print(o["label"], 0 < b["w"] <= 1 and 0 < b["h"] <= 1)')" "car True"
check "a camera without rules: every person" "$(pic obama-portrait.jpg "/api/nvr/detection/check?at=12:00" | py 'print(d["notify"], d["subject"])')" "True Person detected"
check "invalid hour refused" "$(pic car.jpg "/api/nvr/detection/check?at=25:00")" "invalid time"

# CPU limits.
check "light mode: one thread" "$(c PUT /api/nvr/detection -d '{"light":true}' | py 'print(d["light"], d["threads"], d["cpus"] >= 1)')" "True 1 True"
check "TV setting untouched by the light mode" "$(c GET /api/nvr | py 'print(d["detection"]["tvAlerts"])')" "False"
c PUT /api/nvr/detection -d '{"light":false}' >/dev/null

# Face recognition: installed from the interface, opt-in.
check "face models installed (checksum)" "$(job "$(c POST /api/system/components/faces/install)")" "success"
check "SFace model in place, pinned" "$(vm 'sha256sum /usr/local/lib/strata/detect/faces/face_recognition_sface_2021dec.onnx | cut -c1-16')" "0ba9fbfa01b5270c"
check "component listed" "$(c GET /api/system/components | py 'print(d["faces"])')" "True"
check "still off after the install" "$(c GET /api/nvr/faces | py 'print(d["installed"], d["enabled"], d["people"], d["unknown"])')" "True False [] []"
check "a camera cannot be turned on first" "$(c PUT "/api/nvr/faces/cameras/$CID" -d '{"faces":true}')" "turn face recognition on first"
check "members cannot turn it on" "$(u PUT /api/nvr/faces -d '{"enabled":true}' -o /dev/null -w '%{http_code}')" "403"
check "turned on" "$(c PUT /api/nvr/faces -d '{"enabled":true}')" '"ok":true'
check "camera turned on" "$(c PUT "/api/nvr/faces/cameras/$CID" -d '{"faces":true}')" '"ok":true'
check "an unknown face at the door" "$(pic obama-portrait.jpg "/api/nvr/detection/check?camera=$CID&at=23:30" | py 'print(d["faces"] >= 1, d["unknown"], "|", d["message"])')" "True 1 | Someone unknown in front of camera E2E porte"
check "a check learns nothing" "$(c GET /api/nvr/faces | py 'print(len(d["unknown"]))')" "0"
TAUGHT=$(pic obama-portrait.jpg /api/nvr/faces/photo)
FID=$(echo "$TAUGHT" | py 'print(d["unknown"][0])')
check "taught from a photo" "$(c GET /api/nvr/faces | py 'print([(u["camera"], u["count"]) for u in d["unknown"]])')" "[('photo', 1)]"
check "its small picture is a JPEG" "$(curl -s -b "$J" "$B/api/nvr/faces/$FID/picture" | od -An -tx1 -N2 | tr -d ' \n')" "ffd8"
check "members cannot see the faces" "$(curl -s -b "$J2" -o /dev/null -w '%{http_code}' "$B/api/nvr/faces/$FID/picture")" "403"
check "a photo without a face refused" "$(pic beach.jpg /api/nvr/faces/photo)" "no face found"
check "named" "$(c POST "/api/nvr/faces/$FID/name" -d '{"name":"Barack"}' | py 'print(len(d["id"]))')" "16"
check "recognized on another photo" "$(pic obama-desk.jpg "/api/nvr/detection/check?camera=$CID&at=23:30" | py 'print(d["known"], "|", d["message"])')" "['Barack'] | Barack in front of camera E2E porte"
check "someone else is not him" "$(pic biden-portrait.jpg "/api/nvr/detection/check?camera=$CID&at=23:30" | py 'print(d["known"], d["unknown"])')" "[] 1"
RULE2="${RULE%?},\"who\":\"unknown\"}"
c PUT /api/nvr/detection/rules -d "{\"rules\":[$RULE2]}" >/dev/null
check "only strangers: Barack does not notify" "$(alert obama-desk.jpg 23:30)" "False"
check "only strangers: someone else does" "$(alert biden-portrait.jpg 23:30)" "True Someone at the door"
check "face data root only, outside the state" "$(vm 'sudo stat -c %a /var/lib/strata/faces; sudo grep -c Barack /var/lib/strata/state.json || true')" "700
0"
# Turned off for the camera: its faces go (the photo-taught ones stay).
pic biden-portrait.jpg /api/nvr/faces/photo >/dev/null
check "camera turned off" "$(c PUT "/api/nvr/faces/cameras/$CID" -d '{"faces":false}')" '"ok":true'
check "the photo-taught faces stay" "$(c GET /api/nvr/faces | py 'print([p["name"] for p in d["people"]], len(d["unknown"]))')" "['Barack'] 1"
check "off for the NAS: everything deleted" "$(c PUT /api/nvr/faces -d '{"enabled":false}'; vm 'sudo test -e /var/lib/strata/faces && echo left || echo deleted')" "deleted"
check "nothing listed once off" "$(c GET /api/nvr/faces | py 'print(d["enabled"], d["people"], d["unknown"], [c["faces"] for c in d["cameras"]])')" "False [] [] [False]"
check "the camera's flag is off" "$(c GET /api/nvr | py "print([c.get('faces', False) for c in d['cameras'] if c['id']=='$CID'])")" "[False]"
# Uninstalling the component deletes the faces too.
c PUT /api/nvr/faces -d '{"enabled":true}' >/dev/null
pic obama-portrait.jpg /api/nvr/faces/photo >/dev/null
check "faces component uninstalled" "$(job "$(c POST /api/system/components/faces/uninstall -d '{}')")" "success"
check "models and faces gone, recognition off" "$(vm 'ls /usr/local/lib/strata/detect/faces /var/lib/strata/faces 2>/dev/null | wc -l'; c GET /api/nvr | py 'print(d["detection"]["faces"]["installed"], d["detection"]["faces"]["enabled"])')" "0
False False"
check "the person and vehicle detection stays" "$(c GET /api/system/components | py 'print(d["detect"])')" "True"

# A deleted camera takes its rules with it.
check "camera deleted" "$(c DELETE "/api/nvr/cameras/$CID")" '"ok":true'
check "its rules deleted" "$(c GET /api/nvr | py 'print(d["detection"]["rules"])')" "[]"
check "daemon still running" "$(vm 'systemctl is-active strata')" "active"
