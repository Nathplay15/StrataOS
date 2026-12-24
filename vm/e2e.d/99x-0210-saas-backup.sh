# shellcheck shell=bash
# 0.21: backup of Microsoft 365 and Google accounts. No real account can be
# used here (and the NAS must not call Microsoft or Google from the test),
# so this checks what needs no outside service: administrators only, the
# permissions offered, the checks of the connection wizard, the Google
# sign-in address (built locally), a pasted address of another sign-in, a
# service-account key that is not one, and the restore source and
# configuration backup when no account exists. The sync itself is covered
# by the Go tests against simulated Microsoft Graph and Google APIs.
section "Microsoft 365 and Google account backups (wizard checks, no outside call)"
check "empty list" "$(c GET /api/saas)" "[]"
check "a user cannot see them" "$(u GET /api/saas -o /dev/null -w '%{http_code}')" "403"
check "nor start a connection" "$(u POST /api/saas/connect -d '{"provider":"google"}' -o /dev/null -w '%{http_code}')" "403"
check "read-only permissions by default" "$(c GET '/api/saas/scopes?data=mail,files' | py 'print(d["microsoftUser"], any("insert" in s or s.endswith("drive.file") for s in d["googleUser"]))')" "['offline_access', 'User.Read', 'Mail.Read', 'Files.Read'] False"
check "write permission only when asked" "$(c GET '/api/saas/scopes?data=files&writeBack=1' | py 'print("Files.ReadWrite" in d["microsoftUser"], d["redirect"])')" "True http://127.0.0.1:53682/"
check "the organisation lists its users" "$(c GET '/api/saas/scopes?data=contacts' | py 'print(d["microsoftOrg"][0], d["googleOrg"][-1].endswith("admin.directory.user.readonly"))')" "User.Read.All True"
check "nothing chosen to back up" "$(c POST /api/saas/connect -d '{"provider":"microsoft","clientId":"00000000-0000-0000-0000-000000000001","data":[]}' -o /dev/null -w '%{http_code}')" "400"
check "a client id is needed" "$(c POST /api/saas/connect -d '{"provider":"microsoft","clientId":"x","data":["mail"]}' -o /dev/null -w '%{http_code}')" "400"
check "an organisation needs its tenant" "$(c POST /api/saas/connect -d '{"provider":"microsoft","mode":"org","clientId":"00000000-0000-0000-0000-000000000001","clientSecret":"s","data":["mail"]}' -o /dev/null -w '%{http_code}')" "400"
check "a Google client id ends with .apps.googleusercontent.com" "$(c POST /api/saas/connect -d '{"provider":"google","clientId":"00000000-0000-0000","clientSecret":"s","data":["mail"]}' -o /dev/null -w '%{http_code}')" "400"
check "a service-account key that is not one" "$(c POST /api/saas/connect -d '{"provider":"google","mode":"org","serviceKey":"{\"type\":\"authorized_user\"}","admin":"admin@example.com","data":["mail"]}' | py 'print(d["error"])')" "service account"
GF=$(c POST /api/saas/connect -d '{"provider":"google","clientId":"123456789012-abc.apps.googleusercontent.com","clientSecret":"GOCSPX-test","data":["mail","files"]}')
check "Google sign-in address (PKCE, offline, read-only)" "$(echo "$GF" | py 'import urllib.parse as u; q=u.parse_qs(u.urlparse(d["authUrl"]).query); print(d["status"], q["code_challenge_method"][0], q["access_type"][0], q["redirect_uri"][0], "gmail.readonly" in q["scope"][0], "drive.file" in q["scope"][0])')" "browser S256 offline http://127.0.0.1:53682/ True False"
GFLOW=$(echo "$GF" | py 'print(d["flow"])')
check "the address of another sign-in is refused" "$(c POST "/api/saas/connect/$GFLOW/code" -d '{"url":"http://127.0.0.1:53682/?state=other&code=x"}' -o /dev/null -w '%{http_code}')" "400"
check "a refused access is said plainly" "$(c POST "/api/saas/connect/$GFLOW/code" -d '{"url":"http://127.0.0.1:53682/?error=access_denied"}' | py 'print(d["error"])')" "refused"
check "an unfinished sign-in cannot be saved" "$(c POST /api/saas -d "{\"flow\":\"$GFLOW\",\"name\":\"x\",\"folder\":\"/srv/strata/main/Cloud accounts\"}" -o /dev/null -w '%{http_code}')" "400"
check "an unknown sign-in" "$(c POST /api/saas/connect/nope/poll -o /dev/null -w '%{http_code}')" "400"
check "unknown account: run" "$(c POST /api/saas/nope/run -o /dev/null -w '%{http_code}')" "404"
check "unknown account: mailbox download" "$(c GET '/api/saas/nope/mbox?point=latest&path=/srv/strata/main/x/Mail' -o /dev/null -w '%{http_code}')" "404"
check "unknown account: restore source" "$(c GET '/api/restore/points?source=saas:nope' -o /dev/null -w '%{http_code}')" "404"
check "configuration export still works" "$(c GET /api/config/export -o /dev/null -w '%{http_code}')" "200"
