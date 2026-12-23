# Family password vault, 0.19.1 (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
# Vaultwarden set up by the NAS: pinned image (~100 MB pulled), container on
# 127.0.0.1 only, HTTPS on 7446 with the NAS certificate, sign-ups closed,
# invitations from the NAS accounts, database copies, backup and restore
# test of the vault folder, on/off, then removed with its data.
section "Password vault (0.19.1)"

# vault <curl args…>: a request to the vault's HTTPS port, from the NAS.
vault() { vm "curl -sk -m 10 $*"; }
vault_code() { vault "-o /dev/null -w '%{http_code}' https://127.0.0.1:7446$1"; }
# pass_wait <python condition on d> : waits (90 s) for GET /api/pass to match.
pass_wait() {
  local r=""
  for _ in $(seq 1 45); do
    r=$(c GET /api/pass | py "print($1)" 2>/dev/null)
    [ "$r" = True ] && break
    sleep 2
  done
  echo "$r"
}

u POST /api/login -d "{\"username\":\"$USER_NAME\",\"password\":\"$USER_PASS\"}" >/dev/null
check "not installed yet" "$(u GET /api/pass | py 'print(d["installed"], d["managed"], "admin" in d)')" "False False False"
check "a user cannot install it" "$(u POST /api/pass/install -d '{}')" "administrator rights"
check "plain catalog install sent to the Passwords page" "$(c POST /api/apps/vaultwarden/install -d '{"name":"vaultwarden","values":{}}')" "Passwords page"
check "folder outside /srv/strata refused" "$(c POST /api/pass/install -d '{"dataDir":"/etc/vault"}')" "under /srv/strata"

check "vault installed" "$(job "$(c POST /api/pass/install -d '{}')")" "success"
check "vault running" "$(pass_wait 'd["managed"] and d["running"]')" "True"
DATA=$(c GET /api/pass | py 'print(d["admin"]["dataDir"])')
PASSURL=$(c GET /api/pass | py 'print(d["url"])')
check "address on port 7446" "$PASSURL" ":7446"
check "pinned version" "$(c GET /api/pass | py 'print(d["version"], d["admin"]["image"].split("@")[1][:7], d["admin"]["updateReady"])')" "sha256: False"
check "data folder private" "$(vm "sudo stat -c %a $DATA")" "700"
WEBPORT=$(vm "sudo grep ^WEB_PORT /var/lib/strata/stacks/vaultwarden/.env" | tr -dc 0-9)
check "container only on 127.0.0.1" "$(vm "sudo ss -ltnH 'sport = :$WEBPORT'" | awk '{print $4}' | sort -u | tr '\n' ' ')" "127.0.0.1:$WEBPORT"
check "admin token hashed for the container" "$(vm "sudo docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' \$(sudo docker ps -qf label=com.docker.compose.project=vaultwarden) | grep -E '^(ADMIN_TOKEN|SIGNUPS_ALLOWED)='" | cut -c1-24 | tr '\n' ' ')" 'ADMIN_TOKEN=$argon2id$v'
check "sign-ups closed in the container" "$(vm "sudo docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' \$(sudo docker ps -qf label=com.docker.compose.project=vaultwarden)" | grep SIGNUPS_ALLOWED)" "SIGNUPS_ALLOWED=false"

# HTTPS with the NAS certificate, NAS cookies never forwarded.
check "vault answers over HTTPS" "$(vault_code /alive)" "200"
check "served with the NAS certificate" "$(vm "echo | openssl s_client -connect 127.0.0.1:7446 2>/dev/null | openssl x509 -noout -fingerprint -sha256" | cut -d= -f2)" "$(vm "echo | openssl s_client -connect 127.0.0.1:${HTTPS_PORT} 2>/dev/null | openssl x509 -noout -fingerprint -sha256" | cut -d= -f2)"
check "web vault served" "$(vault "https://127.0.0.1:7446/" | grep -o -i '<title[^>]*>[^<]*' | head -1)" "<title"
check "no HSTS on the NAS host" "$(vault "-D - -o /dev/null https://127.0.0.1:7446/alive" | grep -ci strict-transport)" "0"
check "certificate download needs a session" "$(curl -s -o /dev/null -w '%{http_code}' "$B/api/pass/certificate")" "401"
check "certificate for a member" "$(u GET /api/pass/certificate | head -1)" "BEGIN CERTIFICATE"

