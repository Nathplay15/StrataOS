# shellcheck shell=bash
# 0.15.6: several AI providers for the assistant (migration of the single
# setting, masked keys, model lists, a provider and a model per
# conversation), the provider's own error words, MP3 audio in MP4 re-encoded,
# community stores as .zip archives.
section "0.15.6 fixes (assistant providers, model lists, MP3 audio of films, app stores)"

# ---- A fake OpenAI-compatible endpoint on the NAS (127.0.0.1:18456) ----
cat > "$TMP/e2e-llm.py" <<'EOF'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, code, obj):
        b = json.dumps(obj).encode()
        self.send_response(code); self.send_header("Content-Type", "application/json"); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        if self.path == "/v1/models":
            if self.headers.get("Authorization") != "Bearer sk-e2e":
                return self.send(401, {"error": {"message": "Incorrect API key provided: e2e"}})
            return self.send(200, {"data": [{"id": "e2e-small"}, {"id": "e2e-big"}]})
        self.send(404, {"detail": "Not Found"})
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
        if body.get("model") == "e2e-broken":
            return self.send(400, {"detail": "The 'e2e-broken' model is not supported"})
        self.send(200, {"choices": [{"message": {"role": "assistant", "content": "answer of " + body.get("model", "")}}]})
HTTPServer(("127.0.0.1", 18456), H).serve_forever()
EOF
./vm/vm.sh ssh 'cat > /tmp/e2e-llm.py' < "$TMP/e2e-llm.py" 2>/dev/null
vm "(setsid nohup python3 /tmp/e2e-llm.py >/tmp/e2e-llm.log 2>&1 &)"
sleep 1
LLM=http://127.0.0.1:18456/v1

# ---- The single setting of 0.15.5 (an older app) becomes a provider ----
SET=$(c GET /api/settings | py 'd["assistantUrl"]="'$LLM'"; d["assistantKey"]="sk-e2e"; d["assistantModel"]="e2e-small"; print(json.dumps(d))')
check "older settings form accepted" "$(c PUT /api/settings -d "$SET" -o /dev/null -w '%{http_code}')" "200"
check "it became the default provider" "$(c GET /api/assistant/providers | py 'p=d["providers"][0]; print(len(d["providers"]), p["kind"], p["url"], p["key"], p["model"], d["default"]==p["id"])')" "1 endpoint $LLM ******** e2e-small True"
check "default provider also saved in the 0.15.5 fields (downgrade)" "$(vm "sudo python3 -c 'import json; s=json.load(open(\"/var/lib/strata/state.json\"))[\"settings\"]; print(repr(s.get(\"assistantKey\",\"\")), s[\"assistantProviders\"][0][\"key\"])'")" "'sk-e2e' sk-e2e"
P1=$(c GET /api/assistant/providers | py 'print(d["providers"][0]["id"])')

# ---- A second provider, masked keys, the model list ----
LIST=$(c GET /api/assistant/providers | py 'd["providers"].append({"id":"e2etwo","name":"Second","kind":"endpoint","url":"'$LLM'","key":"sk-e2e","model":"e2e-big"}); print(json.dumps(d))')
check "two providers saved" "$(c PUT /api/assistant/providers -d "$LIST" | py 'print(len(d["providers"]), [p["key"] for p in d["providers"]])')" "2 ['********', '********']"
MOVED=$(c GET /api/assistant/providers | py 'd["providers"][0]["url"]="https://198.51.100.7/v1"; print(json.dumps(d))')
check "a masked key is not sent to a new address" "$(c PUT /api/assistant/providers -d "$MOVED")" "type its API key again"
check "models of a saved provider" "$(c POST /api/assistant/providers/models -d "{\"id\":\"$P1\"}" | py 'print([m["id"] for m in d["models"]], d["listed"])')" "['e2e-big', 'e2e-small'] True"
check "models with a wrong key: the provider's words" "$(c POST /api/assistant/providers/models -d "{\"kind\":\"endpoint\",\"url\":\"$LLM\",\"key\":\"bad\"}")" "Incorrect API key provided"
check "model list refused to a user" "$(u POST /api/assistant/providers/models -d "{\"id\":\"$P1\"}" -o /dev/null -w '%{http_code}')" "403"
check "config lists both, no key" "$(c GET /api/assistant/config | py 'print([p["name"] for p in d["providers"]], "sk-e2e" in json.dumps(d))')" "False"

