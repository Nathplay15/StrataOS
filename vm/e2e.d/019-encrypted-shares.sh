# Encrypted shares (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Encrypted shares"
check "NFS refused for an encrypted share" "$(c POST /api/shares -d '{"name":"CoffreNFS","path":"/srv/strata/main/CoffreNFS","smb":true,"nfs":true,"encrypted":true,"passphrase":"coffre-secret-1","browseable":true,"permissions":{}}')" "NFS"
KEY=$(c POST /api/shares -d "{\"name\":\"Coffre\",\"path\":\"/srv/strata/main/Coffre\",\"smb\":true,\"encrypted\":true,\"passphrase\":\"coffre-secret-1\",\"browseable\":true,\"permissions\":{\"$USER_NAME\":\"rw\"}}" | py 'print(d["recoveryKey"])')
check "recovery key given once" "$(echo "$KEY" | grep -cE '^[0-9a-f]{8}(-[0-9a-f]{8}){7}$')" "1"
vm "echo top-secret > /tmp/s.txt; smbclient //localhost/Coffre -U '$USER_NAME%$USER_PASS' -c 'put /tmp/s.txt secret-doc.txt' >/dev/null 2>&1"
check "encrypted share usable over SMB" "$(vm "sudo cat /srv/strata/main/Coffre/secret-doc.txt")" "top-secret"
check "data stored encrypted" "$(vm "sudo grep -rl top-secret /srv/strata/main/.strata-crypt; sudo find /srv/strata/main/.strata-crypt -name 'secret-doc*' | wc -l")" "0"
check "locked" "$(c POST /api/shares/Coffre/lock)" '"ok":true'
check "locked share not published" "$(vm "smbclient //localhost/Coffre -U '$USER_NAME%$USER_PASS' -c ls 2>&1")" "NT_STATUS_BAD_NETWORK_NAME"
check "files unreadable while locked" "$(vm "sudo ls /srv/strata/main/Coffre | wc -l")" "0"
check "listed as locked" "$(c GET /api/shares | py 'print([s.get("locked") for s in d if s["name"]=="Coffre"])')" "[True]"
check "wrong passphrase refused" "$(c POST /api/shares/Coffre/unlock -d '{"passphrase":"wrong-passphrase"}')" "wrong passphrase"
check "unlocked with the recovery key" "$(c POST /api/shares/Coffre/unlock -d "{\"recoveryKey\":\"$KEY\"}")" '"ok":true'
check "files back" "$(vm "smbclient //localhost/Coffre -U '$USER_NAME%$USER_PASS' -c 'get secret-doc.txt /tmp/back.txt' >/dev/null 2>&1; cat /tmp/back.txt")" "top-secret"
