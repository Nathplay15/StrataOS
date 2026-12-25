#!/bin/bash
# Installs Plex Media Server from Plex's own APT repository (repo.plex.tv,
# amd64 and arm64), never a repackaged copy. Plex is proprietary software.
# The signing key is checked against the fingerprint Plex publishes
# (support.plex.tv, "Enable repository updating for supported Linux server
# distributions") before apt trusts it; apt then checks every package.
# StrataOS then confines the service (systemd drop-in) and configures it.
# With "update": only upgrades the installed package.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
FPR=6EFFEB478A6559D75C7C4FE706C521790B9CFFDE # Plex Inc. (SHA-512), PlexSign.v2.key
KEYRING=/etc/apt/keyrings/plexmediaserver.v2.gpg
LIST=/etc/apt/sources.list.d/plex.list
# The package may ship its own source file: it must not add the repository
# a second time (apt refuses two Signed-By for one source).
quiet_own_list() {
  local own=/etc/apt/sources.list.d/plexmediaserver.list
  if [ -f "$own" ] && grep -q '^[[:space:]]*deb' "$own"; then
    sed -i 's/^\([[:space:]]*deb\)/# \1/' "$own"
  fi
}
if [ "${1:-}" = update ]; then
  apt-get update
  apt-get install -y --only-upgrade plexmediaserver
  quiet_own_list
  echo ">> Plex is up to date"
  exit 0
fi
case "$(dpkg --print-architecture)" in amd64 | arm64) ;; *) echo "Plex publishes no package for this processor here: install it as an app (container) instead" >&2; exit 1 ;; esac
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gnupg
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' --tlsv1.2 https://downloads.plex.tv/plex-keys/PlexSign.v2.key -o "$tmp/key.asc"
mapfile -t prim < <(gpg --show-keys --with-colons "$tmp/key.asc" 2>/dev/null | awk -F: '$1 == "pub" { want = 1; next } want && $1 == "fpr" { print $10; want = 0 }')
if [ "${#prim[@]}" != 1 ] || [ "${prim[0]}" != "$FPR" ]; then
  echo "unexpected Plex signing key: '${prim[*]:-}' (expected $FPR)" >&2
  exit 1
fi
gpg --dearmor < "$tmp/key.asc" > "$tmp/key.gpg"
install -d -m 755 /etc/apt/keyrings
install -m 644 "$tmp/key.gpg" "$KEYRING"
quiet_own_list
echo "deb [signed-by=$KEYRING] https://repo.plex.tv/deb/ public main" > "$LIST"
apt-get update
apt-get install -y plexmediaserver
quiet_own_list
systemctl enable plexmediaserver.service
dpkg-query -W -f '${Package} ${Version}\n' plexmediaserver
echo ">> Plex Media Server is installed"
