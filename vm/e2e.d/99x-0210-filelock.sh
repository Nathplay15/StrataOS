# shellcheck shell=bash
# 0.21: file locking and shared labels (api/h_filelock.go). A lock taken in
# the file manager makes the file read-only for every other account
# (administrators included) through the file manager, WebDAV and the Sync
# API (423), until it is unlocked, broken by an administrator or expired; a
# WebDAV LOCK is a lock of the NAS too. Labels are shared per shared folder:
# those who can write change them, those who can read see and filter.
section "File locking and shared labels"
F5=$(mktemp)
f5() { local m=$1 p=$2; shift 2; curl -s -b "$F5" -c "$F5" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
# Uploads are multipart: without the JSON content type of c, u and f5.
fup() { local jar=$1 p=$2; shift 2; curl -s -b "$jar" -c "$jar" -X POST -H 'X-Strata: 1' "$B$p" "$@"; }
c POST /api/users -d '{"username":"lockbob","password":"Lock-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
c POST /api/users -d '{"username":"lockcarol","password":"Lock-Carol-Pass-1","role":"user","groups":[]}' >/dev/null
f5 POST /api/login -d '{"username":"lockbob","password":"Lock-Bob-Pass-1"}' >/dev/null
check "team share" "$(c POST /api/shares -d "{\"name\":\"LockTeam\",\"path\":\"/srv/strata/main/LockTeam\",\"smb\":true,\"browseable\":true,\"permissions\":{\"$USER_NAME\":\"rw\",\"lockbob\":\"rw\",\"lockcarol\":\"ro\"}}")" '"name":"LockTeam"'
LT=/srv/strata/main/LockTeam
u POST /api/files/mkdir -d "{\"path\":\"$LT/Plans\"}" >/dev/null
echo v1 >"$TMP/budget.ods"
fup "$J2" "/api/files/upload?path=$LT" -F "file=@$TMP/budget.ods" >/dev/null
fup "$J2" "/api/files/upload?path=$LT/Plans" -F "file=@$TMP/budget.ods;filename=house.pdf" >/dev/null
F=$LT/budget.ods

# Locks in the file manager.
check "alice locks the file" "$(u POST /api/files/lock -d "{\"path\":\"$F\",\"hours\":2,\"note\":\"prices\"}" | py 'print(d["lock"]["owner"], d["lock"]["mine"], d["lock"]["note"])')" "alice True prices"
check "bob sees who locked it" "$(f5 GET "/api/files?path=$LT" | py 'print([(e["lock"]["owner"], e["lock"]["mine"]) for e in d["entries"] if e["name"]=="budget.ods"])')" "[('alice', False)]"
check "bob cannot replace it (423)" "$(fup "$F5" "/api/files/upload?path=$LT" -F "file=@$TMP/budget.ods" -o /dev/null -w '%{http_code}')" "423"
check "bob cannot rename it" "$(f5 POST /api/files/rename -d "{\"from\":\"$F\",\"to\":\"$LT/x.ods\"}" | py 'print(d["error"])')" "locked by alice"
check "bob cannot delete it" "$(f5 POST /api/files/trash -d "{\"paths\":[\"$F\"]}" -o /dev/null -w '%{http_code}')" "423"
check "bob cannot save it in the editor" "$(f5 GET "/api/files/content?path=$F" | py 'print(d.get("readOnlyReason",""))' 2>/dev/null)" "locked by alice"
check "bob can still read it" "$(f5 GET "/api/files/download?path=$F")" "v1"
check "bob cannot unlock it" "$(f5 POST /api/files/unlock -d "{\"path\":\"$F\",\"force\":true}" -o /dev/null -w '%{http_code}')" "403"
check "the administrator cannot write it either" "$(fup "$J" "/api/files/upload?path=$LT" -F "file=@$TMP/budget.ods" -o /dev/null -w '%{http_code}')" "423"
check "nor delete the share's folder holding it" "$(c POST /api/files/trash -d "{\"paths\":[\"$LT/Plans\",\"$F\"]}" -o /dev/null -w '%{http_code}')" "423"
check "alice keeps full access" "$(echo v2 >"$TMP/budget.ods"; fup "$J2" "/api/files/upload?path=$LT" -F "file=@$TMP/budget.ods" -o /dev/null -w '%{http_code}')" "200"
check "the lock follows alice's rename" "$(u POST /api/files/rename -d "{\"from\":\"$F\",\"to\":\"$LT/budget-2027.ods\"}" >/dev/null; f5 GET "/api/files/lock?path=$LT/budget-2027.ods" | py 'print(d["lock"]["owner"])')" "alice"
F=$LT/budget-2027.ods
check "own locks listed" "$(u GET /api/files/locks | py 'print([l["path"] for l in d["locks"]])')" "budget-2027.ods"
check "administrators see every lock" "$(c GET /api/files/locks | py 'print(len(d["locks"]) >= 1, "open" in d)')" "True True"

# Sync API (desktop app).
check "sync feature advertised" "$(f5 GET /api/sync/info)" '"locks"'
check "sync: the lock in the folder" "$(f5 GET "/api/sync/locks?folder=$LT" | py 'print([(l["path"], l["owner"], l["mine"]) for l in d["locks"]])')" "[('budget-2027.ods', 'alice', False)]"
check "sync: bob's delete refused (423)" "$(f5 POST /api/sync/delete -d "{\"folder\":\"$LT\",\"path\":\"budget-2027.ods\",\"ifMatch\":\"*\"}" -o /dev/null -w '%{http_code}')" "423"
check "sync: bob's replace refused (423)" "$(f5 POST /api/mobile/uploads -d "{\"folder\":\"$LT\",\"name\":\"budget-2027.ods\",\"size\":3,\"sync\":true,\"replace\":true,\"ifMatch\":\"*\"}" -o /dev/null -w '%{http_code}')" "423"

# WebDAV.
FS0=$(c GET /api/fileservices | py 'import json; print(json.dumps(d["config"]))')
c PUT /api/fileservices -d "$(echo "$FS0" | py 'import json; d["webdav"]=True; print(json.dumps(d))')" >/dev/null
BA="lockbob:Lock-Bob-Pass-1"
check "WebDAV: bob's PUT refused (423)" "$(curl -s -o /dev/null -w '%{http_code}' -T "$TMP/budget.ods" -u "$BA" "$B/dav/LockTeam/budget-2027.ods")" "423"
check "WebDAV: bob's LOCK refused (423)" "$(curl -s -o /dev/null -w '%{http_code}' -X LOCK -u "$BA" -H 'Content-Type: application/xml' --data '<?xml version="1.0"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype></D:lockinfo>' "$B/dav/LockTeam/budget-2027.ods")" "423"
echo plan >"$TMP/plan.txt"
curl -s -o /dev/null -T "$TMP/plan.txt" -u "$BA" "$B/dav/LockTeam/plan.txt"
TOK=$(curl -s -D - -o /dev/null -X LOCK -u "$BA" -H 'Timeout: Second-600' -H 'Content-Type: application/xml' --data '<?xml version="1.0"?><D:lockinfo xmlns:D="DAV:"><D:lockscope><D:exclusive/></D:lockscope><D:locktype><D:write/></D:locktype><D:owner>LibreOffice</D:owner></D:lockinfo>' "$B/dav/LockTeam/plan.txt" | tr -d '\r' | sed -n 's/^Lock-Token: <\(.*\)>$/\1/Ip')
check "WebDAV: bob locks plan.txt" "${TOK:+a lock token}" "a lock token"
check "a WebDAV lock is a lock of the NAS" "$(u GET "/api/files/lock?path=$LT/plan.txt" | py 'print(d["lock"]["owner"], d["lock"]["source"])')" "lockbob webdav"
check "alice cannot change bob's WebDAV-locked file" "$(fup "$J2" "/api/files/upload?path=$LT" -F "file=@$TMP/plan.txt" -o /dev/null -w '%{http_code}')" "423"
check "bob writes with his token" "$(curl -s -o /dev/null -w '%{http_code}' -T "$TMP/plan.txt" -H "If: (<$TOK>)" -u "$BA" "$B/dav/LockTeam/plan.txt")" "201"
check "WebDAV UNLOCK frees it" "$(curl -s -o /dev/null -w '%{http_code}' -X UNLOCK -H "Lock-Token: <$TOK>" -u "$BA" "$B/dav/LockTeam/plan.txt"; u GET "/api/files/lock?path=$LT/plan.txt" | py 'print(d["lock"])')" "204None"
c PUT /api/fileservices -d "$FS0" >/dev/null

# Breaking and expiry.
check "the administrator breaks alice's lock" "$(c POST /api/files/unlock -d "{\"path\":\"$F\",\"force\":true}" -o /dev/null -w '%{http_code}')" "200"
check "the break is logged" "$(c GET '/api/system/events?limit=50' | grep -c "Broke the lock of alice")" "1"
check "bob can rename it now" "$(f5 POST /api/files/rename -d "{\"from\":\"$F\",\"to\":\"$LT/budget.ods\"}" -o /dev/null -w '%{http_code}')" "200"
F=$LT/budget.ods
check "a folder lock covers its content" "$(u POST /api/files/lock -d "{\"path\":\"$LT/Plans\"}" >/dev/null; f5 POST /api/files/trash -d "{\"paths\":[\"$LT/Plans/house.pdf\"]}" -o /dev/null -w '%{http_code}')" "423"
u POST /api/files/unlock -d "{\"path\":\"$LT/Plans\"}" >/dev/null
check "a lock longer than 7 days is refused" "$(u POST /api/files/lock -d "{\"path\":\"$F\",\"hours\":200}" -o /dev/null -w '%{http_code}')" "400"
check "a shared folder itself cannot be locked" "$(u POST /api/files/lock -d "{\"path\":\"$LT\"}" -o /dev/null -w '%{http_code}')" "403"
# Expiry: a lock saved as expired is gone after a restart of the daemon.
u POST /api/files/lock -d "{\"path\":\"$F\",\"hours\":1}" >/dev/null
vm "sudo systemctl stop strata && sudo sed -i 's/\"expires\":\"[^\"]*\"/\"expires\":\"2020-01-01T00:00:00Z\"/g' /var/lib/strata/filelock/locks.json && sudo systemctl start strata" >/dev/null
wait_api
c POST /api/login -d "{\"username\":\"$ADMIN_USER\",\"password\":\"$ADMIN_PASS\"}" >/dev/null
u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
f5 POST /api/login -d '{"username":"lockbob","password":"Lock-Bob-Pass-1"}' >/dev/null
check "an expired lock is gone" "$(f5 GET "/api/files/lock?path=$F" | py 'print(d["lock"])')" "None"

# Labels.
FC=$(mktemp)
fc() { local m=$1 p=$2; shift 2; curl -s -b "$FC" -c "$FC" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
fc POST /api/login -d '{"username":"lockcarol","password":"Lock-Carol-Pass-1"}' >/dev/null
check "carol (read only) cannot create a label" "$(fc POST /api/files/labels -d "{\"path\":\"$LT\",\"name\":\"Urgent\",\"color\":\"red\"}" -o /dev/null -w '%{http_code}')" "403"
check "carol cannot lock either" "$(fc POST /api/files/lock -d "{\"path\":\"$F\"}" -o /dev/null -w '%{http_code}')" "403"
URG=$(u POST /api/files/labels -d "{\"path\":\"$LT\",\"name\":\"Urgent\",\"color\":\"red\"}" | py 'print(d["id"])')
check "label created" "${#URG}" "16"
check "same name refused" "$(f5 POST /api/files/labels -d "{\"path\":\"$LT\",\"name\":\"urgent\",\"color\":\"blue\"}" -o /dev/null -w '%{http_code}')" "409"
check "unknown colour refused" "$(f5 POST /api/files/labels -d "{\"path\":\"$LT\",\"name\":\"X\",\"color\":\"#f00\"}" -o /dev/null -w '%{http_code}')" "400"
check "bob puts it on two items" "$(f5 POST /api/files/labels/set -d "{\"paths\":[\"$F\",\"$LT/Plans/house.pdf\"],\"label\":\"$URG\",\"on\":true}" -o /dev/null -w '%{http_code}')" "200"
check "carol sees the labels in the listing" "$(fc GET "/api/files?path=$LT" | py "print([e['name'] for e in d['entries'] if '$URG' in e.get('labels',[])], d['canLabel'])")" "['budget.ods'] False"
check "search by label in the whole folder" "$(fc GET "/api/files/labels/find?path=$LT&label=$URG" | py 'print(sorted(e["name"] for e in d["entries"]))')" "['budget.ods', 'house.pdf']"
check "labels follow a rename" "$(u POST /api/files/rename -d "{\"from\":\"$LT/Plans\",\"to\":\"$LT/Old plans\"}" >/dev/null; fc GET "/api/files/labels/find?path=$LT&label=$URG" | py 'print(sorted(e["path"] for e in d["entries"]))')" "Old plans/house.pdf"
FD=$(mktemp)
c POST /api/users -d '{"username":"lockdave","password":"Lock-Dave-Pass-1","role":"user","groups":[]}' >/dev/null
curl -s -b "$FD" -c "$FD" -X POST -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B/api/login" -d '{"username":"lockdave","password":"Lock-Dave-Pass-1"}' >/dev/null
check "an account without access sees no label" "$(curl -s -o /dev/null -w '%{http_code}' -b "$FD" -H 'X-Strata: 1' "$B/api/files/labels?path=$LT")" "403"
check "nor the locks of the share" "$(curl -s -o /dev/null -w '%{http_code}' -b "$FD" -H 'X-Strata: 1' "$B/api/files/lock?path=$F")" "403"
rm -f "$FD"
c DELETE /api/users/lockdave >/dev/null
check "label deleted, taken off the items" "$(u DELETE "/api/files/labels/$URG?path=$LT" -o /dev/null; fc GET "/api/files/labels/find?path=$LT&label=$URG" | py 'print(len(d["entries"]))')" "0"

# Clean up.
c DELETE /api/shares/LockTeam >/dev/null
c DELETE /api/users/lockbob >/dev/null
c DELETE /api/users/lockcarol >/dev/null
vm "sudo rm -rf /srv/strata/main/LockTeam" >/dev/null
rm -f "$F5" "$FC"
