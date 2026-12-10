# shellcheck shell=bash
# 0.17: apps on the TV. The VM has no TV: the row, the store, the accounts
# each app is shown for, the commands the HDMI runner would start (checked
# through the API), the runner's control socket, and protected video
# (Widevine) against a local fake of Google's update service: offline, a
# tampered file, then a complete install and its removal.

section "TV apps: the row and the store"
check "default row starts with YouTube" "$(c GET /api/system/hdmi/apps | py 'print([a["id"] for a in d["row"]][:1])')" "['youtube']"
check "catalog: streaming services, media servers, Kodi" "$(c GET /api/system/hdmi/apps | py 'ids=[a["id"] for a in d["catalog"]]; print(all(i in ids for i in ["netflix","primevideo","disneyplus","crunchyroll","youtube","twitch","arte","francetv","jellyfin","plex","emby","kodi"]), "android" in ids)')" "True False"
check "the big catalog: 130 apps or more, in every section" "$(c GET /api/system/hdmi/apps | py 'print(len(d["catalog"]) >= 130, sorted({a["group"] for a in d["catalog"]}))')" "True ['channels', 'films', 'games', 'music', 'native', 'servers', 'sport', 'video']"
check "sections in order, other countries last" "$(c GET /api/tv/apps | py 'g=["films","channels","video","music","sport","games","servers","native","android"]; c=d["catalog"]; n=[a for a in c if not a["other"]]; o=[a for a in c if a["other"]]; print(c==n+o, [g.index(a["group"]) for a in n]==sorted(g.index(a["group"]) for a in n), len(o) > 0)')" "True True True"
check "honest notes: Canal+ may refuse Linux, iPlayer only in its country, games need a gamepad" "$(c GET /api/tv/apps | py 'm={a["id"]:a for a in d["catalog"]}; print(m["canalplus"]["notes"], m["iplayer"]["notes"], m["geforcenow"]["gamepad"], m["youtube"]["notes"])')" "['linux'] ['geo'] True []"
check "search, accents and case ignored" "$(c GET '/api/tv/apps?q=EQUIPE' | py 'print([a["id"] for a in d["catalog"]])')" "['lequipe']"
check "search for a word of several names" "$(c GET '/api/tv/apps?q=play' | py 'ids=[a["id"] for a in d["catalog"]]; print(len(ids) >= 8, "raiplay" in ids, "netflix" in ids)')" "True True False"
check "app list: built in, automatic updates on" "$(c GET /api/system/hdmi/apps | py 'u=d["updates"]; print(u["source"], u["auto"], u["apps"] >= len(d["catalog"]) >= 130, u["version"] >= 2026121001)')" "builtin True True True"
check "DRM services marked, YouTube not" "$(c GET /api/system/hdmi/apps | py 'm={a["id"]:a["drm"] for a in d["catalog"]}; print(m["netflix"], m["primevideo"], m["disneyplus"], m["youtube"])')" "True True True False"
check "Widevine off, offered from Google on amd64" "$(c GET /api/system/hdmi/apps | py 'w=d["widevine"]; print(w["installed"], w["method"], d["arch"])')" "False google amd64"
ROW="{\"row\":[{\"id\":\"netflix\",\"hidden\":[\"$USER_NAME\"]},{\"id\":\"youtube\"},{\"id\":\"emby\",\"server\":\"192.0.2.20:8096\"},{\"id\":\"kodi\"},{\"id\":\"twitch\"}]}"
check "row saved in order" "$(c PUT /api/system/hdmi/apps -d "$ROW" | py 'print([a["id"] for a in d["row"]])')" "['netflix', 'youtube', 'emby', 'kodi', 'twitch']"
check "media server address kept, with http" "$(c GET /api/system/hdmi/apps | py 'print([a["server"] for a in d["row"] if a["id"]=="emby"])')" "['http://192.0.2.20:8096']"
check "Kodi not installed: said" "$(c GET /api/system/hdmi/apps | py 'print([a["missing"] for a in d["row"] if a["id"]=="kodi"], d["kodi"])')" "['install'] False"
check "an account sees its row without the apps hidden for it" "$(u GET /api/tv/apps | py 'print([a["id"] for a in d["row"]])')" "['youtube', 'emby', 'kodi', 'twitch']"
check "administrators see the whole row" "$(c GET /api/tv/apps | py 'print([a["id"] for a in d["row"]])')" "['netflix', 'youtube', 'emby', 'kodi', 'twitch']"
REORDER="{\"row\":[{\"id\":\"twitch\"},{\"id\":\"netflix\",\"hidden\":[\"$USER_NAME\"]},{\"id\":\"youtube\"},{\"id\":\"emby\",\"server\":\"192.0.2.20:8096\"},{\"id\":\"kodi\"}]}"
check "reordered" "$(c PUT /api/system/hdmi/apps -d "$REORDER" | py 'print([a["id"] for a in d["row"]])')" "['twitch', 'netflix', 'youtube', 'emby', 'kodi']"
check "unknown app refused" "$(c PUT /api/system/hdmi/apps -d '{"row":[{"id":"evil"}]}' -w ' %{http_code}' | tr -d '\n')" "unknown app: evil\"} 400"
check "an app twice refused" "$(c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube"},{"id":"youtube"}]}' -w ' %{http_code}' | tr -d '\n')" "twice in the row\"} 400"
check "server address checked" "$(c PUT /api/system/hdmi/apps -d '{"row":[{"id":"emby","server":"ftp://192.0.2.20"}]}' -w ' %{http_code}' | tr -d '\n')" "invalid server address"
check "unknown account refused" "$(c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube","hidden":["nobody170"]}]}' -w ' %{http_code}' | tr -d '\n')" "unknown account: nobody170\"} 400"
check "an Android package name is checked" "$(c PUT /api/system/hdmi/apps -d '{"row":[{"id":"android:x;reboot"}]}' -o /dev/null -w '%{http_code}')" "400"
check "members cannot change the row" "$(u PUT /api/system/hdmi/apps -d "$ROW" -o /dev/null -w '%{http_code}')" "403"
check "members cannot read the TV settings" "$(u GET /api/system/hdmi/apps -o /dev/null -w '%{http_code}')" "403"
check "row unchanged by the refusals" "$(c GET /api/system/hdmi/apps | py 'print([a["id"] for a in d["row"]])')" "['twitch', 'netflix', 'youtube', 'emby', 'kodi']"

