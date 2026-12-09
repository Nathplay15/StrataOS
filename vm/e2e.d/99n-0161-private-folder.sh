# shellcheck shell=bash
# 0.16.1: where a computer's backup goes. GET /api/sync/shares says which
# shared folders are private (only the caller reads them, administrators
# apart), and POST /api/sync/private-folder creates one for an
# administrator's backups (the desktop app's "Create a private folder for
# my backups"), named after the account, else "<user>-backups".
section "Private folder for a computer's backups"
VOL=$(dirname "$P")
shares_of() { c GET /api/shares | py "s={x['name']:x for x in d}; x=s.get('$1'); print(x and (sorted(x['permissions'].items()), x['guest'], x['recycleBin'], x['smb'], x['path']))"; }
PF=$(c POST /api/sync/private-folder)
check "created, named after the account, on the volume of the shares" "$(echo "$PF" | py 'print(d["name"], d["path"])')" "$ADMIN_USER $VOL/$ADMIN_USER"
check "only the account, no guest, recycle bin and SMB on" "$(shares_of "$ADMIN_USER")" "([('$ADMIN_USER', 'rw')], False, True, True, '$VOL/$ADMIN_USER')"
check "the folder exists and Samba shares it" "$(vm "sudo test -d $VOL/$ADMIN_USER && echo dir; sudo testparm -s 2>/dev/null | grep -c '^\[$ADMIN_USER\]'")" "dir
1"
check "listed as private to the account" "$(c GET /api/sync/shares | py "print([x['private'] for x in d if x['name']=='$ADMIN_USER'])")" "[True]"
check "shares others may read are not private" "$(c GET /api/sync/shares | py "print(all(not x['private'] for x in d if x['name']=='$(basename "$P")'))")" "True"
PF2=$(c POST /api/sync/private-folder)
check "the name is taken: <user>-backups" "$(echo "$PF2" | py 'print(d["name"])')" "$ADMIN_USER-backups"
check "both taken: a clear error" "$(c POST /api/sync/private-folder -w ' %{http_code}' | tr -d '\n')" "a shared folder of that name already exists: create one in Shared folders\"} 409"
# Another account given read access: no longer private.
SH=$(c GET /api/shares | py "import json; x=[s for s in d if s['name']=='$ADMIN_USER-backups'][0]; x['permissions']['$USER_NAME']='ro'; print(json.dumps(x))")
c PUT "/api/shares/$ADMIN_USER-backups" -d "$SH" >/dev/null
check "read by another account: not private" "$(c GET /api/sync/shares | py "print([x['private'] for x in d if x['name']=='$ADMIN_USER-backups'])")" "[False]"
check "members cannot create one" "$(u POST /api/sync/private-folder -o /dev/null -w '%{http_code}')" "403"
check "members do not see it" "$(u GET /api/sync/shares | py "print([x['name'] for x in d if x['name']=='$ADMIN_USER'])")" "[]"

# Clean up: the two shared folders and their folders (VM paths of the test).
c DELETE "/api/shares/$ADMIN_USER" >/dev/null
c DELETE "/api/shares/$ADMIN_USER-backups" >/dev/null
vm "sudo rm -rf /srv/strata/main/admin /srv/strata/main/admin-backups"