# Sign-ups closed: only invited addresses may create an account.
REG='-X POST -H "Content-Type: application/json" -H "Accept: application/json" https://127.0.0.1:7446/identity/accounts/register/send-verification-email'
check "stranger cannot sign up" "$(vault "$REG -d '{\"email\":\"stranger@example.com\",\"name\":\"x\",\"receiveMarketingEmails\":false}'")" "Registration not allowed"
AEMAIL=$(c GET /api/users | py "print(next((x.get('email') or '' for x in d if x['username']=='$USER_NAME'), ''))")
[ -n "$AEMAIL" ] || AEMAIL="alice@example.com"
check "a user cannot invite" "$(u POST /api/pass/invite -d "{\"username\":\"$USER_NAME\",\"email\":\"$AEMAIL\"}")" "administrator rights"
check "bad address refused" "$(c POST /api/pass/invite -d "{\"username\":\"$USER_NAME\",\"email\":\"not-an-address\"}")" "e-mail"
check "member invited" "$(c POST /api/pass/invite -d "{\"username\":\"$USER_NAME\",\"email\":\"$AEMAIL\"}")" "$AEMAIL"
check "second invitation refused" "$(c POST /api/pass/invite -d "{\"username\":\"$USER_NAME\",\"email\":\"$AEMAIL\"}")" "already has a vault account"
check "member sees the invitation" "$(u GET /api/pass | py 'print(d["me"]["state"], "admin" in d, d["url"])')" "invited False https://"
check "invited address may sign up" "$(vault "$REG -d '{\"email\":\"$AEMAIL\",\"name\":\"Alice\",\"receiveMarketingEmails\":false}'" | cut -c1-3)" "\"ey"
check "members listed for the admin" "$(c GET /api/pass | py "print([m['state'] for m in d['admin']['members'] if m['username']=='$USER_NAME'])")" "['invited']"
check "token not shown to a member" "$(u GET /api/pass/admin-token)" "administrator rights"
check "admin token for the admin" "$(c GET /api/pass/admin-token | py 'print(len(d["token"]) >= 32, d["url"].endswith("/admin"))')" "True True"
AID=$(c GET /api/pass | py "print([m.get('id','') for m in d['admin']['members'] if m['username']=='$USER_NAME'][0])")
check "unused invitation cancelled" "$(c POST /api/pass/cancel -d "{\"id\":\"$AID\"}")" '"ok":true'
check "member no longer invited" "$(c GET /api/pass | py "print([m['state'] for m in d['admin']['members'] if m['username']=='$USER_NAME'])")" "['none']"

# Database copy, backup of the vault folder and its restore test.
check "database copy" "$(c POST /api/pass/copy)" '"ok":true'
check "copy is a SQLite database" "$(vm "sudo sh -c 'head -c 15 $DATA/strata-backups/db_*.sqlite3'")" "SQLite format 3"
check "copy listed" "$(c GET /api/pass | py 'print(bool(d["admin"].get("lastCopy")))')" "True"
vm "sudo mkdir -p /srv/strata/main/e2e-pass-src && echo x | sudo tee /srv/strata/main/e2e-pass-src/x.txt >/dev/null"
PB=$(c POST /api/backups -d '{"name":"e2e-pass","kind":"restic","sources":["/srv/strata/main/e2e-pass-src"],"destType":"local","destPath":"/srv/strata/fast/e2e-pass-restic","password":"Restic-Test-Pass","cron":"","enabled":true}' | py 'print(d["id"])')
check "vault not in a backup yet" "$(c GET /api/pass | py "print([b['covers'] for b in d['admin']['backups'] if b['id']=='$PB'])")" "[False]"
check "vault added to the backup" "$(c POST /api/pass/backup -d "{\"task\":\"$PB\"}")" '"ok":true'
check "backup holds the vault" "$(c GET /api/pass | py "print([b['covers'] for b in d['admin']['backups'] if b['id']=='$PB'])")" "[True]"
check "backup of the vault" "$(job "$(c POST /api/backups/$PB/run)")" "success"
RT=$(c POST /api/protection/restore-test -d "{\"id\":\"backup:$PB\"}")
check "restore test reads the vault copy" "$(job "$RT")" "success"
check "restore test log names the vault" "$(c GET "/api/jobs/$(echo "$RT" | py 'print(d["id"])')" | py 'print(d.get("log") or "")')" "Password vault: database copy"
c DELETE "/api/backups/$PB" >/dev/null
vm "sudo rm -rf /srv/strata/main/e2e-pass-src /srv/strata/fast/e2e-pass-restic"

# Updates: the pinned image is current (not "cannot be checked").
job "$(c POST /api/docker/updates/check)" >/dev/null
check "pinned image reported current" "$(c GET /api/docker/updates | py 'print(sorted({x["status"] for x in d["containers"] if x.get("stack")=="vaultwarden"}))')" "['current']"

# Off and on again.
check "vault turned off" "$(job "$(c POST /api/pass/power -d '{"on":false}')")" "success"
check "HTTPS says it is off" "$(for _ in $(seq 1 20); do x=$(vault_code /alive); [ "$x" = 503 ] && break; sleep 2; done; echo "$x")" "503"
check "member told it is off" "$(u GET /api/pass | py 'print(d["running"])')" "False"
check "vault turned on" "$(job "$(c POST /api/pass/power -d '{"on":true}')")" "success"
check "HTTPS back" "$(for _ in $(seq 1 30); do x=$(vault_code /alive); [ "$x" = 200 ] && break; sleep 2; done; echo "$x")" "200"

# Removed with its data: the HTTPS port closes.
check "vault removed" "$(c DELETE '/api/docker/stacks/vaultwarden?volumes=1')" '"ok":true'
vm "sudo rm -rf $DATA"
check "HTTPS port closed" "$(for _ in $(seq 1 30); do x=$(vault_code /alive); [ "$x" = 000 ] && break; sleep 2; done; echo "$x")" "000"
check "not installed again" "$(c GET /api/pass | py 'print(d["installed"])')" "False"