section "TV apps: what the runner starts"
cmdof() { local id=$1; shift; c GET "/api/system/hdmi/apps/$id/command" "$@"; }
check "YouTube: its TV interface, a TV user agent, its own profile" "$(cmdof youtube | py 'a=d["args"]; print(d["user"], a[-1], "--kiosk" in a, "--user-data-dir=/var/lib/strata-kiosk/apps/youtube" in a, any(x.startswith("--user-agent=") and "SMART-TV" in x for x in a))')" "strata-kiosk https://www.youtube.com/tv True True True"
check "Netflix: its own profile, certificates checked, no Widevine yet" "$(cmdof netflix | py 'a=d["args"]; print(a[-1], d["profile"], "--ignore-certificate-errors" in a, d["widevine"], d["files"])')" "https://www.netflix.com/browse /var/lib/strata-kiosk/apps/netflix False False {}"
check "Emby: the server given once" "$(cmdof emby | py 'print(d["url"], d["kind"])')" "http://192.0.2.20:8096/web/index.html server"
check "Kodi not installed: a plain answer" "$(cmdof kodi | tr -d '\n')" "Kodi is not installed"
check "an app outside the row" "$(cmdof plex -o /dev/null -w '%{http_code}')" "404"
check "no secret on any command line" "$(for a in youtube netflix emby twitch; do cmdof $a; done | grep -c -i -E 'hdmi\.token|Bearer|strata_kiosk=')" "0"
check "HDMI menu on (no display in the VM)" "$(c PUT /api/system/hdmi -d '{"enabled":true}' | py 'print(d["enabled"])')" "True"
for _ in $(seq 1 20); do vm 'sudo test -S /run/strata-hdmi/control.sock' && break; sleep 0.5; done
check "runner's control socket private to root" "$(vm 'sudo stat -c "%a %U" /run/strata-hdmi /run/strata-hdmi/control.sock' | tr '\n' ' ')" "700 root 600 root"
check "launch with no TV: a plain answer" "$(c POST /api/hdmi/apps/launch -d '{"id":"youtube"}' -w ' %{http_code}' | tr -d '\n')" "the TV menu is not running\"} 409"
check "an app hidden for the TV account cannot be launched" "$(c PUT /api/system/hdmi -d "{\"account\":\"$USER_NAME\",\"remote\":[\"$USER_NAME\"]}" >/dev/null; u POST /api/hdmi/apps/launch -d '{"id":"netflix"}' -w ' %{http_code}' | tr -d '\n')" "not in the TV's apps row\"} 404"
check "remote keys still answered with no app" "$(u POST /api/hdmi/remote/key -d '{"key":"ok"}')" '"sent":true'
check "back to the menu with no app shown" "$(u POST /api/hdmi/apps/home | tr -d '\n')" '"app":""'
check "phone remote: nothing shown on the TV" "$(u GET /api/hdmi/now | py 'print(repr(d["app"]))')" "''"
check "accounts not allowed cannot launch" "$(c PUT /api/system/hdmi -d '{"remote":[]}' >/dev/null; u POST /api/hdmi/apps/launch -d '{"id":"youtube"}' -o /dev/null -w '%{http_code}')" "403"
# The kiosk's token (removed when the menu is turned off): made again if needed.
tvtoken() { vm "sudo sh -c 'test -s /var/lib/strata/hdmi.token || (od -An -tx1 -N32 /dev/urandom | tr -d \" \n\" > /var/lib/strata/hdmi.token; chmod 600 /var/lib/strata/hdmi.token)'"; }
tvb() { tvtoken; vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -H \"Authorization: Bearer hdmi:\$T\" 'https://127.0.0.1:7443$1'"; }
check "the TV reads its own row (the TV account's)" "$(tvb /api/tv/apps | py 'print([a["id"] for a in d["row"]], d["widevine"], d["android"])')" "['twitch', 'youtube', 'emby', 'kodi'] False False"
check "the TV cannot launch through the API (its channel only)" "$(vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -o /dev/null -w '%{http_code}' -X POST -H 'X-Strata: 1' -H \"Authorization: Bearer hdmi:\$T\" https://127.0.0.1:7443/api/hdmi/apps/launch -d '{\"id\":\"youtube\"}'")" "403"
check "the TV cannot read the TV settings" "$(vm "T=\$(sudo cat /var/lib/strata/hdmi.token); curl -sk -o /dev/null -w '%{http_code}' -H \"Authorization: Bearer hdmi:\$T\" https://127.0.0.1:7443/api/system/hdmi/apps")" "403"
c PUT /api/system/hdmi -d '{"enabled":false,"account":"","remote":[]}' >/dev/null
check "runner stopped with the menu" "$(vm 'systemctl is-active strataos-hdmi.service')" "inactive"
check "daemon still running" "$(vm 'systemctl is-active strata')" "active"

