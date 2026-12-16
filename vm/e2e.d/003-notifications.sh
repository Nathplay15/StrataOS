# Notifications (sourced by vm/e2e-test.sh or vm/e2e-section.sh).
section "Notifications"
# Valid from yesterday: certificates starting "now" on the host were "not
# valid yet" for the NAS whenever its clock was a little behind (seen on
# the 0.18.6 run). OpenSSL 3.4+ (-not_before/-not_after).
NB=$(date -u -d '-1 day' +%Y%m%d%H%M%SZ); NA=$(date -u -d '+2 days' +%Y%m%d%H%M%SZ)
openssl req -x509 -newkey rsa:2048 -nodes -not_before "$NB" -not_after "$NA" -subj "/CN=Strata test CA" -keyout "$TMP/ca.key" -out "$TMP/ca.pem" 2>/dev/null
openssl req -newkey rsa:2048 -nodes -subj "/CN=10.0.2.2" -keyout "$TMP/srv.key" -out "$TMP/srv.csr" 2>/dev/null
printf 'subjectAltName=IP:10.0.2.2\n' > "$TMP/san.ext"
openssl x509 -req -in "$TMP/srv.csr" -CA "$TMP/ca.pem" -CAkey "$TMP/ca.key" -CAcreateserial -not_before "$NB" -not_after "$NA" -extfile "$TMP/san.ext" -out "$TMP/srv.pem" 2>/dev/null
vm "echo '$(cat "$TMP/ca.pem")' | sudo tee /usr/local/share/ca-certificates/strata-test.crt >/dev/null && sudo update-ca-certificates >/dev/null 2>&1"
python3 -I vm/test-sinks.py "$TMP/sinks" --cert "$TMP/srv.pem" --key "$TMP/srv.key" > "$TMP/sinks.out" 2>&1 &
SINKS_PID=$!
for _ in $(seq 1 20); do grep -q ready "$TMP/sinks.out" 2>/dev/null && break; sleep 0.5; done
notif() { # notif <port> <security> -> result of the test notification
  c GET /api/settings | py "d.update(webhookUrl='http://10.0.2.2:8720/hook', smtpHost='10.0.2.2', smtpPort=$1, smtpSecurity='$2', smtpUser='', smtpFrom='nas@strata.test', notifyEmail='admin@strata.test'); print(json.dumps(d))" | c PUT /api/settings -d @- >/dev/null
  c POST /api/settings/test-notification
}
check "SMTP implicit TLS + webhook" "$(notif 8465 tls)" '"ok":true'
check "mail received over TLS" "$(cat "$TMP/sinks/mail.log" 2>/dev/null)" "[tls]"
check "webhook received" "$(cat "$TMP/sinks/webhook.log" 2>/dev/null)" "Test de notification"
check "STARTTLS required but not offered -> error" "$(notif 8525 starttls)" "STARTTLS"
check "plain SMTP (local network)" "$(notif 8525 none)" '"ok":true'
check "mail received in plain" "$(cat "$TMP/sinks/mail.log")" "[plain]"
c GET /api/settings | py "d.update(webhookUrl='', smtpHost='', notifyEmail=''); print(json.dumps(d))" | c PUT /api/settings -d @- >/dev/null
kill "$SINKS_PID" 2>/dev/null; SINKS_PID=""
