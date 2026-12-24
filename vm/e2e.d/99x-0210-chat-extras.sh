# shellcheck shell=bash
# 0.21: the extras of the family chat. Voice messages are typed from their
# first bytes, limited in length, played inline to the members only; their
# words come from the local speech to text when it is installed. The search
# only finds messages of the caller's conversations (an administrator
# included). Phone notifications need a push distributor: not tried here
# (unit tests: api/h_chat_extras_test.go, Android ChatNotifyTest).
section "Chat extras (voice messages, search)"
J6=$(mktemp)
J7=$(mktemp)
k6() { local m=$1 p=$2; shift 2; curl -s -b "$J6" -c "$J6" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
k7() { local m=$1 p=$2; shift 2; curl -s -b "$J7" -c "$J7" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
c POST /api/users -d '{"username":"chatxbob","password":"Chat-Xbob-Pass-1","role":"user","groups":[]}' >/dev/null
c POST /api/users -d '{"username":"chatxcarl","password":"Chat-Xcarl-Pass-1","role":"user","groups":[]}' >/dev/null
k6 POST /api/login -d '{"username":"chatxbob","password":"Chat-Xbob-Pass-1"}' >/dev/null
k7 POST /api/login -d '{"username":"chatxcarl","password":"Chat-Xcarl-Pass-1"}' >/dev/null
XID=$(u POST /api/chat/conversations -d '{"title":"Courses","members":["chatxbob"]}' | py 'print(d["id"])')
check "group created" "${#XID}" "18"

# A "recording": a WebM header and some bytes (the NAS checks the type, not the sound).
printf '\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01voice-message-of-the-e2e-test' > "$TMP/voice.webm"
printf '<html><script>alert(1)</script>' > "$TMP/voice.html"
vpost() { curl -s -b "$1" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/octet-stream' --data-binary @"$2" "$B/api/chat/conversations/$XID/voice?duration=$3" "${@:4}"; }
VM1=$(vpost "$J2" "$TMP/voice.webm" 3.5 | py 'print(d["seq"], d["file"]["id"], d["file"]["type"], d["file"]["voice"], d["file"]["duration"])')
check "voice message sent" "$VM1" "audio/webm True 3.5"
VSEQ=$(echo "$VM1" | cut -d' ' -f1)
VFID=$(echo "$VM1" | cut -d' ' -f2)
check "anything else than a recording is refused" "$(vpost "$J2" "$TMP/voice.html" 2 -o /dev/null -w '%{http_code}')" "400"
check "longer than the limit refused" "$(vpost "$J2" "$TMP/voice.webm" 400 -o /dev/null -w '%{http_code}')" "400"
check "not by another account" "$(vpost "$J7" "$TMP/voice.webm" 2 -o /dev/null -w '%{http_code}')" "404"
check "played inline by a member" "$(curl -s -b "$J6" -D - -o /dev/null "$B/api/chat/conversations/$XID/files/$VFID" | tr -d '\r' | grep -iE '^content-type:' | tr '\n' ' ')" "audio/webm"
check "never by another account" "$(curl -s -b "$J7" -o /dev/null -w '%{http_code}' "$B/api/chat/conversations/$XID/files/$VFID")" "404"
check "the list shows it as a voice message" "$(k6 GET /api/chat | py "print([x['preview'] for x in d['conversations'] if x['id']=='$XID'][0])")" "0:04"

# The words: refused without speech to text, else the test bytes hold no speech.
STT=$(u GET /api/stt | py 'print(d["installed"])')
TC=$(k6 POST "/api/chat/conversations/$XID/messages/$VSEQ/transcribe" -o /dev/null -w '%{http_code}')
if [ "$STT" = "True" ]; then
  check "speech to text installed: the test bytes are refused cleanly" "$([ "$TC" = 400 ] || [ "$TC" = 502 ] && echo ok || echo "$TC")" "ok"
else
  check "speech to text missing: said so" "$TC" "409"
fi
check "another account cannot ask for the words" "$(k7 POST "/api/chat/conversations/$XID/messages/$VSEQ/transcribe" -o /dev/null -w '%{http_code}')" "404"

# Search: case and accents ignored, members only.
u POST "/api/chat/conversations/$XID/messages" -d '{"text":"Le gâteau de mamie est prêt"}' >/dev/null
check "found by its words" "$(k6 GET '/api/chat/search?q=GATEAU%20pret' | py 'print(len(d["hits"]), d["hits"][0]["conv"])')" "1 $XID"
check "in the conversation only" "$(k6 GET "/api/chat/search?q=gateau&conv=$XID" | py 'print(len(d["hits"]))')" "1"
check "never in conversations of others" "$(k7 GET '/api/chat/search?q=gateau' | py 'print(len(d["hits"]))')" "0"
check "nor for an administrator" "$(c GET '/api/chat/search?q=gateau' | py 'print(len(d["hits"]))')" "0"
check "a conversation of others is not found" "$(k7 GET "/api/chat/search?q=gateau&conv=$XID" -o /dev/null -w '%{http_code}')" "404"

# The longest voice message, set by an administrator.
check "a user cannot change it" "$(u PUT /api/chat/settings -d '{"voiceMaxSec":60}' -o /dev/null -w '%{http_code}')" "403"
check "the administrator sets one minute" "$(c PUT /api/chat/settings -d '{"voiceMaxSec":60}' | py 'print(d["voiceMaxSec"])')" "60"
check "a longer one is refused" "$(vpost "$J2" "$TMP/voice.webm" 70 -o /dev/null -w '%{http_code}')" "400"
c PUT /api/chat/settings -d '{"voiceMaxSec":0}' >/dev/null
check "back to the default" "$(c GET /api/chat/settings | py 'print(d["voiceMaxSec"])')" "300"

check "the group is deleted by its creator" "$(u DELETE "/api/chat/conversations/$XID" -o /dev/null -w '%{http_code}')" "200"
c DELETE /api/users/chatxbob >/dev/null
c DELETE /api/users/chatxcarl >/dev/null
rm -f "$J6" "$J7" "$TMP/voice.webm" "$TMP/voice.html"
