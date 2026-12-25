# shellcheck shell=bash
# 0.24 Rights inside folders: a folder's rights applied to its subfolders
# and files (Merge keeps the other rights set inside, Overwrite makes them
# exactly the folder's), the same result over SMB and in the Files API, the
# password asked again for Overwrite on a whole shared folder, and the
# permission viewer (a user's right on every folder, a folder's users).

section "Rights inside folders (subfolders, permission viewer)"
PS=PermSub PP=/srv/strata/main/PermSub
body=$(python3 -c "import json; print(json.dumps({'name':'$PS','path':'$PP','description':'e2e 0.24','smb':True,'nfs':False,'guest':False,'browseable':True,'recycleBin':False,'timeMachine':False,'permissions':{'$ADMIN_USER':'rw','$USER_NAME':'rw'},'nfsClients':'','nfsOptions':''}))")
check "shared folder created" "$(c POST /api/shares -d "$body" | py 'print("error: "+str(d) if isinstance(d,dict) and d.get("error") else "created")')" "created"
# A tree made on the NAS: it inherits the folder's rights (alice can write).
vm "sudo mkdir -p $PP/docs/sub/deep && echo x | sudo tee $PP/docs/sub/f.txt $PP/docs/sub/deep/g.txt >/dev/null"
# An extra right someone gave on a subfolder (the account nobody).
vm "sudo setfacl -m u:nobody:rwx $PP/docs/sub"
check "alice writes in the tree before (SMB)" "$(vm "echo x > /tmp/ps.txt; smbclient //localhost/$PS -U '$USER_NAME%$USER_PASS' -c 'cd docs/sub; put /tmp/ps.txt before.txt' 2>&1")" "putting file"

# docs/ → alice read-only, Merge: what is inside gets it, nobody's right stays.
acl_ro() { # the access entries of $1 with alice read-only
  c GET "/api/files/acl?path=$1" | py "e=[x for x in d['entries'] if x['type'] in ('user','group','mask','other')]
for x in e:
  if x['type']=='user' and x.get('name')=='$USER_NAME': x['perms']='r-x'
print(json.dumps(e))"
}
put_rights() { # put_rights <path> <entries> <mode> [password]
  python3 -c "import json,sys; print(json.dumps({'path':sys.argv[1],'entries':json.loads(sys.argv[2]),'inherit':True,'apply':sys.argv[3],'password':sys.argv[4] if len(sys.argv)>4 else ''}))" "$@" | c PUT /api/files/acl -d @-
}
r=$(put_rights "$PP/docs" "$(acl_ro "$PP/docs")" merge)
check "merge started as a job" "$(job "$(echo "$r" | py 'print(json.dumps(d.get("job") or d))')")" "success"
check "merge: a file deep inside is read-only for alice" "$(vm "sudo getfacl -p $PP/docs/sub/deep/g.txt 2>/dev/null | grep '^user:$USER_NAME:'")" "user:$USER_NAME:r--"
check "merge: new files follow (default right)" "$(vm "sudo getfacl -p $PP/docs/sub 2>/dev/null | grep '^default:user:$USER_NAME:'")" "default:user:$USER_NAME:r-x"
check "merge keeps an extra right" "$(vm "sudo getfacl -p $PP/docs/sub 2>/dev/null | grep '^user:nobody:'")" "user:nobody:rwx"
check "alice cannot write inside any more (SMB)" "$(vm "smbclient //localhost/$PS -U '$USER_NAME%$USER_PASS' -c 'cd docs/sub; put /tmp/ps.txt after.txt' 2>&1")" "ACCESS_DENIED"
check "alice still reads inside (SMB)" "$(vm "smbclient //localhost/$PS -U '$USER_NAME%$USER_PASS' -c 'cd docs/sub/deep; get g.txt /tmp/ps-get.txt' 2>&1")" "getting file"
check "alice cannot write inside any more (API)" "$(u POST /api/files/mkdir -d "{\"path\":\"$PP/docs/sub/new\"}" -o /dev/null -w '%{http_code}')" "403"
check "the folder shows read-only to alice (API)" "$(u GET "/api/files?path=$PP/docs/sub" | py 'print(d["writable"], sorted(e["name"] for e in d["entries"]))')" "False ['before.txt', 'deep', 'f.txt']"
check "alice still writes at the top of the folder (API)" "$(u POST /api/files/mkdir -d "{\"path\":\"$PP/alice-top\"}" -o /dev/null -w '%{http_code}')" "200"
# WebDAV follows the same rights (turned on for the test, put back after).
FS_SAVED=$(c GET /api/fileservices | py 'print(json.dumps(d["config"]))')
c PUT /api/fileservices -d "$(echo "$FS_SAVED" | py 'd["webdav"]=True; print(json.dumps(d))')" >/dev/null
echo dav > "$TMP/ps-dav.txt"
# (the WebDAV library answers a refused PUT with 404)
check "alice cannot write inside any more (WebDAV)" "$(curl -s -o /dev/null -w '%{http_code}' -T "$TMP/ps-dav.txt" -u "$USER_NAME:$USER_PASS" "$B/dav/$PS/docs/sub/dav.txt" | sed 's/^40[34]$/refused/')" "refused"
check "nothing written inside (WebDAV)" "$(vm "sudo ls $PP/docs/sub/dav.txt 2>&1")" "No such file"
check "alice still reads inside (WebDAV)" "$(curl -s -u "$USER_NAME:$USER_PASS" "$B/dav/$PS/docs/sub/deep/g.txt")" "x"
check "alice still writes at the top (WebDAV)" "$(curl -s -o /dev/null -w '%{http_code}' -T "$TMP/ps-dav.txt" -u "$USER_NAME:$USER_PASS" "$B/dav/$PS/dav-top.txt")" "201"
c PUT /api/fileservices -d "$FS_SAVED" >/dev/null