section "Protected video (Widevine) against a fake update service"
check "members cannot turn it on" "$(u POST /api/system/hdmi/widevine/install -o /dev/null -w '%{http_code}')" "403"
# No network: a closed port stands for Google's servers out of reach.
vm "echo http://127.0.0.1:9/update | sudo tee /var/lib/strata/widevine.update-url >/dev/null"
check "offline: refused cleanly" "$(job "$(c POST /api/system/hdmi/widevine/install)")" "failed cannot reach Google's servers"
check "nothing installed" "$(c GET /api/system/hdmi/apps | py 'print(d["widevine"]["installed"])')" "False"
# A fake update service: the answer of update.googleapis.com and a CRX3
# package holding a real x86-64 library (the VM's /usr/bin/true stands for
# it). MODE=bad serves a package that differs from the announced SHA-256.
cat > "$TMP/e2e-widevine.py" <<'PYEOF'
import hashlib, io, json, struct, sys, zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
mode = open("/tmp/e2e-widevine.mode").read().strip()
VERSION = "4.11.0.0" if mode == "newer" else "4.10.9999.0"
z = io.BytesIO()
with zipfile.ZipFile(z, "w") as f:
    f.writestr("manifest.json", json.dumps({"name": "WidevineCdm", "version": VERSION}))
    f.writestr("LICENSE", "test")
    f.writestr("_platform_specific/linux_x64/libwidevinecdm.so", open("/usr/bin/true", "rb").read())
