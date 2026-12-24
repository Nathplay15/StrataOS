# shellcheck shell=bash
# Mail server extras (0.22): spam learning when a message is moved into or
# out of Junk (Dovecot imapsieve calling rspamc), the out-of-office reply each
# account sets for itself (Sieve vacation), a Let's Encrypt certificate for
# the server name used and reloaded (a certificate signed by a test authority
# stands in for Let's Encrypt), the button opening the mail ports in the NAS
# firewall (closed again when the mail server is turned off), and moving the
# mail to another volume (when the NAS has two). Runs after 99x-0210-mail.sh,
# which leaves the mail server uninstalled with its settings and mail kept.
section "Mail server extras"
DOM=e2e-mail.test
APASS=Alice-Pass-1
mxjob() {
  local id st; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 600); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
mxget() { c GET /api/mail | py "$1"; }
mxcode() { "$@" -o /dev/null -w '%{http_code}'; }
# A message file in the VM: mxmsg <file> <from> <to> <subject> (a body long
# enough for rspamd to learn from).
mxmsg() {
  vm "{ printf 'From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@e2e>\r\n\r\n' '$2' '$3' '$4' \"\$(date -R)\" \"\$(date +%s%N)\"
       for i in \$(seq 1 12); do printf 'Line %s of a test message about garden tools, holiday plans, invoices and family photos number %s.\r\n' \$i \$RANDOM; done; } > '$1'"
}
mxhas() { # mxhas <user> <subject>: waits for a message in a mailbox
  for _ in $(seq 1 30); do
    if vm "sudo sh -c \"grep -rls 'Subject: $2' /srv/strata/*/.strata-mail/$1/Maildir/\" 2>/dev/null" | grep -q .; then echo found; return; fi
    sleep 2
  done
  echo missing
}
mxsend() { vm "curl -s --url smtp://127.0.0.1:25 --mail-from '$1' --mail-rcpt '$2' --upload-file '$3' && echo sent"; }
# The IMAP sequence number of a message: mxseq <folder> <subject>.
mxseq() { vm "curl -sk --url 'imaps://127.0.0.1:993/$1' --user 'alice:$APASS' -X 'SEARCH SUBJECT $2'" | tr -d '\r' | awk '/^\* SEARCH/ {print $3}'; }
learned() { vm "rspamc stat 2>/dev/null" | tr -d '\r' | awk -v s="$1" '$0 ~ "Statfile: "s {for (i=1;i<=NF;i++) if ($i=="learned:") {gsub(";","",$(i+1)); print $(i+1)}}' | head -1; }

if [ "$(mxget 'print(d["installed"])')" != True ]; then
  check "mail server installed again" "$(mxjob "$(c POST /api/system/components/mail/install)")" "success"
fi
R=$(c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}")
check "turned on" "${R:-ok}" "ok"
check "services running" "$(mxget 'print(all(d["services"].values()))')" "True"
ROOT=$(mxget 'print(d["root"])')

# ---- Spam learning ----
check "Dovecot reads the learning settings" "$(vm "sudo doveconf -n | grep -E '^(imapsieve_from|sieve_pipe_bin_dir)' | sort | tr '\n' ' '")" "imapsieve_from Junk"
check "IMAP loads imap_sieve" "$(vm "sudo doveconf -n | grep -c 'imap_sieve = yes'")" "1"
check "learning programs executable" "$(vm "stat -c '%a' /etc/dovecot/strata/learn/learn-spam.sh /etc/dovecot/strata/learn/learn-ham.sh | sort -u")" "755"
check "learning scripts compile" "$(vm "sudo sievec /etc/dovecot/strata/report-spam.sieve /tmp/e2e-rs.svbin && sudo sievec /etc/dovecot/strata/report-ham.sieve /tmp/e2e-rh.svbin && echo compiled")" "compiled"
check "rspamc reaches rspamd without a password" "$(vm "rspamc stat >/dev/null 2>&1 && echo ok")" "ok"
S0=$(learned BAYES_SPAM); H0=$(learned BAYES_HAM)
mxmsg /tmp/e2e-learn.eml "friend@$DOM" "alice@$DOM" "e2e-learn-1"
check "message delivered" "$(mxsend "friend@$DOM" "alice@$DOM" /tmp/e2e-learn.eml)" "sent"
check "in alice's inbox" "$(mxhas alice e2e-learn-1)" "found"
N=$(mxseq INBOX e2e-learn-1)
check "moved into Junk" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/INBOX' --user 'alice:$APASS' -X 'MOVE ${N:-1} Junk' && echo moved")" "moved"
sleep 3
S1=$(learned BAYES_SPAM)
check "learnt as spam" "$([ -n "$S1" ] && [ "${S1:-0}" -gt "${S0:-0}" ] && echo learnt || echo "spam ${S0:-?} -> ${S1:-?}")" "learnt"
N=$(mxseq Junk e2e-learn-1)
check "moved out of Junk" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/Junk' --user 'alice:$APASS' -X 'MOVE ${N:-1} INBOX' && echo moved")" "moved"
sleep 3
H1=$(learned BAYES_HAM)
check "learnt as not spam" "$([ -n "$H1" ] && [ "${H1:-0}" -gt "${H0:-0}" ] && echo learnt || echo "ham ${H0:-?} -> ${H1:-?}")" "learnt"