# ---- A provider and a model per conversation ----
check "chat on the default provider" "$(c POST /api/assistant/chat -d '{"messages":[{"role":"user","content":"hi"}]}' | py 'print(d["reply"])')" "answer of e2e-small"
CONV=$(c POST /api/assistant/chat -d '{"messages":[{"role":"user","content":"hi"}],"provider":"e2etwo"}' | py 'print(d["conversationId"])')
check "the conversation kept its provider" "$(c GET /api/assistant/conversations/$CONV | py 'print(d.get("provider"))')" "e2etwo"
check "a followed conversation uses it" "$(c POST /api/assistant/chat -d "{\"messages\":[{\"role\":\"user\",\"content\":\"hi\"},{\"role\":\"assistant\",\"content\":\"x\"},{\"role\":\"user\",\"content\":\"again\"}],\"conversationId\":\"$CONV\"}" | py 'print(d["reply"])')" "answer of e2e-big"
check "the provider's error words are shown" "$(c POST /api/assistant/chat -d '{"messages":[{"role":"user","content":"hi"}],"model":"e2e-broken"}')" "is not supported"
check "a user cannot pick the model" "$(u POST /api/assistant/chat -d '{"messages":[{"role":"user","content":"hi"}],"model":"e2e-broken"}' | py 'print(d.get("reply"))')" "answer of e2e-small"
check "unknown provider refused" "$(c POST /api/assistant/chat -d '{"messages":[{"role":"user","content":"hi"}],"provider":"nope"}')" "unknown assistant provider"
check "ChatGPT device sign-in route exists (admin only)" "$(u POST /api/assistant/chatgpt/device/start -d '{}' -o /dev/null -w '%{http_code}')" "403"

# ---- Cinema: MP3 audio in MP4 is re-encoded (seeking on Android) ----
MV=/srv/strata/main/Photos/e2e-0156
if vm "command -v ffmpeg" >/dev/null; then
  vm "sudo mkdir -p $MV && sudo ffmpeg -loglevel error -y -f lavfi -i testsrc=size=320x240:rate=25:duration=30 -f lavfi -i sine=f=440:sample_rate=48000:duration=30 -c:v libx264 -g 50 -pix_fmt yuv420p -c:a libmp3lame -ac 2 $MV/film-mp3.mp4 && sudo ffmpeg -loglevel error -y -i $MV/film-mp3.mp4 -map 0:v -map 0:a -c:v copy -c:a ac3 $MV/film-ac3.mkv; sudo ffmpeg -loglevel error -y -i $MV/film-mp3.mp4 -map 0:v -map 0:a -c:v copy -c:a dca -strict -2 $MV/film-dts.mkv || true"
  check "MP4 with MP3: video copied, audio to AAC" "$(c GET "/api/files/probe?path=$MV/film-mp3.mp4" | py 'p=d["plan"]; print(p["mode"], p["copyVideo"], p["copyAudio"])')" "transcode True False"
  check "MKV with AC3: video copied, audio to AAC" "$(c GET "/api/files/probe?path=$MV/film-ac3.mkv" | py 'p=d["plan"]; print(p["mode"], p["copyVideo"], p["copyAudio"])')" "transcode True False"
  if vm "sudo test -s $MV/film-dts.mkv"; then
    check "MKV with DTS: video copied, audio to AAC" "$(c GET "/api/files/probe?path=$MV/film-dts.mkv" | py 'p=d["plan"]; print(p["mode"], p["copyVideo"], p["copyAudio"])')" "transcode True False"
  fi
  for f in film-mp3.mp4 film-ac3.mkv; do
    curl -s -m 60 -b "$J" -H 'X-Strata: 1' -o "$TMP/seek-$f.mp4" "$B/api/files/play?path=$MV/$f&start=17.3"
    if command -v ffprobe >/dev/null; then
      check "seek in $f: AAC audio from 17 s" "$(ffprobe -v error -show_entries stream=codec_name -of csv=p=0 "$TMP/seek-$f.mp4" | sort | tr '\n' ' ')" "aac h264"
      check "seek in $f: the audio decodes" "$(ffmpeg -v error -xerror -i "$TMP/seek-$f.mp4" -map 0:a -f null - 2>&1 && echo decoded)" "decoded"
    else
      check "seek in $f: a stream" "$(head -c 8 "$TMP/seek-$f.mp4" | tail -c 4)" "ftyp"
    fi
  done
  vm "sudo rm -rf $MV"
