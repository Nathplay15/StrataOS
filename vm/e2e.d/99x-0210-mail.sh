# shellcheck shell=bash
# Mail server (0.21): Postfix, Dovecot and rspamd from Debian, set up by
# StrataOS. Installed as a component, a domain (e2e-mail.test) with alice and
# admin as mailboxes, mail delivered on port 25 (to a mailbox and an alias),
# the GTUBE test message refused by the spam filter, IMAP over TLS with the
# NAS password, sending through submissions (465) signed with DKIM, sending
# as somebody else refused, the DNS records, the configuration backup, then
# turned off and uninstalled with the mail kept. Needs Internet (Debian
# packages; the port 25 test dials a few public mail servers).
section "Mail server"
DOM=e2e-mail.test
APASS=Alice-Pass-1
# mailjob: like job, for the package install (up to 20 minutes).
mailjob() {
  local id st; id=$(echo "$1" | py 'print(d.get("id",""))' 2>/dev/null)
  [ -n "$id" ] || { echo "no-job: $1"; return; }
  for _ in $(seq 1 600); do
    st=$(c GET "/api/jobs/$id" | py 'print(d["status"])'); [ "$st" != running ] && break; sleep 2
  done
  c GET "/api/jobs/$id" | py 'print(d["status"], d.get("error",""))'
}
mailget() { c GET /api/mail | py "$1"; }
# A message file in the VM: mailmsg <file> <from> <to> <subject> [body].
mailmsg() { vm "printf 'From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@e2e>\r\n\r\n%s\r\n' '$2' '$3' '$4' \"\$(date -R)\" \"\$(date +%s%N)\" '${5:-Hello from the e2e test}' > '$1'"; }
# Waits for a message whose subject matches in a mailbox: maildir_has <user> <subject>.
maildir_has() {
  for _ in $(seq 1 30); do
    # The glob is expanded by root: .strata-mail is readable by vmail only.
    if vm "sudo sh -c \"grep -rls 'Subject: $2' /srv/strata/*/.strata-mail/$1/Maildir/\" 2>/dev/null" | grep -q .; then echo found; return; fi
    sleep 2
  done
  echo "missing"
}

check "not installed yet" "$(mailget 'print(d["installed"])')" "False"
check "turning on needs the packages" "$(c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}]}")" "install the mail server first"
check "mail server installed" "$(mailjob "$(c POST /api/system/components/mail/install)")" "success"
check "packages installed" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev} ' postfix dovecot-imapd dovecot-lmtpd dovecot-sieve rspamd redis-server" | tr -s ' ')" "ii ii ii ii ii ii"
check "vmail user" "$(vm "getent passwd vmail")" "vmail:"
check "services off until turned on" "$(vm "systemctl is-active postfix dovecot rspamd 2>&1 | sort -u | tr '\n' ' '")" "inactive"
check "listed as installed" "$(c GET /api/system/components | py 'print(d.get("mail"))')" "True"

# ---- The assistant's settings ----
check "invalid domain refused" "$(c PUT /api/mail -d '{"domains":[{"name":"not a domain"}]}')" "invalid domain name"
R=$(c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}")
check "turned on" "${R:-ok}" "ok"
check "server name from the domain" "$(mailget 'print(d["config"]["hostname"])')" "mail.$DOM"
check "services running" "$(mailget 'print(sorted(d["services"].items()))')" "[('dovecot', True), ('postfix', True), ('redis-server', True), ('rspamd', True)]"
check "the DKIM key never leaves the NAS" "$(c GET /api/mail)" "\"dkimSelector\":\"strata\""
case "$(c GET /api/mail)" in *"PRIVATE KEY"*) ko "no private key in the API" "found" ;; *) ok "no private key in the API" ;; esac
check "two mailboxes with their addresses" "$(mailget 'print(sorted((m["user"], m["addresses"][0]) for m in d["mailboxes"]))')" "[('admin', 'admin@$DOM'), ('alice', 'alice@$DOM')]"
check "mail kept in a volume's .strata-mail" "$(mailget 'print(d["root"])')" "/.strata-mail"
ROOT=$(mailget 'print(d["root"])')
check "mail folder only for vmail" "$(vm "sudo stat -c '%U %a' '$ROOT'")" "vmail 700"
check "Postfix configuration valid" "$(vm "sudo postfix check && echo valid")" "valid"
check "Dovecot configuration valid" "$(vm "sudo doveconf -n >/dev/null && echo valid")" "valid"
check "main.cf uses the NAS certificate" "$(vm "sudo test -r \"\$(sudo postconf -h smtpd_tls_cert_file)\" && echo readable")" "readable"
check "rspamd reads the DKIM key" "$(vm "sudo -u _rspamd cat /var/lib/rspamd/dkim/$DOM.strata.key | head -1")" "PRIVATE KEY"
check "ports open" "$(vm "ss -ltn | awk '{print \$4}' | grep -Eo ':(25|465|587|993)\$' | sort -u | tr '\n' ' '")" ":25 :465 :587 :993"
check "IMAP 143 and POP3 off" "$(vm "ss -ltn | grep -cE ':(143|995) '")" "0"

