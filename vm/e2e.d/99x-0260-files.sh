# shellcheck shell=bash
# 0.26 Files: paste choices for names already taken (POST /api/files/copy
# "conflict": "rename" by default, "skip", "replace" with the old item in
# the recycle bin), an unknown choice refused, a locked item never
# replaced, and a folder of 5,000 entries listed quickly.
section "Files: paste skip / replace, large folder listing"
FP=/srv/strata/main/Files260
check "a team share with a recycle bin" "$(c POST /api/shares -d "{\"name\":\"Files260\",\"path\":\"$FP\",\"smb\":false,\"browseable\":true,\"recycleBin\":true,\"permissions\":{\"$USER_NAME\":\"rw\"}}")" '"name":"Files260"'
u POST /api/files/mkdir -d "{\"path\":\"$FP/From\"}" >/dev/null
u POST /api/files/mkdir -d "{\"path\":\"$FP/To\"}" >/dev/null
echo new-260 >"$TMP/f260-new.txt"
echo old-260 >"$TMP/f260-old.txt"
curl -s -b "$J2" -c "$J2" -X POST -H 'X-Strata: 1' "$B/api/files/upload?path=$FP/From" -F "file=@$TMP/f260-new.txt;filename=note.txt" >/dev/null
curl -s -b "$J2" -c "$J2" -X POST -H 'X-Strata: 1' "$B/api/files/upload?path=$FP/To" -F "file=@$TMP/f260-old.txt;filename=note.txt" >/dev/null
names260() { u GET "/api/files?path=$FP/To" | py 'print(sorted(e["name"] for e in d["entries"]))'; }
content260() { curl -s -b "$J2" "$B/api/files/download?path=$FP/To/note.txt"; }

check "an unknown conflict choice is refused" "$(u POST /api/files/copy -d "{\"paths\":[\"$FP/From/note.txt\"],\"to\":\"$FP/To\",\"conflict\":\"overwrite\"}")" "unknown conflict choice"
check "skip: the job succeeds" "$(job "$(u POST /api/files/copy -d "{\"paths\":[\"$FP/From/note.txt\"],\"to\":\"$FP/To\",\"conflict\":\"skip\"}")")" "success"
check "skip: the file already there is left as it is" "$(names260) $(content260)" "['note.txt'] old-260"
c POST /api/files/lock -d "{\"path\":\"$FP/To/note.txt\",\"hours\":1}" >/dev/null
check "replace: a file locked by someone else is never replaced" "$(u POST /api/files/copy -d "{\"paths\":[\"$FP/From/note.txt\"],\"to\":\"$FP/To\",\"conflict\":\"replace\"}" | py 'print("error" in d)')" "True"
c POST /api/files/unlock -d "{\"path\":\"$FP/To/note.txt\",\"force\":true}" >/dev/null
check "replace: the job succeeds" "$(job "$(u POST /api/files/copy -d "{\"paths\":[\"$FP/From/note.txt\"],\"to\":\"$FP/To\",\"conflict\":\"replace\"}")")" "success"
check "replace: the pasted file takes the name, no temporary name left" "$(names260) $(content260)" "['note.txt'] new-260"
check "replace: the old file is in the recycle bin" "$(u GET "/api/files/recycle?share=$FP" | py 'print(any(i["name"]=="note.txt" for i in d["items"]))')" "True"
check "replace onto itself does nothing" "$(job "$(u POST /api/files/copy -d "{\"paths\":[\"$FP/To/note.txt\"],\"to\":\"$FP/To\",\"conflict\":\"replace\"}")"; names260)" "['note.txt']"
check "default: a name already taken still gets (2)" "$(job "$(u POST /api/files/copy -d "{\"paths\":[\"$FP/From/note.txt\"],\"to\":\"$FP/To\"}")" >/dev/null; names260)" "['note (2).txt', 'note.txt']"
check "a folder cannot be replaced by what it holds" "$(u POST /api/files/mkdir -d "{\"path\":\"$FP/To/To\"}" >/dev/null; u POST /api/files/copy -d "{\"paths\":[\"$FP/To/To\"],\"to\":\"$FP\",\"conflict\":\"replace\"}")" "replaced by what it holds"

# A folder of 5,000 entries: listed whole, sorted, in well under 5 s.
# (full paths: the share folder is not open to the VM's login account, so no cd)
vm "sudo mkdir -p '$FP/Big' && seq -f '$FP/Big/file-%04g.txt' 1 5000 | sudo xargs touch" >/dev/null
check "5,000 files made in the folder" "$(vm "sudo find '$FP/Big' -type f | wc -l")" "5000"
T0=$(date +%s%N)
BIG=$(u GET "/api/files?path=$FP/Big" | py 'print(len(d["entries"]), d["entries"][0]["name"], d["entries"][-1]["name"])')
T1=$(date +%s%N)
check "a folder of 5,000 entries is listed whole and sorted" "$BIG" "5000 file-0001.txt file-5000.txt"
check "listing 5,000 entries takes under 5 s" "$(( (T1 - T0) / 1000000 < 5000 ))" "1"
c DELETE /api/shares/Files260 >/dev/null
vm "sudo rm -rf '$FP'" >/dev/null
