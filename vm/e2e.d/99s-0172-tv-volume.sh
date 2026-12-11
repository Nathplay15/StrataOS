# shellcheck shell=bash
# 0.17.2: the volume keys of the TV remote (the desktop and Android apps
# show them only when the NAS says where they go). The VM has no HDMI-CEC
# adapter: they go to the TV menu's player.
section "0.17.2: TV remote volume"
c PUT /api/system/hdmi -d "{\"remote\":[\"$USER_NAME\"]}" >/dev/null
check "now: the volume keys go to the menu's player (no HDMI-CEC)" "$(u GET /api/hdmi/now | py 'print(d["volume"], d["connected"])')" "player False"
check "volume up, down and mute accepted" "$(for k in volumeup volumedown mute; do u POST /api/hdmi/remote/key -d "{\"key\":\"$k\"}" -o /dev/null -w '%{http_code} '; done)" "200 200 200 "
check "an unknown key is refused" "$(u POST /api/hdmi/remote/key -d '{"key":"volume"}' -o /dev/null -w '%{http_code}')" "400"
c PUT /api/system/hdmi -d '{"remote":[]}' >/dev/null
check "accounts not allowed cannot change the volume" "$(u POST /api/hdmi/remote/key -d '{"key":"mute"}' -o /dev/null -w '%{http_code}')" "403"