# ---- DNS records ----
D=$(c GET "/api/mail/dns?ip=192.0.2.10")
check "MX record" "$(echo "$D" | py 'print([r["zone"] for r in d["records"] if r["kind"]=="mx"][0])')" "$DOM. 3600 IN MX 10 mail.$DOM."
check "A record with the address given" "$(echo "$D" | py 'print([r["value"] for r in d["records"] if r["kind"]=="a"])')" "192.0.2.10"
check "DKIM record" "$(echo "$D" | py 'print([r["name"]+" "+r["value"][:18] for r in d["records"] if r["kind"]=="dkim"][0])')" "strata._domainkey.$DOM v=DKIM1; k=rsa;"
check "SPF and DMARC" "$(echo "$D" | py 'print(sorted(r["value"].split(";")[0] for r in d["records"] if r["kind"] in ("spf","dmarc")))')" "['v=DMARC1', 'v=spf1 mx ~all']"
check "port 25 test answers" "$(c POST /api/mail/port25)" "\"open\":"

# ---- Receiving on port 25 ----
mailmsg /tmp/e2e-in.eml "friend@$DOM" "alice@$DOM" "e2e-in-1"
check "delivered on port 25" "$(vm "curl -s --url smtp://127.0.0.1:25 --mail-from friend@$DOM --mail-rcpt alice@$DOM --upload-file /tmp/e2e-in.eml && echo sent")" "sent"
check "in alice's mailbox" "$(maildir_has alice e2e-in-1)" "found"
check "owned by vmail" "$(vm "sudo stat -c %U $ROOT/alice/Maildir")" "vmail"
mailmsg /tmp/e2e-alias.eml "friend@$DOM" "family@$DOM" "e2e-alias-1"
vm "curl -s --url smtp://127.0.0.1:25 --mail-from friend@$DOM --mail-rcpt family@$DOM --upload-file /tmp/e2e-alias.eml" >/dev/null
check "alias delivered to alice" "$(maildir_has alice e2e-alias-1)" "found"
check "alias delivered to admin" "$(maildir_has admin e2e-alias-1)" "found"
check "unknown address refused" "$(vm "curl -s --url smtp://127.0.0.1:25 --mail-from friend@$DOM --mail-rcpt nobody@$DOM --upload-file /tmp/e2e-in.eml 2>&1; echo rc=\$?")" "rc=55"
GTUBE='XJS*C4JDBQADN1.NSBN3*2IDNEN*GTUBE-STANDARD-ANTI-UBE-TEST-EMAIL*C.34X'
mailmsg /tmp/e2e-spam.eml "friend@$DOM" "alice@$DOM" "e2e-spam-1" "$GTUBE"
# rspamd scans for Postfix only once it has loaded (a fresh install loads its
# maps first, and Postfix lets mail through while rspamd does not answer):
# wait for its controller, then try the spam up to three times.
vm "for i in \$(seq 1 30); do rspamc stat >/dev/null 2>&1 && break; sleep 2; done"
GT=""
for _ in 1 2 3; do
  GT=$(vm "curl -sv --url smtp://127.0.0.1:25 --mail-from friend@$DOM --mail-rcpt alice@$DOM --upload-file /tmp/e2e-spam.eml 2>&1 | grep -E '^< 5' | head -1")
  [ -n "$GT" ] && break
  sleep 5
done
check "spam (GTUBE) refused" "$GT" "< 554"

