# shellcheck shell=bash
# 0.16: the TV menu. HDMI-CEC and Bluetooth on a NAS without either (the VM),
# the photo, music and screen-saver routes as the kiosk account, the weather
# with no network, and the local AI models against a fake Ollama.

section "TV remote and accessories (no hardware)"
check "TV extras in the HDMI settings, risky ones off" "$(c GET /api/system/hdmi | py 'c=d["cec"]; print(c["keys"], c["wake"], c["standbyMinutes"], d["saver"]["clock"], d["saver"]["weather"], d["saver"]["qr"], d["bluetooth"]["adapter"], d["cecStatus"]["devices"])')" "True False 0 True True True False []"
check "TV remote and accessories component installed" "$(job "$(c POST /api/system/components/tv/install)")" "success"
check "component reported installed" "$(c GET /api/system/components | py 'print(d["tv"])')" "True"
check "tools present, no CEC adapter, no Bluetooth adapter" "$(c GET /api/system/hdmi | py 'print(d["tools"], d["cecStatus"]["installed"], d["cecStatus"]["devices"], d["cecStatus"]["tv"], d["bluetooth"]["installed"], d["bluetooth"]["adapter"])')" "True True [] False True False"
check "waking the TV without an adapter: a plain answer" "$(c POST /api/system/hdmi/cec/test -d '{"action":"wake"}' -w ' %{http_code}' | tr -d '\n')" "this NAS has no HDMI-CEC adapter\"} 409"
check "Bluetooth status without an adapter" "$(c GET /api/system/hdmi/bluetooth | py 'print(d["installed"], d["adapter"], d["devices"], d["pairing"])')" "True False [] None"
check "scan without an adapter: a plain answer" "$(c POST /api/system/hdmi/bluetooth/scan -w ' %{http_code}' | tr -d '\n')" "this NAS has no Bluetooth adapter\"} 409"
check "pairing checks the address first" "$(c POST /api/system/hdmi/bluetooth/pair -d '{"mac":"x; reboot"}' -w ' %{http_code}' | tr -d '\n')" "invalid device address\"} 400"
check "members cannot reach Bluetooth" "$(u GET /api/system/hdmi/bluetooth -o /dev/null -w '%{http_code}')" "403"
check "daemon still running" "$(vm 'systemctl is-active strata')" "active"

section "TV menu settings"
check "partial save keeps the rest" "$(c PUT /api/system/hdmi -d '{"cec":{"keys":true,"wake":true,"standbyMinutes":30}}' >/dev/null; c GET /api/system/hdmi | py 'c=d["cec"]; print(c["keys"], c["wake"], c["standbyMinutes"], d["saver"]["clock"], d["saver"]["qr"])')" "True True 30 True True"
check "standby delay bounded" "$(c PUT /api/system/hdmi -d '{"cec":{"keys":true,"standbyMinutes":5000}}')" "between 0 and 1440"
check "coordinates checked" "$(c PUT /api/system/hdmi -d '{"saver":{"clock":true,"lat":120,"lon":5}}')" "invalid coordinates"
check "weather address checked" "$(c PUT /api/system/hdmi -d '{"saver":{"clock":true,"weatherUrl":"file:///etc/passwd"}}')" "http(s) address"
c PUT /api/system/hdmi -d '{"cec":{"keys":true,"wake":false,"standbyMinutes":0}}' >/dev/null
check "members cannot change the TV settings" "$(u PUT /api/system/hdmi -d '{"cec":{"keys":false}}' -o /dev/null -w '%{http_code}')" "403"