# Overwrite on docs/: exactly the folder's rights, nobody's extra right goes.
r=$(put_rights "$PP/docs" "$(acl_ro "$PP/docs")" overwrite)
check "overwrite on a subfolder needs no password" "$(job "$(echo "$r" | py 'print(json.dumps(d.get("job") or d))')")" "success"
check "overwrite removes the extra right" "$(vm "sudo getfacl -p $PP/docs/sub 2>/dev/null | grep -c '^user:nobody:'")" "0"
check "overwrite: alice read-only deep inside" "$(vm "sudo getfacl -p $PP/docs/sub/deep 2>/dev/null | grep '^user:$USER_NAME:'")" "user:$USER_NAME:r-x"
check "alice read-only after overwrite (SMB)" "$(vm "smbclient //localhost/$PS -U '$USER_NAME%$USER_PASS' -c 'cd docs/sub/deep; put /tmp/ps.txt x.txt' 2>&1")" "ACCESS_DENIED"
check "alice read-only after overwrite (API)" "$(u POST /api/files/mkdir -d "{\"path\":\"$PP/docs/sub/deep/new\"}" -o /dev/null -w '%{http_code}')" "403"

# Overwrite on the whole shared folder: the password again.
check "whole-folder overwrite without password refused" "$(c POST /api/files/acl/apply -d "{\"path\":\"$PP\",\"mode\":\"overwrite\"}")" "incorrect password"
check "a user cannot apply rights" "$(u POST /api/files/acl/apply -d "{\"path\":\"$PP/docs\",\"mode\":\"merge\"}" -o /dev/null -w '%{http_code}')" "403"
check "whole-folder overwrite with the password" "$(job "$(c POST /api/files/acl/apply -d "{\"path\":\"$PP\",\"mode\":\"overwrite\",\"password\":\"$ADMIN_PASS\"}")")" "success"
check "the folder's rights are back inside (SMB)" "$(vm "smbclient //localhost/$PS -U '$USER_NAME%$USER_PASS' -c 'cd docs/sub/deep; put /tmp/ps.txt back.txt' 2>&1")" "putting file"
check "and in the API" "$(u POST /api/files/mkdir -d "{\"path\":\"$PP/docs/sub/new2\"}" -o /dev/null -w '%{http_code}')" "200"

# Rights step of the shared folder: alice read-only with Merge, a job.
upd=$(c GET /api/shares | py "s=[x for x in d if x['name']=='$PS'][0]; s['permissions']['$USER_NAME']='ro'; s['apply']='merge'; print(json.dumps(s))")
r=$(c PUT "/api/shares/$PS" -d "$upd")
check "share rights saved with Merge inside" "$(job "$(echo "$r" | py 'print(json.dumps(d.get("job") or d))')")" "success"
check "the share's new right reached the files" "$(vm "sudo getfacl -p $PP/docs/sub/f.txt 2>/dev/null | grep '^user:$USER_NAME:'")" "user:$USER_NAME:r--"

# Permission viewer.
check "viewer: alice's right and its source" "$(c GET "/api/permissions/effective?user=$USER_NAME" | py "r=[x for x in d if x['share']=='$PS'][0]; print(r['perm'], r.get('own'))")" "ro True"
check "viewer: the folder's users" "$(c GET "/api/permissions/effective?share=$PS" | py "print(sorted((x['user'],x['perm']) for x in d if x['user'] in ('$ADMIN_USER','$USER_NAME')))")" "[('$ADMIN_USER', 'rw'), ('$USER_NAME', 'ro')]"
check "viewer is for administrators" "$(u GET "/api/permissions/effective?user=$USER_NAME" -o /dev/null -w '%{http_code}')" "403"

# Clean up.
c DELETE "/api/shares/$PS" >/dev/null
vm "sudo rm -rf $PP /tmp/ps.txt /tmp/ps-get.txt"
check "cleaned up" "$(c GET /api/shares | py "print('$PS' in [s['name'] for s in d])")" "False"
