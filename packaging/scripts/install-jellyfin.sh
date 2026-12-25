#!/bin/bash
# Installs Jellyfin from the Jellyfin team's own APT repository
# (repo.jellyfin.org, Debian bookworm or trixie, amd64 and arm64), never a
# repackaged copy. The signing key is checked against its known fingerprint
# before apt trusts it; apt then checks every package against it.
# StrataOS then confines the service (systemd drop-in) and configures it.
# With "update": only upgrades the installed packages.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
# Jellyfin Team <team@jellyfin.org>: the primary key of
# https://repo.jellyfin.org/jellyfin_team.gpg.key (the same key as in
# Debian's extrepo-data, which the Jellyfin documentation points to).
FPR=4918AABC486CA052358D778D49023CD01DE21A7B
KEYRING=/etc/apt/keyrings/jellyfin.gpg
SOURCES=/etc/apt/sources.list.d/jellyfin.sources
if [ "${1:-}" = update ]; then
  apt-get update
  mapfile -t pkgs < <(dpkg-query -W -f '${db:Status-Abbrev} ${Package}\n' 'jellyfin*' 2>/dev/null | awk '$1 == "ii" { print $2 }')
  if [ "${#pkgs[@]}" = 0 ]; then
    echo "Jellyfin is not installed" >&2
    exit 1
  fi
  apt-get install -y --only-upgrade "${pkgs[@]}"
  echo ">> Jellyfin is up to date"
  exit 0
fi
ARCH=$(dpkg --print-architecture)
case "$ARCH" in amd64 | arm64) ;; *) echo "Jellyfin publishes no package for $ARCH: install it as an app (container) instead" >&2; exit 1 ;; esac
SUITE=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
case "$SUITE" in bookworm | trixie) ;; *) echo "Jellyfin publishes no package for Debian '$SUITE' yet: install it as an app (container) instead" >&2; exit 1 ;; esac
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gnupg
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' --tlsv1.2 https://repo.jellyfin.org/jellyfin_team.gpg.key -o "$tmp/key.asc"
mapfile -t prim < <(gpg --show-keys --with-colons "$tmp/key.asc" 2>/dev/null | awk -F: '$1 == "pub" { want = 1; next } want && $1 == "fpr" { print $10; want = 0 }')
if [ "${#prim[@]}" != 1 ] || [ "${prim[0]}" != "$FPR" ]; then
  echo "unexpected Jellyfin signing key: '${prim[*]:-}' (expected $FPR)" >&2
  exit 1
fi
gpg --dearmor < "$tmp/key.asc" > "$tmp/key.gpg"
install -d -m 755 /etc/apt/keyrings
install -m 644 "$tmp/key.gpg" "$KEYRING"
cat > "$SOURCES" <<SRC
Types: deb
URIs: https://repo.jellyfin.org/debian
Suites: $SUITE
Components: main
Architectures: $ARCH
Signed-By: $KEYRING
SRC
apt-get update
apt-get install -y jellyfin
systemctl enable jellyfin.service
dpkg-query -W -f '${Package} ${Version}\n' jellyfin-server
echo ">> Jellyfin is installed"