section "Screen saver with no network"
# A closed port stands for a NAS offline: the weather is left out, silently.
check "place and coordinates saved" "$(c PUT /api/system/hdmi -d '{"saver":{"clock":true,"weather":true,"qr":true,"place":"Lyon","lat":45.75,"lon":4.85,"weatherUrl":"http://127.0.0.1:9/v1/forecast"}}' >/dev/null; c GET /api/system/hdmi | py 'print(d["saver"]["place"], d["saver"]["lat"], d["saver"]["weatherUrl"])')" "Lyon 45.75 http://127.0.0.1:9/v1/forecast"
check "offline: no weather, no error" "$(c GET /api/hdmi/screensaver | py 'print(d["weather"], d["clock"], repr(d["place"]))')" "None True ''"
check "answered at once from the cache" "$(curl -s -b "$J" -H 'X-Strata: 1' -o /dev/null -w '%{time_total}' "$B/api/hdmi/screensaver" | python3 -c 'import sys; print(float(sys.stdin.read()) < 2)')" "True"
check "QR code: the phone remote page, never a token" "$(c GET /api/hdmi/screensaver | py 'q=d["qr"]; print(q.startswith("http://"), q.endswith("/tv-remote"), "token" not in q and "#" not in q and "?" not in q)')" "True True True"
check "city search without network: a plain answer" "$(c GET '/api/system/hdmi/weather/search?q=Lyon' -w ' %{http_code}')" "enter the coordinates instead"
check "each extra can be turned off" "$(c PUT /api/system/hdmi -d '{"saver":{"clock":false,"weather":false,"qr":false}}' >/dev/null; c GET /api/hdmi/screensaver | py 'print(d["clock"], d["weather"], repr(d["qr"]))')" "False None ''"
c PUT /api/system/hdmi -d '{"saver":{"clock":true,"weather":true,"qr":true}}' >/dev/null

section "TV photos and music as the kiosk account"
TV=/srv/strata/main/Tv160
TP=/srv/strata/main/TvPrivate160
check "share the TV account reads" "$(c POST /api/shares -d "{\"name\":\"Tv160\",\"path\":\"$TV\",\"smb\":true,\"permissions\":{\"$USER_NAME\":\"rw\"}}")" '"name":"Tv160"'
check "share it cannot read" "$(c POST /api/shares -d "{\"name\":\"TvPrivate160\",\"path\":\"$TP\",\"smb\":true,\"permissions\":{}}")" '"name":"TvPrivate160"'
vm "sudo sh -c 'printf x > \"$TV/Film (2020).mkv\"; printf x > \"$TP/Hidden (2021).mkv\"'"
vm "sudo sh -c 'test -s /var/lib/strata/hdmi.token || (od -An -tx1 -N32 /dev/urandom | tr -d \" \n\" > /var/lib/strata/hdmi.token; chmod 600 /var/lib/strata/hdmi.token)'"
tvk() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -o /dev/null -w '%{http_code}' -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1'"; }
tvb() { vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1'"; }
check "no account chosen: no photos, no music" "$(tvk /api/photos; echo; tvk /api/tv/music)" "403
403"
c PUT /api/system/hdmi -d "{\"account\":\"$USER_NAME\",\"remote\":[\"$USER_NAME\"]}" >/dev/null
check "kiosk reads the photos, albums, music and screen saver" "$(for p in /api/photos /api/photos/albums /api/tv/music /api/hdmi/screensaver; do tvk "$p"; echo; done | tr '\n' ' ')" "200 200 200 200"
check "photos: only what the account reads" "$(tvb '/api/photos?limit=600' | py 'print(any("TvPrivate160" in i["path"] for i in d["items"]))')" "False"
check "music without OwnTone: said plainly" "$(tvb /api/tv/music | py 'print(d["installed"], d["albums"], d["artists"], d["playlists"])')" "False [] [] []"
check "music tracks need an album, artist or playlist" "$(tvb /api/tv/music/tracks)" "choose an album"
check "kiosk still cannot list files or write" "$(tvk '/api/files?path=/srv/strata'; echo; vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -o /dev/null -w '%{http_code}' -X POST -H 'X-Strata: 1' -H \"Authorization: Bearer hdmi:\$T\" https://127.0.0.1:7443/api/hdmi/remote/play -d '{}'")" "403
403"
check "media elements authenticate with the kiosk cookie" "$(vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -o /dev/null -w '%{http_code}' -b \"strata_kiosk=\$T\" https://127.0.0.1:7443/api/hdmi/screensaver")" "200"
check "kiosk cookie refused from the network" "$(curl -sk -o /dev/null -w '%{http_code}' -b "strata_kiosk=$(vm 'sudo cat /var/lib/strata/hdmi.token')" "$B/api/hdmi/screensaver")" "401"
check "a wrong kiosk cookie is refused" "$(vm "curl -sk -o /dev/null -w '%{http_code}' -b 'strata_kiosk=wrong' https://127.0.0.1:7443/api/hdmi/screensaver")" "401"

