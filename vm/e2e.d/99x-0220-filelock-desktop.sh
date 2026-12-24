# shellcheck shell=bash
# 0.22: the limits of the 0.21 file locks. The desktop app locks and
# unlocks through its device token (source "desktop", the same rules as the
# web: owner, administrator break); the global search finds files by the
# name of their shared label, only among what the caller may open; WebDAV
# locks survive a restart of the daemon (the client keeps writing with its
# token, the others stay refused) and an expired one is dropped.
section "File locks from the desktop app, search by label, WebDAV locks kept"
LD=/srv/strata/main/LockDesk
G6=$(mktemp)
g6() { local m=$1 p=$2; shift 2; curl -s -b "$G6" -c "$G6" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
fup6() { local jar=$1 p=$2; shift 2; curl -s -b "$jar" -c "$jar" -X POST -H 'X-Strata: 1' "$B$p" "$@"; }
c POST /api/users -d '{"username":"lockgus","password":"Lock-Gus-Pass-1","role":"user","groups":[]}' >/dev/null
c POST /api/users -d '{"username":"lockhal","password":"Lock-Hal-Pass-1","role":"user","groups":[]}' >/dev/null
g6 POST /api/login -d '{"username":"lockgus","password":"Lock-Gus-Pass-1"}' >/dev/null
check "team share" "$(c POST /api/shares -d "{\"name\":\"LockDesk\",\"path\":\"$LD\",\"smb\":true,\"browseable\":true,\"permissions\":{\"$USER_NAME\":\"rw\",\"lockgus\":\"rw\"}}")" '"name":"LockDesk"'
check "private share of hal" "$(c POST /api/shares -d '{"name":"LockHal","path":"/srv/strata/main/LockHal","smb":false,"browseable":true,"permissions":{"lockhal":"rw"}}')" '"name":"LockHal"'
u POST /api/files/mkdir -d "{\"path\":\"$LD/Prices\"}" >/dev/null
echo v1 >"$TMP/quote.ods"
fup6 "$J2" "/api/files/upload?path=$LD" -F "file=@$TMP/quote.ods" >/dev/null
fup6 "$J2" "/api/files/upload?path=$LD/Prices" -F "file=@$TMP/quote.ods;filename=list.ods" >/dev/null
F=$LD/quote.ods

# The desktop app: a computer paired with the account of alice.
pc6() { curl -s -X POST "$B/api/mobile/pair" -H 'Content-Type: application/json' -d "$1"; }
SC=$(u POST /api/me/devices/pairing -d "{\"password\":\"$USER_PASS\"}" | py 'print(d.get("short",""))')
DT=$(pc6 "{\"pairingCode\":\"$SC\",\"deviceName\":\"e2e-lockpc\",\"kind\":\"desktop\",\"os\":\"Linux\"}" | py 'print(d.get("token",""))')
check "a computer paired" "$DT" "stdev_"
dv6() { local m=$1 p=$2; shift 2; curl -s -X "$m" -H "Authorization: Bearer $DT" -H 'Content-Type: application/json' "$B$p" "$@"; }
check "the app learns the NAS has locks and labels" "$(dv6 GET /api/mobile/info | py 'print("locks" in d["features"], "labels" in d["features"])')" "True True"
check "the app locks a file (source desktop)" "$(dv6 POST /api/files/lock -d "{\"path\":\"$F\",\"hours\":1}" | py 'print(d["lock"]["owner"], d["lock"]["source"], d["lock"]["mine"])')" "$USER_NAME desktop True"
check "the dialog of the app sees it as alice's" "$(dv6 GET "/api/files/lock?path=$F" | py 'print(d["canUnlock"], d.get("canBreak"))')" "True False"
check "gus sees who locked it and from where" "$(g6 GET "/api/files?path=$LD" | py 'print([(e["lock"]["owner"], e["lock"]["source"]) for e in d["entries"] if e["name"]=="quote.ods"])')" "[('$USER_NAME', 'desktop')]"
check "gus cannot replace it (423)" "$(fup6 "$G6" "/api/files/upload?path=$LD" -F "file=@$TMP/quote.ods" -o /dev/null -w '%{http_code}')" "423"
check "the followed folder lists it" "$(dv6 GET "/api/sync/locks?folder=$LD" | py 'print([(l["path"], l["mine"], l["source"]) for l in d["locks"]])')" "[('quote.ods', True, 'desktop')]"
check "the app unlocks it" "$(dv6 POST /api/files/unlock -d "{\"path\":\"$F\"}" -o /dev/null -w '%{http_code}')" "200"
check "gus can change it now" "$(fup6 "$G6" "/api/files/upload?path=$LD" -F "file=@$TMP/quote.ods" -o /dev/null -w '%{http_code}')" "200"
# gus locks it; alice's app may not unlock it, nor break it (not an administrator).
g6 POST /api/files/lock -d "{\"path\":\"$F\"}" >/dev/null
check "alice's app cannot unlock gus's lock" "$(dv6 POST /api/files/unlock -d "{\"path\":\"$F\",\"force\":true}" -o /dev/null -w '%{http_code}')" "403"
check "alice's app cannot write it (423)" "$(dv6 POST /api/files/rename -d "{\"from\":\"$F\",\"to\":\"$LD/x.ods\"}" -o /dev/null -w '%{http_code}')" "423"
check "the administrator breaks it" "$(c POST /api/files/unlock -d "{\"path\":\"$F\",\"force\":true}" -o /dev/null -w '%{http_code}')" "200"

# Global search by label.
TC=$(u POST /api/files/labels -d "{\"path\":\"$LD\",\"name\":\"To check\",\"color\":\"red\"}" | py 'print(d["id"])')
u POST /api/files/labels/set -d "{\"paths\":[\"$F\",\"$LD/Prices/list.ods\"],\"label\":\"$TC\",\"on\":true}" >/dev/null
echo secret >"$TMP/hal.txt"
H6=$(mktemp)
curl -s -b "$H6" -c "$H6" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"lockhal","password":"Lock-Hal-Pass-1"}' >/dev/null
fup6 "$H6" "/api/files/upload?path=/srv/strata/main/LockHal" -F "file=@$TMP/hal.txt" >/dev/null
HC=$(curl -s -b "$H6" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/files/labels" -d '{"path":"/srv/strata/main/LockHal","name":"To check","color":"blue"}' | py 'print(d["id"])')
curl -s -b "$H6" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/files/labels/set" -d "{\"paths\":[\"/srv/strata/main/LockHal/hal.txt\"],\"label\":\"$HC\",\"on\":true}" >/dev/null
check "gus finds the files by their label" "$(g6 GET '/api/files/labeled?q=to%20check' | py 'h=[h for h in d["hits"] if "/LockDesk/" in h["path"] or "/LockHal/" in h["path"]]; print(sorted(x["name"] for x in h), sorted({x["label"]["color"] for x in h}))')" "['list.ods', 'quote.ods'] ['red']"
check "accents do not matter" "$(g6 GET '/api/files/labeled?q=CH%C3%89CK' | py 'print(sum(1 for h in d["hits"] if "/LockDesk/" in h["path"]))')" "2"
check "hal finds only his own" "$(curl -s -b "$H6" -H 'X-Strata: 1' "$B/api/files/labeled?q=check" | py 'print([h["name"] for h in d["hits"] if "/LockDesk/" in h["path"] or "/LockHal/" in h["path"]])')" "['hal.txt']"
check "the administrator finds all three" "$(c GET '/api/files/labeled?q=check&limit=50' | py 'print(sum(1 for h in d["hits"] if "/LockDesk/" in h["path"] or "/LockHal/" in h["path"]))')" "3"
check "the desktop app's token works too" "$(dv6 GET '/api/files/labeled?q=check&limit=1' | py 'print(len(d["hits"]))')" "1"
check "one letter is refused" "$(g6 GET '/api/files/labeled?q=c' -o /dev/null -w '%{http_code}')" "400"
rm -f "$H6"

# WebDAV locks survive a restart of the daemon.
FS6=$(c GET /api/fileservices | py 'import json; print(json.dumps(d["config"]))')
c PUT /api/fileservices -d "$(echo "$FS6" | py 'import json; d["webdav"]=True; print(json.dumps(d))')" >/dev/null
GA="lockgus:Lock-Gus-Pass-1"
echo draft >"$TMP/draft.txt"
curl -s -o /dev/null -T "$TMP/draft.txt" -u "$GA" "$B/dav/LockDesk/draft.txt"
LK='<?xml version="1.0"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner>LibreOffice</D:owner></D:lockinfo>'
TOK=$(curl -s -D - -o /dev/null -X LOCK -u "$GA" -H 'Timeout: Second-3600' -H 'Content-Type: application/xml' --data "$LK" "$B/dav/LockDesk/draft.txt" | tr -d '\r' | sed -n 's/^Lock-Token: <\(.*\)>$/\1/Ip')
check "WebDAV: gus locks draft.txt" "$TOK" "urn:uuid:"
vm "sudo systemctl restart strata" >/dev/null
wait_api
c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" >/dev/null
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
g6 POST /api/login -d '{"username":"lockgus","password":"Lock-Gus-Pass-1"}' >/dev/null
check "the WebDAV lock is still there after the restart" "$(u GET "/api/files/lock?path=$LD/draft.txt" | py 'print(d["lock"]["owner"], d["lock"]["source"])')" "lockgus webdav"
check "alice still cannot change it" "$(fup6 "$J2" "/api/files/upload?path=$LD" -F "file=@$TMP/draft.txt" -o /dev/null -w '%{http_code}')" "423"
check "gus saves with his token after the restart" "$(curl -s -o /dev/null -w '%{http_code}' -T "$TMP/draft.txt" -H "If: (<$TOK>)" -u "$GA" "$B/dav/LockDesk/draft.txt")" "20"
check "gus refreshes it" "$(curl -s -o /dev/null -w '%{http_code}' -X LOCK -H "If: (<$TOK>)" -H 'Timeout: Second-600' -u "$GA" "$B/dav/LockDesk/draft.txt")" "200"
check "WebDAV UNLOCK after the restart frees it" "$(curl -s -o /dev/null -w '%{http_code}' -X UNLOCK -H "Lock-Token: <$TOK>" -u "$GA" "$B/dav/LockDesk/draft.txt"; u GET "/api/files/lock?path=$LD/draft.txt" | py 'print(d["lock"])')" "204None"
# An expired WebDAV lock is dropped at start.
TOK=$(curl -s -D - -o /dev/null -X LOCK -u "$GA" -H 'Timeout: Second-3600' -H 'Content-Type: application/xml' --data "$LK" "$B/dav/LockDesk/draft.txt" | tr -d '\r' | sed -n 's/^Lock-Token: <\(.*\)>$/\1/Ip')
SAVED=$(vm "sudo grep -c '$TOK' /var/lib/strata/filelock/locks.json")
SHOWN=$(u GET "/api/files/lock?path=$LD/draft.txt" | grep -c "$TOK")
check "the token is saved, not shown" "$SAVED $SHOWN" "1 0"
vm "sudo systemctl stop strata && sudo sed -i 's/\"expires\":\"[^\"]*\"/\"expires\":\"2020-01-01T00:00:00Z\"/g' /var/lib/strata/filelock/locks.json && sudo systemctl start strata" >/dev/null
wait_api
c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" >/dev/null
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
check "an expired WebDAV lock is gone" "$(u GET "/api/files/lock?path=$LD/draft.txt" | py 'print(d["lock"])')" "None"
check "and its token is out of the file" "$(vm "sudo grep -c '$TOK' /var/lib/strata/filelock/locks.json")" "0"
c PUT /api/fileservices -d "$FS6" >/dev/null

# Clean up.
DID=$(u GET /api/me/devices | py 'print([x["id"] for x in d if x["name"]=="e2e-lockpc"][-1])')
u DELETE "/api/me/devices/$DID" >/dev/null
c DELETE /api/shares/LockDesk >/dev/null
c DELETE /api/shares/LockHal >/dev/null
c DELETE /api/users/lockgus >/dev/null
c DELETE /api/users/lockhal >/dev/null
vm "sudo rm -rf $LD /srv/strata/main/LockHal" >/dev/null
rm -f "$G6"