# ---- Out-of-office reply (each account its own) ----
c POST /api/users -d '{"username":"mxbob","password":"Mx-Bob-Pass-1","role":"user","groups":[]}' >/dev/null
JB=$(mktemp)
mb() { local m=$1 p=$2; shift 2; curl -s -b "$JB" -c "$JB" -X "$m" -H 'X-Strata: 1' -H 'Content-Type: application/json' "$B$p" "$@"; }
mb POST /api/login -d '{"username":"mxbob","password":"Mx-Bob-Pass-1"}' >/dev/null
VAC='{"enabled":true,"subject":"E2E-Away","message":"I am away, back soon."}'
check "an account without a mailbox gets 404" "$(mxcode mb PUT /api/me/mail/vacation -d "$VAC")" "404"
check "empty message refused" "$(mxcode u PUT /api/me/mail/vacation -d '{"enabled":true,"message":""}')" "400"
check "alice sets her reply" "$(u PUT /api/me/mail/vacation -d "$VAC" | py 'print(d["state"])')" "on"
check "read back" "$(u GET /api/me/mail | py 'print(d["vacation"]["subject"])')" "E2E-Away"
case "$(c GET /api/mail)" in *"back soon"*) ko "the administrators' page does not show it" "shown" ;; *) ok "the administrators' page does not show it" ;; esac
check "script in her mailbox, vmail's" "$(vm "sudo stat -c '%U %a' $ROOT/alice/strata.sieve")" "vmail 600"
check "script holds the reply" "$(vm "sudo cat $ROOT/alice/strata.sieve")" ':subject "E2E-Away"'
mxmsg /tmp/e2e-vac.eml "admin@$DOM" "alice@$DOM" "e2e-vac-1"
mxsend "admin@$DOM" "alice@$DOM" /tmp/e2e-vac.eml >/dev/null
check "the reply reaches the sender" "$(mxhas admin E2E-Away)" "found"
check "an end before the start is refused" "$(mxcode u PUT /api/me/mail/vacation -d '{"enabled":true,"start":"2027-01-10","end":"2027-01-01","message":"x"}')" "400"
check "a reply starting later is scheduled" "$(u PUT /api/me/mail/vacation -d '{"enabled":true,"start":"2099-01-01","message":"Later"}' | py 'print(d["state"])')" "scheduled"
check "with its date condition" "$(vm "sudo cat $ROOT/alice/strata.sieve")" 'currentdate :value "ge" "date" "2099-01-01"'
check "turned off" "$(u PUT /api/me/mail/vacation -d '{"enabled":false}' | py 'print(d["state"])')" "off"
check "script removed" "$(vm "sudo ls $ROOT/alice/strata.sieve 2>&1")" "No such file"

# ---- Let's Encrypt certificate (a test authority stands in) ----
check "NAS certificate until then" "$(mxget 'print(d["cert"]["letsEncrypt"])')" "False"
LE=/var/lib/strata/tls/domains
vm "cd /tmp && openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout e2e-ca.key -out e2e-ca.crt -days 2 -subj '/CN=E2E Test R3' 2>/dev/null &&
    openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout e2e-le.key -out e2e-le.csr -subj '/CN=mail.$DOM' 2>/dev/null &&
    printf 'subjectAltName=DNS:mail.$DOM\n' > e2e-le.ext &&
    openssl x509 -req -in e2e-le.csr -CA e2e-ca.crt -CAkey e2e-ca.key -CAcreateserial -days 1 -extfile e2e-le.ext -out e2e-le.crt 2>/dev/null &&
    sudo mkdir -p $LE && cat e2e-le.crt e2e-ca.crt | sudo tee $LE/mail.$DOM.crt >/dev/null && sudo install -m 600 e2e-le.key $LE/mail.$DOM.key"
c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}" >/dev/null
check "the certificate is used" "$(mxget 'print(d["cert"]["letsEncrypt"], d["cert"]["covers"])')" "True True"
check "Postfix reads the copy" "$(vm "sudo postconf -h smtpd_tls_cert_file")" "/etc/strata/mail-tls/fullchain.pem"
check "key root only" "$(vm "sudo stat -c '%U %a' /etc/strata/mail-tls/privkey.pem")" "root 600"
check "IMAPS serves it" "$(vm "echo | openssl s_client -connect 127.0.0.1:993 2>/dev/null | openssl x509 -noout -subject")" "mail.$DOM"
# A renewal: same name, new certificate, picked up when applied.
vm "cd /tmp && openssl x509 -req -in e2e-le.csr -CA e2e-ca.crt -CAkey e2e-ca.key -CAcreateserial -days 2 -extfile e2e-le.ext -out e2e-le2.crt 2>/dev/null && cat e2e-le2.crt e2e-ca.crt | sudo tee $LE/mail.$DOM.crt >/dev/null"
c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}" >/dev/null
sleep 2
check "renewed certificate served" "$(vm "echo | openssl s_client -connect 127.0.0.1:993 2>/dev/null | openssl x509 -noout -fingerprint -sha256 | cut -d= -f2; openssl x509 -in /tmp/e2e-le2.crt -noout -fingerprint -sha256 | cut -d= -f2" | sort -u | wc -l)" "1"
vm "sudo rm -f $LE/mail.$DOM.crt $LE/mail.$DOM.key /tmp/e2e-ca.* /tmp/e2e-le*"
c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}" >/dev/null
check "back to the NAS certificate" "$(vm "sudo postconf -h smtpd_tls_cert_file; ls /etc/strata/mail-tls 2>&1")" "No such file"