section "Play on the TV"
check "now playing: the TV menu is not running" "$(u GET /api/hdmi/now | py 'print(d["connected"], d["now"])')" "False None"
check "a video the TV account cannot read is refused" "$(c POST /api/hdmi/remote/play -d "{\"path\":\"$TP/Hidden (2021).mkv\"}")" "the TV account cannot read this video"
check "a video the caller cannot read is refused" "$(u POST /api/hdmi/remote/play -d "{\"path\":\"$TP/Hidden (2021).mkv\"}" -o /dev/null -w '%{http_code}')" "403"
check "no TV menu running: said plainly" "$(u POST /api/hdmi/remote/play -d "{\"path\":\"$TV/Film (2020).mkv\"}")" "the TV menu is not running"
check "accounts not allowed cannot play" "$(c PUT /api/system/hdmi -d '{"remote":[]}' >/dev/null; u POST /api/hdmi/remote/play -d "{\"path\":\"$TV/Film (2020).mkv\"}")" "not allowed"
c PUT /api/system/hdmi -d '{"enabled":false,"account":"","remote":[]}' >/dev/null
c DELETE /api/shares/Tv160 >/dev/null
c DELETE /api/shares/TvPrivate160 >/dev/null
vm "sudo rm -rf /srv/strata/main/Tv160 /srv/strata/main/TvPrivate160"

section "Local AI models"
if [ "$(vm "ss -Hltn 'sport = :11434' | wc -l")" != 0 ]; then
  ok "skipped: port 11434 already used in the VM"
else
  check "no Ollama: the install button is offered" "$(c GET /api/assistant/models | py 'print(d["reachable"], d["app"], d["models"], len(d["recommended"]), d["ram"] > 0)')" "False False [] 4 True"
  check "recommendations marked from the real memory" "$(c GET /api/assistant/models | py 'print(all(m["fits"] == (d["ram"] >= m["ram"]*93//100) for m in d["recommended"]), [m["fits"] for m in d["recommended"] if m["name"]=="qwen3:14b"])')" "True [False]"
  # A fake Ollama on its port: /api/tags, a streamed /api/pull that changes
  # the digest of e2e-tiny once, and /api/delete.
  cat > "$TMP/e2e-ollama.py" <<'EOF'
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
models = {"e2e-tiny:1b": "sha256:aaaa", "e2e-other:1b": "sha256:cccc"}
pulls = {"n": 0}
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, code, body, ctype="application/json"):
        b = body.encode()
        self.send_response(code); self.send_header("Content-Type", ctype); self.send_header("Content-Length", str(len(b))); self.end_headers(); self.wfile.write(b)
    def body(self):
        return json.loads(self.rfile.read(int(self.headers.get("Content-Length") or 0)) or b"{}")
    def do_GET(self):
        if self.path == "/api/tags":
            self.send(200, json.dumps({"models": [{"name": n, "size": 800000000, "digest": d, "modified_at": "2026-12-01T10:00:00Z",
                "details": {"family": "e2e", "parameter_size": "1B", "quantization_level": "Q4_K_M"}} for n, d in models.items()]}))
        else: self.send(404, "{}")
    def do_POST(self):
        if self.path != "/api/pull": return self.send(404, "{}")
        name = self.body().get("name", "")
        if name == "e2e-huge:1b":
            l = {"status": "pulling sha256:9", "digest": "sha256:9", "total": 10**15, "completed": 0}
            return self.send(200, json.dumps({"status": "pulling manifest"}) + "\n" + json.dumps(l) + "\n", "application/x-ndjson")
        # The first update of e2e-tiny brings a new digest, the next ones do not.
        if name == "e2e-tiny:1b":
            pulls["n"] += 1
            if pulls["n"] == 1: models[name] = "sha256:bbbb"
        models.setdefault(name, "sha256:dddd")
        lines = [{"status": "pulling manifest"}, {"status": "pulling sha256:1", "digest": "sha256:1", "total": 1000, "completed": 500},
                 {"status": "pulling sha256:1", "digest": "sha256:1", "total": 1000, "completed": 1000}, {"status": "verifying sha256 digest"}, {"status": "success"}]
        self.send(200, "\n".join(json.dumps(l) for l in lines) + "\n", "application/x-ndjson")
    def do_DELETE(self):
        name = self.body().get("model", "")
        if models.pop(name, None) is None: return self.send(404, '{"error":"model not found"}')
        self.send(200, "")
