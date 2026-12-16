# Quotas (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Quotas"
MAINID=$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="main"][0])')
check "ext4 volume created with enforced quotas" "$(c GET /api/quotas/targets | py "print([t['enabled'] for t in d if t['target']=='$MAINID'])")" "[True]"
check "set 20 MB quota" "$(c PUT /api/users/$USER_NAME/quotas -d "{\"kind\":\"ext4\",\"target\":\"$MAINID\",\"limit\":20971520}")" '"ok":true'
check "quota enforced" "$(vm "sudo -u $USER_NAME dd if=/dev/zero of=$P/q.bin bs=1M count=40 2>&1; sudo rm -f $P/q.bin")" "quota exceeded"
check "ZFS user quota" "$(c PUT /api/users/$USER_NAME/quotas -d '{"kind":"zfs","target":"tank/media","limit":104857600}'; vm "sudo zfs get -H -o value userquota@$USER_NAME tank/media")" "100M"
check "btrfs quota refused" "$(c PUT /api/users/$USER_NAME/quotas -d "{\"kind\":\"btrfs\",\"target\":\"$(c GET /api/storage/volumes | py 'print([v["id"] for v in d if v["name"]=="fast"][0])')\",\"limit\":1}")" "not available"
c PUT /api/users/$USER_NAME/quotas -d "{\"kind\":\"ext4\",\"target\":\"$MAINID\",\"limit\":0}" >/dev/null