# ---- IMAP and sending with the NAS password ----
check "alice reads her mail over IMAPS" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/INBOX' --user 'alice:$APASS' -X 'SEARCH SUBJECT e2e-in-1'")" "SEARCH 1"
check "Junk folder made" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/' --user 'alice:$APASS'")" "Junk"
check "wrong password refused" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/INBOX' --user 'alice:wrong-e2e' 2>&1; echo rc=\$?")" "rc=67"
check "account without a mailbox refused" "$(vm "curl -sk --url 'imaps://127.0.0.1:993/INBOX' --user 'nobody-e2e:x' 2>&1; echo rc=\$?")" "rc=67"
mailmsg /tmp/e2e-out.eml "alice@$DOM" "admin@$DOM" "e2e-out-1"
check "alice sends through submissions" "$(vm "curl -sk --url smtps://127.0.0.1:465 --user 'alice:$APASS' --mail-from alice@$DOM --mail-rcpt admin@$DOM --upload-file /tmp/e2e-out.eml && echo sent")" "sent"
check "delivered to admin" "$(maildir_has admin e2e-out-1)" "found"
check "signed with DKIM" "$(vm "sudo grep -rl --exclude='dovecot*' 'Subject: e2e-out-1' $ROOT/admin/Maildir/ | head -1 | xargs sudo sed -n '/^DKIM-Signature:/,/^[^ \t]/p' | tr -d ' \t\n'")" "d=$DOM;"
mailmsg /tmp/e2e-fake.eml "admin@$DOM" "alice@$DOM" "e2e-fake-1"
check "alice cannot send as admin" "$(vm "curl -sk --url smtps://127.0.0.1:465 --user 'alice:$APASS' --mail-from admin@$DOM --mail-rcpt alice@$DOM --upload-file /tmp/e2e-fake.eml 2>&1; echo rc=\$?")" "rc=55"
R=$(vm "curl -s --url smtp://127.0.0.1:587 --user 'alice:$APASS' --mail-from alice@$DOM --mail-rcpt admin@$DOM --upload-file /tmp/e2e-out.eml 2>&1; echo rc=\$?")
case "$R" in *rc=0*) ko "port 587 refuses sending without STARTTLS" "$R" ;; *) ok "port 587 refuses sending without STARTTLS" ;; esac

# ---- Settings for people, quotas, relay ----
R=$(c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\",\"quotaMB\":50},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}],\"relay\":{\"host\":\"smtp.example.net\",\"port\":465,\"user\":\"e2e\",\"password\":\"e2e-relay\"}}")
check "quota and relay saved" "${R:-ok}" "ok"
check "alice's quota in Dovecot" "$(vm "sudo cat /etc/dovecot/strata/users")" "alice:::::::userdb_quota_storage_size=50M"
check "relay in main.cf" "$(vm "sudo postconf -h relayhost smtp_tls_wrappermode")" "[smtp.example.net]:465"
check "relay password readable by root only" "$(vm "sudo stat -c %a /etc/postfix/strata/relay_password")" "600"
check "relay password masked" "$(mailget 'print(d["config"]["relay"]["password"])')" "********"
R=$(c PUT /api/mail -d "{\"enabled\":true,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}],\"aliases\":[{\"address\":\"family@$DOM\",\"to\":[\"alice\",\"admin\"]}]}")
check "relay removed" "$(vm "sudo postconf -h relayhost; ls /etc/postfix/strata/relay_password 2>&1")" "No such file"

# ---- Configuration backup, uninstall ----
check "uninstall blocked while on" "$(c POST /api/system/components/mail/uninstall -d '{}')" "The mail server is on"
R=$(c PUT /api/mail -d "{\"enabled\":false,\"domains\":[{\"name\":\"$DOM\"}],\"accounts\":[{\"user\":\"alice\"},{\"user\":\"admin\"}]}")
check "turned off" "$(vm "systemctl is-active postfix dovecot rspamd 2>&1 | sort -u | tr '\n' ' '")" "inactive"
check "mail server uninstalled" "$(mailjob "$(c POST /api/system/components/mail/uninstall -d '{}')")" "success"
check "packages removed" "$(vm "dpkg-query -W -f '\${db:Status-Abbrev}' postfix 2>/dev/null | grep -q '^ii' && echo installed || echo removed")" "removed"
check "the mail is kept" "$(vm "sudo ls $ROOT")" "alice"
check "settings kept for a reinstall" "$(mailget 'print(d["installed"], d["config"]["domains"][0]["name"])')" "False $DOM"
vm "rm -f /tmp/e2e-*.eml"