hdr = b"e2e header"
crx = b"Cr24" + struct.pack("<II", 3, len(hdr)) + hdr + z.getvalue()
served = crx + (b"tampered" if mode == "bad" else b"")
class H(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, body, ctype):
        self.send_response(200); self.send_header("Content-Type", ctype); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
    def do_POST(self):
        self.rfile.read(int(self.headers.get("Content-Length") or 0))
        ans = {"response": {"protocol": "3.1", "app": [{"appid": "oimompecagnajdejgnnjijobebaeigek", "status": "ok", "updatecheck": {"status": "ok",
               "urls": {"url": [{"codebase": "http://127.0.0.1:18170/dl/"}]},
               "manifest": {"version": VERSION, "packages": {"package": [{"name": "cdm.crx3", "hash_sha256": hashlib.sha256(crx).hexdigest(), "size": len(crx)}]}}}}]}}
        self.send(b")]}'\n" + json.dumps(ans).encode(), "application/json")
    def do_GET(self):
        self.send(served, "application/octet-stream")
ThreadingHTTPServer(("127.0.0.1", 18170), H).serve_forever()
PYEOF
./vm/vm.sh ssh 'cat > /tmp/e2e-widevine.py' < "$TMP/e2e-widevine.py" 2>/dev/null
wvserve() {
  vm "sudo systemctl stop e2e-widevine 2>/dev/null; sudo systemctl reset-failed e2e-widevine 2>/dev/null; echo $1 > /tmp/e2e-widevine.mode; sudo systemd-run --unit=e2e-widevine python3 /tmp/e2e-widevine.py >/dev/null 2>&1"
  for _ in $(seq 1 20); do vm 'curl -s -m 2 -o /dev/null http://127.0.0.1:18170/' && break; sleep 0.5; done
}
vm "echo http://127.0.0.1:18170/update | sudo tee /var/lib/strata/widevine.update-url >/dev/null"
wvserve bad
check "a file that differs from what was announced: refused" "$(job "$(c POST /api/system/hdmi/widevine/install)")" "failed the downloaded file does not match"
check "still nothing installed, nothing left behind" "$(c GET /api/system/hdmi/apps | py 'print(d["widevine"]["installed"])'; vm 'sudo ls -A /usr/local/lib/strata/widevine 2>/dev/null | wc -l')" "False
0"
wvserve good
check "a matching package: installed" "$(job "$(c POST /api/system/hdmi/widevine/install)")" "success"
check "version shown" "$(c GET /api/system/hdmi/apps | py 'w=d["widevine"]; print(w["installed"], w["version"])')" "True 4.10.9999.0"
check "library in place, readable by the kiosk account" "$(vm 'sudo -u strata-kiosk test -r /usr/local/lib/strata/widevine/WidevineCdm/_platform_specific/linux_x64/libwidevinecdm.so && echo readable')" "readable"
check "Netflix now gets the CDM" "$(cmdof netflix | py 'print(d["widevine"], d["files"].get("WidevineCdm/latest-component-updated-widevine-cdm"))')" 'True {"Path":"/usr/local/lib/strata/widevine/WidevineCdm"}'
# The weekly check, now: Google has nothing newer, then a newer one.
check "weekly check: nothing newer" "$(job "$(c POST /api/system/hdmi/widevine/check)")" "success"
check "the check is recorded, same version" "$(c GET /api/system/hdmi/apps | py 'print(d["widevine"]["version"], d["updates"]["widevine"]["latest"], bool(d["updates"]["widevine"]["checked"]))')" "4.10.9999.0 4.10.9999.0 True"
wvserve newer
check "weekly check: a newer Widevine replaces it" "$(job "$(c POST /api/system/hdmi/widevine/check)")" "success"
check "newer version installed in place" "$(c GET /api/system/hdmi/apps | py 'print(d["widevine"]["version"], d["updates"]["widevine"]["latest"])'; vm 'sudo ls -A /usr/local/lib/strata/widevine')" "4.11.0.0 4.11.0.0
WidevineCdm"
check "members cannot check it" "$(u POST /api/system/hdmi/widevine/check -o /dev/null -w '%{http_code}')" "403"
check "the TV knows" "$(c PUT /api/system/hdmi -d "{\"account\":\"$USER_NAME\"}" >/dev/null; tvb /api/tv/apps | py 'print(d["widevine"])')" "True"
c PUT /api/system/hdmi -d '{"account":""}' >/dev/null
check "members cannot remove it" "$(u DELETE /api/system/hdmi/widevine -o /dev/null -w '%{http_code}')" "403"
check "removed" "$(c DELETE /api/system/hdmi/widevine | py 'print(d["installed"])'; c GET /api/system/hdmi/apps | py 'print(d["widevine"]["installed"])')" "False
False"
vm "sudo systemctl stop e2e-widevine; rm -f /tmp/e2e-widevine.py /tmp/e2e-widevine.mode; sudo rm -f /var/lib/strata/widevine.update-url"
c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube"}]}' >/dev/null

