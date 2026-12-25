# shellcheck shell=bash
# 0.23 Files app (new layout): what its toolbar and the Recycle bin and
# Snapshots windows ask of the API, as a plain user. Copy / Cut / Paste go
# through POST /api/files/copy (a job; a name already taken gets " (2)",
# nothing is overwritten; a file locked by someone else cannot be moved);
# "Search in this folder" is GET /api/files/search with the folder; the
# Recycle bin window lists the bin of a share and restores from it; the two
# new windows have their own routes.
section "Files: copy and paste, search in a folder, recycle bin window"
FB=/srv/strata/main/FilesB5
check "a team share with a recycle bin" "$(c POST /api/shares -d "{\"name\":\"FilesB5\",\"path\":\"$FB\",\"smb\":true,\"browseable\":true,\"recycleBin\":true,\"permissions\":{\"$USER_NAME\":\"rw\"}}")" '"name":"FilesB5"'
u POST /api/files/mkdir -d "{\"path\":\"$FB/From\"}" >/dev/null
u POST /api/files/mkdir -d "{\"path\":\"$FB/To\"}" >/dev/null
echo b5-one >"$TMP/b5.txt"
curl -s -b "$J2" -c "$J2" -X POST -H 'X-Strata: 1' "$B/api/files/upload?path=$FB/From" -F "file=@$TMP/b5.txt;filename=note.txt" >/dev/null
curl -s -b "$J2" -c "$J2" -X POST -H 'X-Strata: 1' "$B/api/files/upload?path=$FB/To" -F "file=@$TMP/b5.txt;filename=note.txt" >/dev/null

check "paste (copy) runs as a job" "$(job "$(u POST /api/files/copy -d "{\"paths\":[\"$FB/From/note.txt\"],\"to\":\"$FB/To\",\"move\":false}")")" "success"
check "a name already taken gets (2), nothing overwritten" "$(u GET "/api/files?path=$FB/To" | py 'print(sorted(e["name"] for e in d["entries"]))')" "['note (2).txt', 'note.txt']"
check "the copied original stays" "$(u GET "/api/files?path=$FB/From" | py 'print([e["name"] for e in d["entries"]])')" "['note.txt']"
check "paste (cut) moves" "$(job "$(u POST /api/files/copy -d "{\"paths\":[\"$FB/From/note.txt\"],\"to\":\"$FB/To\",\"move\":true}")"; u GET "/api/files?path=$FB/From" | py 'print(len(d["entries"]))')" "0"
check "a folder cannot be pasted into itself" "$(u POST /api/files/copy -d "{\"paths\":[\"$FB/To\"],\"to\":\"$FB/To\",\"move\":false}")" "into itself"
c POST /api/files/lock -d "{\"path\":\"$FB/To/note.txt\",\"hours\":1}" >/dev/null
check "a file locked by someone else cannot be cut away" "$(u POST /api/files/copy -d "{\"paths\":[\"$FB/To/note.txt\"],\"to\":\"$FB/From\",\"move\":true}" | py 'print("error" in d)')" "True"
c POST /api/files/unlock -d "{\"path\":\"$FB/To/note.txt\",\"force\":true}" >/dev/null

check "search in this folder finds below it" "$(u GET "/api/files/search?path=$FB/To&q=note" | py 'print(len(d["entries"]))')" "3"
check "search in another folder does not" "$(u GET "/api/files/search?path=$FB/From&q=note" | py 'print(len(d["entries"]))')" "0"

check "delete goes to the recycle bin" "$(u POST /api/files/trash -d "{\"paths\":[\"$FB/To/note (2).txt\"]}" | py 'print(d["recycled"])')" "1"
RB=$(u GET "/api/files/recycle?share=$FB" | py 'print([i["path"] for i in d["items"] if i["name"]=="note (2).txt"][0])')
check "the recycle bin window lists it" "$RB" "note (2).txt"
check "restore puts it back" "$(u POST /api/files/recycle/restore -d "{\"paths\":[\"$RB\"]}" >/dev/null; u GET "/api/files?path=$FB/To" | py 'print("note (2).txt" in [e["name"] for e in d["entries"]])')" "True"
check "snapshots window: the share answers (points may be empty)" "$(u GET "/api/files/snapshots?path=$FB" | py 'print("points" in d)')" "True"
for r in /files/recycle /files/snapshots; do
  check "route $r served" "$(curl -s -o /dev/null -w '%{http_code}' "$B$r")" "200"
done
c DELETE /api/shares/FilesB5 >/dev/null
