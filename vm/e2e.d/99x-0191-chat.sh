# shellcheck shell=bash
# 0.19.1: the family chat. A conversation is read by its members only
# (another account, an administrator included, gets 404 on every route);
# the Family conversation has every account; live updates reach the members
# only; messages are plain text with size and rate limits; files are typed
# from their content and served without running HTML. Turned off, the app
# refuses its API.
section "Family chat (members only, live updates, files, limits)"
J4=$(mktemp)
J5=$(mktemp)
k4() { local m=$1 p=$2; shift 2; curl -s -b "$J4" -c "$J4" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
k5() { local m=$1 p=$2; shift 2; curl -s -b "$J5" -c "$J5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"chatbob","password":"Chat-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
c POST /api/users -d '{"username":"chatcarl","password":"Chat-Carl-Pass-1","role":"user","groups":[]}' >/dev/null
k4 POST /api/login -d '{"username":"chatbob","password":"Chat-Bob-Pass-1"}' >/dev/null
k5 POST /api/login -d '{"username":"chatcarl","password":"Chat-Carl-Pass-1"}' >/dev/null

check "the Family conversation is there" "$(u GET /api/chat | py 'print([x["kind"] for x in d["conversations"]].count("family"))')" "1"
CID=$(u POST /api/chat/conversations -d '{"title":"Surprise","members":["chatbob"]}' | py 'print(d["id"])')
check "group created" "${#CID}" "18"
check "unknown account refused" "$(u POST /api/chat/conversations -d '{"title":"x","members":["nobody-here"]}' -o /dev/null -w '%{http_code}')" "400"

# Live updates: chatbob (member) and chatcarl (not) listen.
curl -s -N --max-time 8 -b "$J4" "$B/api/chat/events" > "$TMP/chat-bob.ev" &
EV1=$!
curl -s -N --max-time 8 -b "$J5" "$B/api/chat/events" > "$TMP/chat-carl.ev" &
EV2=$!
sleep 1
check "message sent" "$(u POST "/api/chat/conversations/$CID/messages" -d '{"text":"<b>cadeau</b> pour maman"}' | py 'print(d["seq"])')" "1"
sleep 1
kill "$EV1" "$EV2" 2>/dev/null; wait "$EV1" "$EV2" 2>/dev/null
check "the member gets it live" "$(grep -c 'cadeau' "$TMP/chat-bob.ev")" "1"
check "the other account does not" "$(grep -c "cadeau\|$CID" "$TMP/chat-carl.ev")" "0"

check "the member reads it, as plain text" "$(k4 GET "/api/chat/conversations/$CID/messages" | py 'print(d["messages"][0]["text"])')" "<b>cadeau</b> pour maman"
check "unread for the member" "$(k4 GET /api/chat | py 'print(d["unread"])')" "1"
k4 PUT "/api/chat/conversations/$CID/read" -d '{"seq":1}' >/dev/null
check "read state shared" "$(u GET "/api/chat/conversations/$CID" | py 'print(d["readBy"]["chatbob"])')" "1"
check "another account cannot read it" "$(k5 GET "/api/chat/conversations/$CID/messages" -o /dev/null -w '%{http_code}')" "404"
check "nor an administrator" "$(c GET "/api/chat/conversations/$CID/messages" -o /dev/null -w '%{http_code}')" "404"
check "nor write to it" "$(k5 POST "/api/chat/conversations/$CID/messages" -d '{"text":"x"}' -o /dev/null -w '%{http_code}')" "404"
check "nor list it" "$(k5 GET /api/chat | py "print(sum(1 for x in d['conversations'] if x['id']=='$CID'))")" "0"
check "a message of someone else cannot be deleted" "$(k4 DELETE "/api/chat/conversations/$CID/messages/1" -o /dev/null -w '%{http_code}')" "403"
LONG=$(python3 -c 'print("a"*4001)')
check "too long a message refused" "$(u POST "/api/chat/conversations/$CID/messages" -d "{\"text\":\"$LONG\"}" -o /dev/null -w '%{http_code}')" "400"

printf '<html><script>alert(1)</script>' > "$TMP/chat.png"
FID=$(curl -s -b "$J2" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$TMP/chat.png" "$B/api/chat/conversations/$CID/files?name=photo.png" | py 'print(d["file"]["id"], d["file"]["type"])')
check "file typed from its content" "${FID#* }" "text/html"
check "HTML named .png is downloaded, never shown" "$(curl -s -b "$J4" -D - -o /dev/null "$B/api/chat/conversations/$CID/files/${FID%% *}" | tr -d '\r' | grep -iE '^(content-type|content-disposition):' | tr '\n' ' ')" "application/octet-stream"
check "not to another account" "$(curl -s -b "$J5" -o /dev/null -w '%{http_code}' "$B/api/chat/conversations/$CID/files/${FID%% *}")" "404"

check "one to one" "$(k5 POST /api/chat/direct -d '{"user":"chatbob"}' | py 'print(d["kind"], len(d["members"]))')" "direct 2"
check "the Family conversation has everyone" "$(k5 POST /api/chat/conversations/family/messages -d '{"text":"bonjour"}' -o /dev/null -w '%{http_code}')" "200"
check "data folder readable by root only" "$(vm 'sudo stat -c %a /var/lib/strata/chat')" "700"

check "turned off by the administrator" "$(c PUT /api/chat/settings -d '{"off":true}' | py 'print(d["off"])')" "True"
check "the app refuses its API" "$(u GET /api/chat -o /dev/null -w '%{http_code}')" "403"
check "listed as off in the menus" "$(u GET /api/ui | py 'print(d["appsOff"])')" "chat"
c PUT /api/chat/settings -d '{"off":false}' >/dev/null
check "a user cannot change the settings" "$(u PUT /api/chat/settings -d '{"off":true}' -o /dev/null -w '%{http_code}')" "403"
check "the group is deleted by its creator" "$(u DELETE "/api/chat/conversations/$CID" -o /dev/null -w '%{http_code}')" "200"
c DELETE /api/users/chatbob >/dev/null
c DELETE /api/users/chatcarl >/dev/null
rm -f "$J4" "$J5" "$TMP/chat.png" "$TMP/chat-bob.ev" "$TMP/chat-carl.ev"
