# shellcheck shell=bash
# 0.21, the TV found by itself and the rest of the HDMI output: detection
# (no TV on the test VM: what is found is only checked for its shape), the
# one-click setup of the TV mode, the welcome screen and the Bluetooth
# pairing the kiosk reaches before an account is chosen, the folders of the
# TV (every media the TV account may read), the resolution setting.

section "TV detection, setup and folders"
TVF=/srv/strata/main/Tv210
check "share the TV account reads" "$(c POST /api/shares -d "{\"name\":\"Tv210\",\"path\":\"$TVF\",\"smb\":true,\"permissions\":{\"$USER_NAME\":\"ro\"}}")" '"name":"Tv210"'
vm "sudo sh -c 'mkdir -p \"$TVF/Holidays\" && printf x > \"$TVF/Holidays/clip.mkv\" && printf x > \"$TVF/song.flac\" && printf x > \"$TVF/notes.txt\" && printf x > \"$TVF/logo.svg\" && printf \"\\377\\330\\377\\340\" > \"$TVF/car.jpg\"'"
vm "sudo sh -c 'test -s /var/lib/strata/hdmi.token || (od -An -tx1 -N32 /dev/urandom | tr -d \" \n\" > /var/lib/strata/hdmi.token; chmod 600 /var/lib/strata/hdmi.token)'"
c PUT /api/system/hdmi -d '{"account":""}' >/dev/null
tvg() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1' -w ' %{http_code}'" | tr -d '\n'; }
tvw() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -X $1 -H 'X-Strata: 1' -H 'Content-Type: application/json' -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$2' -d '$3' -w ' %{http_code}'" | tr -d '\n'; }

check "detection answers (no TV on the VM)" "$(c GET /api/system/hdmi/detect | py 'print(d["screen"]["connected"], d["setUp"], d["remote"] in ("cec","ir","remote","gamepad","keyboard","phone"), sorted(d["inputs"]))')" "False False True ['gamepads', 'keyboards', 'remotes']"
check "members cannot read the detection" "$(u GET /api/system/hdmi/detect -o /dev/null -w '%{http_code}')" "403"
check "before setup: the TV's welcome screen" "$(tvg /api/tv/setup)" '"setUp":false'
check "…and its Bluetooth page" "$(tvg /api/tv/bluetooth)" ' 200'
check "…but nothing of anyone's" "$(tvg /api/cinema)" ' 403'
check "the welcome route is the kiosk's only" "$(u GET /api/tv/setup -o /dev/null -w '%{http_code}')" "404"
check "setup needs an account" "$(c POST /api/system/hdmi/setup -d '{"account":""}')" "choose the account"
check "members cannot set up the TV" "$(u POST /api/system/hdmi/setup -d "{\"account\":\"$USER_NAME\"}" -o /dev/null -w '%{http_code}')" "403"
check "one-click setup" "$(c POST /api/system/hdmi/setup -d "{\"account\":\"$USER_NAME\"}")" '"setUp":true'
check "the TV mode is on, with the account" "$(c GET /api/system/hdmi | py 'print(d["enabled"], d["account"] != "", d["resolution"], d["pairFromTv"], d["remoteKeys"])')" "True True  True True"
check "the welcome screen goes away" "$(tvg /api/tv/setup)" '"setUp":true'

check "the TV lists its shared folders" "$(tvg /api/tv/folders | sed 's/ [0-9]*$//' | py 'print([e["name"] for e in d["entries"] if e["name"] == "Tv210"])')" "['Tv210']"
check "a folder: sub-folders and media only" "$(tvg "/api/tv/folders?path=$TVF" | sed 's/ [0-9]*$//' | py 'print([(e["name"], e["kind"]) for e in d["entries"]], repr(d["parent"]))')" "[('Holidays', 'folder'), ('car.jpg', 'image'), ('song.flac', 'audio')] ''"
check "Back goes up inside the share" "$(tvg "/api/tv/folders?path=$TVF/Holidays" | sed 's/ [0-9]*$//' | py 'print([e["name"] for e in d["entries"]], d["parent"])')" "['clip.mkv'] $TVF"
check "a picture of a folder" "$(tvg "/api/tv/picture?path=$TVF/car.jpg" | tail -c 4)" " 200"
check "never an SVG" "$(tvg "/api/tv/picture?path=$TVF/logo.svg" | tail -c 4)" " 400"
check "outside the shares: refused" "$(tvg '/api/tv/folders?path=/etc' | tail -c 4)" " 403"

check "an interlaced resolution is refused" "$(c PUT /api/system/hdmi -d '{"resolution":"1920x1080i"}')" "invalid resolution"
check "resolution saved for the runner" "$(c PUT /api/system/hdmi -d '{"resolution":"1280x720"}' -o /dev/null -w '%{http_code}'; vm 'sudo cat /var/lib/strata/hdmi.mode')" "2001280x720"
check "back to automatic" "$(c PUT /api/system/hdmi -d '{"resolution":""}' -o /dev/null -w '%{http_code}'; vm 'sudo test -e /var/lib/strata/hdmi.mode && echo kept || echo gone')" "200gone"
check "pairing from the TV can be turned off" "$(c PUT /api/system/hdmi -d '{"pairFromTv":false}' >/dev/null; tvw POST /api/tv/bluetooth/scan '{}')" "pairing from the TV is turned off (Settings, Accessories)\"} 403"
c PUT /api/system/hdmi -d '{"enabled":false,"account":"","remote":[],"pairFromTv":true}' >/dev/null
c DELETE /api/shares/Tv210 >/dev/null
vm "sudo rm -rf $TVF"