ThreadingHTTPServer(("127.0.0.1", 11434), H).serve_forever()
EOF
  ./vm/vm.sh ssh 'cat > /tmp/e2e-ollama.py' < "$TMP/e2e-ollama.py" 2>/dev/null
  vm "(setsid nohup python3 /tmp/e2e-ollama.py >/tmp/e2e-ollama.log 2>&1 &)"
  for _ in $(seq 1 20); do vm 'curl -sf -m 2 http://127.0.0.1:11434/api/tags' >/dev/null && break; sleep 0.5; done
  check "installed models with size, family and date" "$(c GET /api/assistant/models | py 'm=d["models"][0]; print(d["reachable"], len(d["models"]), m["name"], m["size"], m["family"], m["modified"][:10], d["free"] > 0)')" "True 2 e2e-tiny:1b 800000000 e2e 2026-12-01 True"
  check "a download that does not fit stops at its first part" "$(job "$(c POST /api/assistant/models/pull -d '{"name":"e2e-huge:1b"}')")" "failed not enough free space for this model"
  check "download with progress" "$(job "$(c POST /api/assistant/models/pull -d '{"name":"e2e-new:1b"}')")" "success"
  check "first update: updated" "$(job "$(c POST /api/assistant/models/update -d '{"name":"e2e-tiny:1b"}')"; c GET /api/assistant/models | py 'print([m.get("updated", False) for m in d["models"] if m["name"]=="e2e-tiny:1b"])')" "[True]"
  check "second update: already up to date" "$(job "$(c POST /api/assistant/models/update -d '{"name":"e2e-tiny:1b"}')"; c GET /api/assistant/models | py 'print([m.get("updated", False) for m in d["models"] if m["name"]=="e2e-tiny:1b"])')" "[False]"
  check "updating a model that is not installed" "$(c POST /api/assistant/models/update -d '{"name":"nope:1b"}' -w ' %{http_code}' | tr -d '\n')" "this model is not installed\"} 404"
  c GET /api/assistant/providers > "$TMP/providers-before.json"
  LOCAL=$(py 'd["providers"].append({"id":"e2elocal","name":"On the NAS","kind":"endpoint","url":"http://127.0.0.1:11434/v1","key":"","model":"e2e-tiny:1b"}); print(json.dumps(d))' < "$TMP/providers-before.json")
  check "local provider saved" "$(c PUT /api/assistant/providers -d "$LOCAL" | py 'print([p["model"] for p in d["providers"] if p["id"]=="e2elocal"])')" "['e2e-tiny:1b']"
  check "removing an unused model: space freed, nothing switched" "$(c POST /api/assistant/models/delete -d '{"name":"e2e-new:1b"}' | py 'print(d["freed"], d["switched"])')" "800000000 -"
  check "removing the model in use switches the assistant" "$(c POST /api/assistant/models/delete -d '{"name":"e2e-tiny:1b"}' | py 'print(d["switched"])'; c GET /api/assistant/providers | py 'print([p["model"] for p in d["providers"] if p["id"]=="e2elocal"])')" "e2e-other:1b
['e2e-other:1b']"
  check "removing the last model leaves none" "$(c POST /api/assistant/models/delete -d '{"name":"e2e-other:1b"}' | py 'print(repr(d["switched"]))')" "''"
  c PUT /api/assistant/providers -d @"$TMP/providers-before.json" >/dev/null
  check "members cannot manage models" "$(u GET /api/assistant/models -o /dev/null -w '%{http_code}')" "403"
  vm "pkill -f /tmp/e2e-ollama.py; rm -f /tmp/e2e-ollama.py /tmp/e2e-ollama.log"
fi
