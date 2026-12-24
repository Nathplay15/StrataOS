# Storage app of the new layout (0.23, B4): erasing storage asks for the
# admin password again, checked by the server. Nothing is erased here: every
# request below is refused before any disk is touched, or stops at a guard.
section "0.23 storage: password asked again before erasing"

FREE=$(c GET /api/storage/disks | py "l=[x['path'] for x in d if x.get('usage')=='free']; print(l[0] if l else '')")
DEV=${FREE:-/dev/vda}
check "disk wipe without the password refused" "$(c POST /api/storage/disks/wipe -d '{"device":"'"$DEV"'"}')" "incorrect password"
check "disk wipe with a wrong password refused" "$(c POST /api/storage/disks/wipe -d '{"device":"'"$DEV"'","password":"wrong-password"}')" "incorrect password"
check "system disk still refused with the password" "$(c POST /api/storage/disks/wipe -d '{"device":"/dev/vda","password":"'"$ADMIN_PASS"'"}')" "system disk"
[ -n "$FREE" ] && check "free disk not erased by the refusals" "$(c GET /api/storage/disks | py "print([x.get('usage') for x in d if x['path']=='$FREE'])")" "['free']"

# A volume used by a shared folder: erasing it asks for the password, then
# stops at the shared-folder guard; removing it from the list asks nothing.
VID=$(c GET /api/storage/volumes | py "print(next((v['id'] for v in d if v.get('shares')), ''))")
if [ -n "$VID" ]; then
  check "volume erase without the password refused" "$(c DELETE "/api/storage/volumes/$VID?wipe=1")" "incorrect password"
  check "volume erase with the password reaches the guard" "$(c DELETE "/api/storage/volumes/$VID?wipe=1" -d "{\"password\":\"$ADMIN_PASS\"}")" "used by shares"
  check "volume removal without erase asks no password" "$(c DELETE "/api/storage/volumes/$VID")" "used by shares"
fi