section "TV apps: the app list updates itself (signed)"
# A throwaway key made here (never the real archive key), trusted by the
# VM's test keyring only; the published site stands in a local server of
# the VM. The NAS must refuse an unsigned or badly signed list and an older
# one, and take a newer signed one.
TVG="$TMP/e2e-tvgnupg"; TVS="$TMP/e2e-tvcat"
mkdir -p "$TVG" "$TVS/tv" && chmod 700 "$TVG"
GNUPGHOME="$TVG" gpg --batch --quiet --passphrase '' --quick-gen-key "E2E throwaway <e2e@example.invalid>" ed25519 sign never 2>/dev/null
GNUPGHOME="$TVG" gpg --batch --export > "$TMP/e2e-tvkey.gpg"
BUILTIN=$(c GET /api/system/hdmi/apps | py 'print(d["updates"]["version"])')
tvcat() { # tvcat <version delta> <file>: the built-in list, without Arte, with one more app
  python3 -I - "$BUILTIN" "$1" "$2" <<'PYEOF'
import json, sys
c = json.load(open("backend/internal/tvapps/catalog.json"))
c["version"] = int(sys.argv[1]) + int(sys.argv[2])
c["apps"] = [a for a in c["apps"] if a["id"] != "arte"]
c["apps"].insert(0, {"id": "e2etube", "name": "E2E Tube", "kind": "web", "group": "video", "url": "https://tube.example", "color": "#123456", "text": "#FFFFFF"})
json.dump(c, open(sys.argv[3], "w"))
PYEOF
}
tvsign() { GNUPGHOME="$TVG" gpg --batch --yes --armor --detach-sign -o "$2" "$1" 2>/dev/null; }
tvput() { # tvput <catalog> [<signature>]: what the fake site serves
  vm "rm -rf /tmp/e2e-tvcat; mkdir -p /tmp/e2e-tvcat/tv"
  ./vm/vm.sh ssh 'cat > /tmp/e2e-tvcat/tv/catalog.json' < "$1" 2>/dev/null
  [ -n "${2:-}" ] && ./vm/vm.sh ssh 'cat > /tmp/e2e-tvcat/tv/catalog.json.asc' < "$2" 2>/dev/null
  true
}
tvcheck() { c POST /api/tv/apps/check; } # an administrator checks at once
./vm/vm.sh ssh 'sudo tee /var/lib/strata/tv-catalog.test-keyring.gpg >/dev/null' < "$TMP/e2e-tvkey.gpg" 2>/dev/null
vm "sudo chmod 644 /var/lib/strata/tv-catalog.test-keyring.gpg; echo http://127.0.0.1:18171/tv/catalog.json | sudo tee /var/lib/strata/tv-catalog.url >/dev/null"
vm "sudo systemctl stop e2e-tvcat 2>/dev/null; sudo systemctl reset-failed e2e-tvcat 2>/dev/null; mkdir -p /tmp/e2e-tvcat; sudo systemd-run --unit=e2e-tvcat python3 -m http.server --bind 127.0.0.1 --directory /tmp/e2e-tvcat 18171 >/dev/null 2>&1"
c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube"},{"id":"arte"}]}' >/dev/null
tvcat 1 "$TVS/tv/catalog.json"
tvput "$TVS/tv/catalog.json"
check "unsigned list: refused" "$(tvcheck | py 'print(d["updated"], d["error"])')" "False the app list has no signature: ignored"
printf '{"version":1}' > "$TVS/other.json"; tvsign "$TVS/other.json" "$TVS/bad.asc"
tvput "$TVS/tv/catalog.json" "$TVS/bad.asc"
check "badly signed list (another file's signature): refused" "$(tvcheck | py 'print(d["updated"], d["error"])')" "False the downloaded app list is not signed by StrataOS: ignored"
check "still the built-in list" "$(c GET /api/system/hdmi/apps | py 'u=d["updates"]; print(u["source"], u["version"]=='"$BUILTIN"', "arte" in [a["id"] for a in d["catalog"]])')" "builtin True True"
tvcat 0 "$TVS/same.json"; tvsign "$TVS/same.json" "$TVS/same.json.asc"
tvput "$TVS/same.json" "$TVS/same.json.asc"
check "signed but not newer: nothing to do" "$(tvcheck | py 'print(d["updated"], repr(d["error"]))')" "False ''"
tvsign "$TVS/tv/catalog.json" "$TVS/tv/catalog.json.asc"
tvput "$TVS/tv/catalog.json" "$TVS/tv/catalog.json.asc"
check "newer signed list: taken" "$(tvcheck | py 'print(d["updated"], d["added"], d["version"]=='"$BUILTIN"'+1)')" "True 1 True"
check "the new app is in the store, Arte left it" "$(c GET /api/tv/apps | py 'ids=[a["id"] for a in d["catalog"]]; print("e2etube" in ids, "arte" in ids)')" "True False"
check "Arte stays in the row, marked, and still starts" "$(c GET /api/tv/apps | py 'print([(a["id"], a["removed"]) for a in d["row"]])'; cmdof arte | py 'print(d["url"])')" "[('youtube', False), ('arte', True)]
https://www.arte.tv"
check "settings: downloaded list, its date" "$(c GET /api/system/hdmi/apps | py 'u=d["updates"]; print(u["source"], bool(u["updated"]), repr(u["error"]))')" "downloaded True ''"
check "the list is kept, root's only" "$(vm 'sudo stat -c "%U %a" /var/lib/strata/tv-catalog.json /var/lib/strata/tv-catalog.json.asc' | tr '\n' ' ')" "root 644 root 644"
tvcat -1 "$TVS/old.json"; tvsign "$TVS/old.json" "$TVS/old.json.asc"
tvput "$TVS/old.json" "$TVS/old.json.asc"
check "an older signed list: never back" "$(tvcheck | py 'print(d["updated"], d["version"]=='"$BUILTIN"'+1)')" "False True"
vm "sudo systemctl restart strata"; sleep 3; wait_api
check "after a restart: the downloaded list, checked again" "$(c GET /api/system/hdmi/apps | py 'u=d["updates"]; print(u["source"], u["version"]=='"$BUILTIN"'+1)')" "downloaded True"
check "tampered on disk: the built-in list again" "$(vm "sudo sed -i 's/E2E Tube/Evil Tube/' /var/lib/strata/tv-catalog.json && sudo systemctl restart strata"; sleep 3; wait_api; c GET /api/system/hdmi/apps | py 'u=d["updates"]; print(u["source"], u["version"]=='"$BUILTIN"')')" "builtin True"
check "turning the automatic updates off" "$(c PUT /api/system/hdmi/apps -d '{"autoUpdate":false}' >/dev/null; c GET /api/system/hdmi/apps | py 'print(d["updates"]["auto"])')" "False"
check "and on again" "$(c PUT /api/system/hdmi/apps -d '{"autoUpdate":true}' >/dev/null; c GET /api/system/hdmi/apps | py 'print(d["updates"]["auto"])')" "True"
check "members cannot change it" "$(u PUT /api/system/hdmi/apps -d '{"autoUpdate":false}' -o /dev/null -w '%{http_code}')" "403"
vm "sudo systemctl stop e2e-tvcat; rm -rf /tmp/e2e-tvcat; sudo rm -f /var/lib/strata/tv-catalog.url /var/lib/strata/tv-catalog.test-keyring.gpg /var/lib/strata/tv-catalog.json /var/lib/strata/tv-catalog.json.asc /var/lib/strata/tv-catalog-kept.json /var/lib/strata/tv-catalog-meta.json; sudo systemctl restart strata"
sleep 3; wait_api
c PUT /api/system/hdmi/apps -d '{"row":[{"id":"youtube"}]}' >/dev/null
check "back to the built-in list" "$(c GET /api/system/hdmi/apps | py 'print(d["updates"]["source"])')" "builtin"
check "members: at most one check a minute" "$(u POST /api/tv/apps/check >/dev/null; u POST /api/tv/apps/check | py 'print(d["updated"])')" "False"
