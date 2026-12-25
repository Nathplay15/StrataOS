# Reboot (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Reboot"
BOOT=$(boot_id); vm "sudo systemctl reboot"
wait_reboot "$BOOT"
check "session survives reboot" "$(c GET /api/me)" "\"username\":\"$ADMIN_USER\""
check "RAID assembled" "$(raid_health)" "healthy"
check "volumes remounted" "$(c GET /api/storage/volumes | py 'print(sorted(v["name"] for v in d if v["mounted"]))')" "['fast', 'main']"
check "container restarted" "$(vm "sudo docker ps --format '{{.Names}}'")" "uptime"
# Docker comes back from its data folder (on the volume "fast" once
# 99x-0240-docker-move ran: its docker.service drop-in waits for the volume).
check "Docker uses its data folder after a reboot" "$(vm "sudo docker info -f '{{.DockerRootDir}}'")" "$(c GET /api/docker/data | py 'print(d["root"])')"
check "services active" "$(vm "systemctl is-active strata smbd nfs-server docker | sort -u")" "active"
check "encrypted share locked after a reboot" "$(c GET /api/shares | py 'print([s.get("locked") for s in d if s["name"]=="Coffre"])')" "[True]"
check "unlocked again with the passphrase" "$(c POST /api/shares/Coffre/unlock -d '{"passphrase":"coffre-secret-1"}')" '"ok":true'