# ---- NAS firewall: opened on a click, closed when turned off ----
fwset() { # fwset <python editing c>: applies a firewall change on trial and confirms it
  local body tok
  body=$(c GET /api/system/network/firewall | py "c=d['config']; $1; print(json.dumps({'config':c,'timeout':120}))")
  tok=$(c PUT /api/system/network/firewall -d "$body" | py 'print(d.get("token",""))')
  if [ -n "$tok" ]; then sleep 4; c POST /api/system/network/firewall/confirm -d "{\"token\":\"$tok\"}" >/dev/null; fi
}
FWWAS=$(c GET /api/system/network/firewall | py 'print(d["config"]["host"].get("enabled", False))')
check "no button while the firewall is off" "$(mxcode c POST /api/mail/firewall -d '{"open":true}')" "$([ "$FWWAS" = True ] && echo 200 || echo 400)"
[ "$FWWAS" = True ] || fwset "c['host']=dict(d['defaultHost'], enabled=True)"
c POST /api/mail/firewall -d '{"open":false}' >/dev/null
check "firewall on, ports not opened by themselves" "$(mxget 'print(d["firewall"], d["firewallOpen"])')" "True False"
check "opened on the button" "$(mxcode c POST /api/mail/firewall -d '{"open":true}')" "200"
check "one rule for the mail ports" "$(c GET /api/system/network/firewall | py 'print([r["ports"] for r in d["config"]["host"]["rules"] if r.get("comment")=="Mail server (StrataOS)"])')" "['25,465,587,993']"
check "loaded in nftables" "$(vm "sudo nft list table inet strata_host" | grep -c '25, 465, 587, 993')" "1"
R=$(c PUT /api/mail -d "{\"enabled\":false,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}]}")
check "closed when turned off" "$(c GET /api/system/network/firewall | py 'print(sum(1 for r in d["config"]["host"]["rules"] if r.get("comment")=="Mail server (StrataOS)"))')" "0"
[ "$FWWAS" = True ] || fwset "c['host']['enabled']=False"
c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}" >/dev/null

# ---- Moving the mail to another volume ----
check "the settings refuse a volume change" "$(c PUT /api/mail -d "{\"enabled\":true,\"volume\":\"/srv/strata/e2e-none\",\"domains\":[{\"name\":\"$DOM\"}]}")" "error"
TO=$(c GET /api/mail | py 'r=d["root"]; t=[v["path"] for v in d["volumes"] if not r.startswith(v["path"]+"/")]; print(t[0] if t else "")')
if [ -z "$TO" ]; then
  ok "move: only one volume on this NAS (not tried)"
else
  check "move job" "$(mxjob "$(c POST /api/mail/move -d "{\"volume\":\"$TO\"}")")" "success"
  check "the mail is on the new volume" "$(mxget 'print(d["root"])')" "$TO/.strata-mail"
  check "messages copied" "$(vm "sudo sh -c \"grep -rls 'Subject: e2e-learn-1' $TO/.strata-mail/alice/Maildir/\" | wc -l")" "1"
  check "services running again" "$(mxget 'print(all(d["services"].values()))')" "True"
  check "alice still reads her mail" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/INBOX' --user 'alice:$APASS' -X 'SEARCH SUBJECT e2e-learn-1'")" "SEARCH "
  OLD=$(mxget 'print(d["oldCopy"])')
  check "old copy kept" "$OLD" "/.strata-mail.old"
  check "moving to a volume that holds it refused" "$(mxcode c POST /api/mail/move -d "{\"volume\":\"$TO\"}")" "400"
  check "old copy deleted on request" "$(mxcode c DELETE /api/mail/old-copy)" "200"
  check "old copy gone" "$(vm "sudo ls -d '$OLD' 2>&1")" "No such file"
fi

# ---- Leave it as 99x-0210 did: off and uninstalled, the mail kept ----
c PUT /api/mail -d "{\"enabled\":false,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}]}" >/dev/null
check "mail server uninstalled" "$(mxjob "$(c POST /api/system/components/mail/uninstall -d '{}')")" "success"
c DELETE /api/users/mxbob >/dev/null
rm -f "$JB"
vm "rm -f /tmp/e2e-*.eml /tmp/e2e-r?.svbin"
