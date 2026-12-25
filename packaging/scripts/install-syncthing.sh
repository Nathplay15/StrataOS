#!/bin/bash
# Installs Syncthing from Syncthing's own APT repository (apt.syncthing.net,
# channel stable-v2, every Debian release, amd64 arm64 armhf armel i386),
# never a repackaged copy. Its signing key is checked against the pinned
# fingerprint below before apt trusts it; apt then checks every package
# against it, and the repository is preferred to Debian's older syncthing.
# StrataOS then runs one instance for the NAS (account "syncthing",
# syncthing@syncthing.service) in a sandbox and sets it up.
# With "update": only upgrades the package.
#
# Why this key can be trusted (checked on 24 December 2026):
# - Debian ships Syncthing's release key 37C84554E7E0A261E4F76E1ED26E6ED000654A3E
#   in its own signed package extrepo-offline-data (trixie main,
#   /usr/share/extrepo/offline-data/debian/trixie/syncthing.asc);
# - the current key FBA2E162F2F44657B38F0309E5665F9BD5970C47 (2024-11-24),
#   served at https://syncthing.net/release-key.gpg as the Syncthing
#   documentation says, is certified by that older key;
# - both keys sign the repository (InRelease) and the checksums of every
#   release on GitHub (sha256sum.txt.asc of v2.2.0 and v1.29.5), and
#   keys.openpgp.org serves the same current key.
# Debian's own syncthing (trixie: 1.29.5) is not used: it cannot open the
# database of the App Center container (Syncthing 2), and version 1 is no
# longer developed.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
FPR=FBA2E162F2F44657B38F0309E5665F9BD5970C47
# The older key may be served with it while both sign.
OLD=37C84554E7E0A261E4F76E1ED26E6ED000654A3E
KEYRING=/etc/apt/keyrings/syncthing.gpg
SOURCES=/etc/apt/sources.list.d/syncthing.sources
PREFS=/etc/apt/preferences.d/syncthing.pref
if [ "${1:-}" = update ]; then
  if ! dpkg-query -W -f '${db:Status-Abbrev}' syncthing 2>/dev/null | grep -q '^ii'; then
    echo "Syncthing is not installed" >&2
    exit 1
  fi
  apt-get update
  apt-get install -y --only-upgrade syncthing
  dpkg-query -W -f '${Package} ${Version}\n' syncthing
  echo ">> Syncthing is up to date"
  exit 0
fi
ARCH=$(dpkg --print-architecture)
case "$ARCH" in amd64 | arm64 | armhf | armel | i386) ;; *) echo "Syncthing publishes no package for $ARCH: install it as an app (container) instead" >&2; exit 1 ;; esac
apt-get update
apt-get install -y --no-install-recommends ca-certificates curl gnupg
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --proto '=https' --tlsv1.2 https://syncthing.net/release-key.gpg -o "$tmp/key"
mapfile -t prim < <(gpg --show-keys --with-colons "$tmp/key" 2>/dev/null | awk -F: '$1 == "pub" { want = 1; next } want && $1 == "fpr" { print $10; want = 0 }')
found=0
for f in "${prim[@]}"; do
  case "$f" in
    "$FPR") found=1 ;;
    "$OLD") ;;
    *) echo "unexpected Syncthing signing key: $f (expected $FPR)" >&2; exit 1 ;;
  esac
done
if [ "$found" != 1 ]; then
  echo "unexpected Syncthing signing key: '${prim[*]:-}' (expected $FPR)" >&2
  exit 1
fi
if grep -q 'BEGIN PGP PUBLIC KEY BLOCK' "$tmp/key"; then
  gpg --dearmor < "$tmp/key" > "$tmp/key.gpg"
else
  cp "$tmp/key" "$tmp/key.gpg"
fi
install -d -m 755 /etc/apt/keyrings
install -m 644 "$tmp/key.gpg" "$KEYRING"
cat > "$SOURCES" <<SRC
Types: deb
URIs: https://apt.syncthing.net/
Suites: syncthing
Components: stable-v2
Architectures: $ARCH
Signed-By: $KEYRING
SRC
# Syncthing's documentation advises this: its packages win over Debian's.
cat > "$PREFS" <<PREF
Package: syncthing
Pin: origin apt.syncthing.net
Pin-Priority: 990
PREF
apt-get update
apt-get install -y --no-install-recommends syncthing
# The NAS's instance runs as its own system account, home in /var/lib/syncthing.
if ! getent passwd syncthing >/dev/null; then
  useradd --system --user-group --home-dir /var/lib/syncthing --no-create-home --shell /usr/sbin/nologin --comment "Syncthing (StrataOS)" syncthing
fi
install -d -m 750 -o syncthing -g syncthing /var/lib/syncthing
systemctl enable syncthing@syncthing.service
dpkg-query -W -f '${Package} ${Version}\n' syncthing
echo ">> Syncthing is installed"