fi

# ---- Community stores: a CasaOS store as a .zip archive ----
cat > "$TMP/e2e-store.py" <<'EOF'
import zipfile
compose = """name: e2e-hello
services:
  web:
    image: traefik/whoami:v1.10
    ports:
      - target: 80
        published: "8198"
        protocol: tcp
    volumes:
      - /DATA/AppData/$AppID/data:/data
x-casaos:
  main: web
  title:
    en_US: E2E Hello
  description:
    en_US: |
      First line.
      Second line.
"""
with zipfile.ZipFile("/tmp/e2e-store/store.zip", "w") as z:
    z.writestr("e2e-store-main/Apps/e2e-hello/docker-compose.yml", compose)
EOF
vm "rm -rf /tmp/e2e-store; mkdir -p /tmp/e2e-store"
./vm/vm.sh ssh 'cat > /tmp/e2e-store/make.py' < "$TMP/e2e-store.py" 2>/dev/null
vm "cd /tmp/e2e-store && python3 make.py && (setsid nohup python3 -m http.server 18457 --bind 127.0.0.1 >/dev/null 2>&1 &)"
sleep 1
ZCONF=$(c POST /api/apps/sources -d '{"url":"http://127.0.0.1:18457/store.zip"}')
check "a .zip store is read" "$(echo "$ZCONF" | py 'c=d["confirm"]; print(c["apps"], c.get("invalid") or [])')" "1 []"
ZSHA=$(echo "$ZCONF" | py 'print(d["confirm"]["sha256"])')
ZSRC=$(c POST /api/apps/sources -d "{\"url\":\"http://127.0.0.1:18457/store.zip\",\"sha256\":\"$ZSHA\"}" | py 'print(d["id"])')
check "its app: title, one-line description, data folder" "$(c GET /api/apps/community | py 'a=[x for x in d["apps"] if x["id"]=="e2e-hello"][0]; print(a["name"], "|", a["description"], "|", "DATA_DIR" in a["compose"], "x-casaos" in a["compose"])')" "E2E Hello | First line. Second line. | True False"
check "it needs no approval" "$(c POST "/api/apps/community/$ZSRC/e2e-hello/check" -d '{}' | py 'print(d["required"])')" "{}"
check "a web page instead of a list is explained" "$(c POST /api/apps/sources -d '{"url":"http://127.0.0.1:7070/"}')" "web page"
c DELETE "/api/apps/sources/$ZSRC" >/dev/null
vm "pkill -f 'http.server 18457'; rm -rf /tmp/e2e-store"

# ---- Clean up ----
c DELETE /api/assistant/conversations/$CONV >/dev/null
c PUT /api/assistant/providers -d '{"providers":[],"default":""}' >/dev/null
vm "pkill -f /tmp/e2e-llm.py; rm -f /tmp/e2e-llm.py /tmp/e2e-llm.log"
