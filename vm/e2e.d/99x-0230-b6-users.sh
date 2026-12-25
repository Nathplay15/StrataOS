# shellcheck shell=bash
# 0.23 Users, groups and shared folders in the new layout. The screens only
# call existing endpoints; this section replays what they send: the group
# wizard (group, then its right on a folder), the shared-folder wizard
# (quota and network visibility in the first step, rights in the second),
# the CSV import (one POST /api/users per valid line, groups included) and
# the per-user folder access (PUT of the share with the user's right).

section "Users, groups and shared folders (new layout)"
GRP=b6grp SH=B6Docs IMP=b6imp1
# Group wizard, step 1: name and members.
check "group created with a member" "$(c POST /api/groups -d "{\"name\":\"$GRP\",\"members\":[\"$USER_NAME\"]}" -o /dev/null -w '%{http_code}')" "200"
# Shared-folder wizard: General (volume, quota, hidden) then Who can open it.
body=$(python3 -c "import json; print(json.dumps({'name':'$SH','path':'/srv/strata/main/$SH','description':'e2e b6','smb':True,'nfs':False,'guest':False,'browseable':False,'recycleBin':True,'timeMachine':False,'quotaGb':2,'quotaBlock':False,'permissions':{'$ADMIN_USER':'rw','@$GRP':'ro'},'nfsClients':'','nfsOptions':''}))")
check "shared folder created from the wizard" "$(c POST /api/shares -d "$body" | py 'print("error: "+str(d) if isinstance(d,dict) and d.get("error") else "created")')" "created"
check "first-step settings kept" "$(c GET /api/shares | py "s=[x for x in d if x['name']=='$SH'][0]; print(s['quotaGb'], s['browseable'], s['recycleBin'], sorted(s['permissions'].items()))")" "2 False True [('@$GRP', 'ro'), ('$ADMIN_USER', 'rw')]"
check "group right on disk (ACL)" "$(vm "getfacl -p /srv/strata/main/$SH 2>/dev/null | grep '^group:$GRP:'")" "group:$GRP:r-x"
# Group edit, Folder access tab: the group's right becomes read and write.
upd=$(c GET /api/shares | py "s=[x for x in d if x['name']=='$SH'][0]; s['permissions']['@$GRP']='rw'; print(json.dumps(s))")
c PUT "/api/shares/$SH" -d "$upd" >/dev/null
check "group right changed from the group window" "$(vm "getfacl -p /srv/strata/main/$SH 2>/dev/null | grep '^group:$GRP:'")" "group:$GRP:rwx"
check "member writes through the group (SMB)" "$(vm "echo x > /tmp/b6.txt; smbclient //localhost/$SH -U '$USER_NAME%$USER_PASS' -c 'put /tmp/b6.txt b6.txt' 2>&1")" "putting file"
# CSV import: a valid line with a group, then a line with an unknown group (the screen skips it; the server refuses it too).
check "imported account created" "$(c POST /api/users -d "{\"username\":\"$IMP\",\"password\":\"B6-Import-2026\",\"fullName\":\"Imported One\",\"email\":\"\",\"role\":\"user\",\"groups\":[\"$GRP\"],\"ssh\":false,\"docker\":false}" -o /dev/null -w '%{http_code}')" "200"
check "imported account in its group" "$(c GET /api/users | py "print([u['groups'] for u in d if u['username']=='$IMP'])")" "['$GRP']"
check "unknown group refused" "$(c POST /api/users -d '{"username":"b6imp2","password":"B6-Import-2026","fullName":"","email":"","role":"user","groups":["b6-no-such-group"],"ssh":false,"docker":false}')" "does not exist"
# User window, Folder access tab: an own right that overrides the group.
upd=$(c GET /api/shares | py "s=[x for x in d if x['name']=='$SH'][0]; s['permissions']['$IMP']='none'; print(json.dumps(s))")
c PUT "/api/shares/$SH" -d "$upd" >/dev/null
check "own right overrides the group" "$(vm "smbclient //localhost/$SH -U '$IMP%B6-Import-2026' -c 'ls' 2>&1")" "ACCESS_DENIED"
# Clean up.
c DELETE "/api/users/$IMP?removeHome=1" >/dev/null
c DELETE "/api/shares/$SH" >/dev/null
c DELETE "/api/groups/$GRP" >/dev/null
vm "sudo rm -rf /srv/strata/main/$SH /tmp/b6.txt"
check "cleaned up" "$(c GET /api/users | py "print('$IMP' in [u['username'] for u in d])") $(c GET /api/groups | py "print('$GRP' in [g['name'] for g in d])")" "False False"
