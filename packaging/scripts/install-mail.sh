#!/bin/bash
# Installs the mail server: Postfix (SMTP), Dovecot (IMAP, POP3, delivery,
# quotas, Sieve), rspamd (spam filter, DKIM signatures) and Redis (rspamd's
# memory), all from Debian. StrataOS writes their configuration and starts
# them once the mail server is turned on.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
# Postfix without its questions: StrataOS writes main.cf itself.
echo "postfix postfix/main_mailer_type select No configuration" | debconf-set-selections
echo "postfix postfix/mailname string $(hostname -f 2>/dev/null || hostname)" | debconf-set-selections
apt-get update
apt-get install -y --no-install-recommends postfix dovecot-core dovecot-imapd dovecot-lmtpd dovecot-pop3d dovecot-sieve rspamd redis-server
# The owner of every mailbox.
if ! getent passwd vmail >/dev/null; then
	adduser --system --group --home /nonexistent --no-create-home --shell /usr/sbin/nologin vmail
fi
# Postfix needs a main.cf to pass its checks until StrataOS writes its own.
[ -f /etc/postfix/main.cf ] || cp /usr/share/postfix/main.cf.debian /etc/postfix/main.cf 2>/dev/null || touch /etc/postfix/main.cf
# Everything stays off until the mail server is turned on in StrataOS
# (Redis only serves rspamd here, and listens on the loopback only).
for s in postfix dovecot rspamd redis-server; do
	systemctl disable --now "$s.service" || true
done
echo ">> Postfix, Dovecot and rspamd are installed"
