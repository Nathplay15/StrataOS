#!/bin/bash
# Publishes dist/*.deb into a signed APT repository in dist/apt (amd64 and
# arm64), with two suites: "stable" (final releases) and "testing" (every
# release, pre-releases included: the beta channel). Serve dist/apt over HTTPS
# and build the package with REPO_URL pointing to it: installed systems then
# update from it.
#
# A package whose version holds "~" (0.8.0~beta.1) is a pre-release
# (backend/internal/release): it goes to pool/testing, the others to
# pool/main. "stable" lists pool/main only, "testing" the whole pool; apt
# then installs the newest version of the suites a NAS follows.
#
# Only the newest KEEP_STABLE final releases and KEEP_TESTING pre-releases
# are published, per architecture: GitHub Pages refuses a site above 1 GB
# and every release adds about 50 MB (both architectures; the whole
# repository was 1.2 GB with every release). Older packages stay on the GitHub
# releases; a NAS a few versions behind still updates (apt only needs the
# newest one), and the previous final release stays in the pool for the
# automatic rollback after a failed update (update-check). The pool is
# rebuilt from scratch, so the indexes list exactly what it holds.
#
#   make-repo.sh            build the repository
#   make-repo.sh key        only prepare the key (the package embeds its public part)
#   make-repo.sh sign FILE  write FILE.asc, a detached armored signature (SHA256SUMS)
#
# Signing key: packaging/keys/gnupg (created on first use, never published),
# or, in CI, an armored private key in $APT_SIGNING_KEY. Its public part is
# packaging/keys/strataos-archive.gpg, embedded in the package.
set -euo pipefail
cd "$(dirname "$0")/.."
REPO=dist/apt
ARCHS="amd64 arm64"
KEEP_STABLE=${KEEP_STABLE:-4}  # final releases kept per architecture ("stable")
KEEP_TESTING=${KEEP_TESTING:-4} # pre-releases kept per architecture (only in "testing")

if [ -n "${APT_SIGNING_KEY:-}" ]; then
  GNUPGHOME=$(mktemp -d)
  export GNUPGHOME
  trap 'rm -rf "$GNUPGHOME"' EXIT
  printf '%s\n' "$APT_SIGNING_KEY" | gpg --batch --quiet --import
  KEYID=$(gpg --batch --list-secret-keys --with-colons | awk -F: '/^fpr/ {print $10; exit}')
  [ -n "$KEYID" ] || { echo "APT_SIGNING_KEY holds no private key"; exit 1; }
  # The packages trust packaging/keys/strataos-archive.gpg: signing with
  # another key would break updates.
  if [ -s packaging/keys/strataos-archive.gpg ] && ! gpg --show-keys --with-colons packaging/keys/strataos-archive.gpg | grep -q ":$KEYID:"; then
    echo "APT_SIGNING_KEY is not the key of packaging/keys/strataos-archive.gpg"; exit 1
  fi
else
  export GNUPGHOME="$PWD/packaging/keys/gnupg"
  KEYID_FILE=packaging/keys/keyid
  if [ ! -s "$KEYID_FILE" ]; then
    echo ">> Creating the StrataOS archive signing key (packaging/keys, never publish gnupg/)"
    mkdir -p "$GNUPGHOME"; chmod 700 "$GNUPGHOME"
    gpg --batch --quiet --passphrase '' --quick-gen-key "StrataOS Archive <archive@strataos.local>" ed25519 sign never
    gpg --batch --list-keys --with-colons archive@strataos.local | awk -F: '/^fpr/ {print $10; exit}' > "$KEYID_FILE"
  fi
  KEYID=$(cat "$KEYID_FILE")
  gpg --batch --yes --export "$KEYID" > packaging/keys/strataos-archive.gpg
fi
case "${1:-}" in
  key) exit 0 ;;
  sign)
    [ -n "${2:-}" ] || { echo "usage: make-repo.sh sign FILE"; exit 1; }
    gpg --batch --yes --local-user "$KEYID" --armor --detach-sign -o "$2.asc" "$2"
    gpg --batch --verify "$2.asc" "$2"
    exit 0 ;;
esac

case "$KEEP_STABLE$KEEP_TESTING" in *[!0-9]*) echo "KEEP_STABLE and KEEP_TESTING are numbers"; exit 1 ;; esac
[ "$KEEP_STABLE" -ge 2 ] || { echo "KEEP_STABLE must be at least 2 (the rollback needs the previous release)"; exit 1; }
# A fresh pool and fresh indexes: nothing of an earlier run survives.
rm -rf dist/apt/pool dist/apt/dists
mkdir -p "$REPO/pool/main/s/strataos" "$REPO/pool/testing/s/strataos"
# "<arch> <kind> <version> <file>" for every package, then the newest
# KEEP_* versions of each architecture and kind.
list=$(mktemp)
for f in dist/strataos_*.deb; do
  [ -f "$f" ] || continue
  v=$(dpkg-deb -f "$f" Version); a=$(dpkg-deb -f "$f" Architecture)
  case "$v" in *~*) k=testing ;; *) k=main ;; esac
  printf '%s %s %s %s\n' "$a" "$k" "$v" "$f" >> "$list"
done
for a in $(cut -d' ' -f1 "$list" | sort -u); do
  for k in main testing; do
    n=$KEEP_STABLE; [ "$k" = testing ] && n=$KEEP_TESTING
    versions=$(awk -v a="$a" -v k="$k" '$1 == a && $2 == k {print $3}' "$list" | sort -u | sort -V | tail -n "$n")
    for v in $versions; do
      awk -v a="$a" -v k="$k" -v v="$v" '$1 == a && $2 == k && $3 == v {print $4}' "$list" | head -1 |
        while read -r f; do cp "$f" "$REPO/pool/$k/s/strataos/"; done
    done
    dropped=$(awk -v a="$a" -v k="$k" '$1 == a && $2 == k {print $3}' "$list" | sort -u | sort -V | head -n "-$n" | tr '\n' ' ')
    [ -z "$dropped" ] || echo ">> $a $k: not published (older than the newest $n): $dropped"
  done
done
rm -f "$list"
(
  cd "$REPO"
  for suite in stable testing; do
    src=pool
    [ "$suite" = stable ] && src=pool/main
    for a in $ARCHS; do
      mkdir -p "dists/$suite/main/binary-$a"
      apt-ftparchive --arch "$a" packages "$src" > "dists/$suite/main/binary-$a/Packages"
      gzip -9kf "dists/$suite/main/binary-$a/Packages"
    done
    apt-ftparchive \
      -o APT::FTPArchive::Release::Origin=StrataOS -o APT::FTPArchive::Release::Label=StrataOS \
      -o APT::FTPArchive::Release::Suite=$suite -o APT::FTPArchive::Release::Codename=$suite \
      -o APT::FTPArchive::Release::Components=main -o "APT::FTPArchive::Release::Architectures=$ARCHS" \
      release "dists/$suite" > "dists/$suite/Release"
    gpg --batch --yes --default-key "$KEYID" --clearsign -o "dists/$suite/InRelease" "dists/$suite/Release"
    gpg --batch --yes --default-key "$KEYID" -abs -o "dists/$suite/Release.gpg" "dists/$suite/Release"
  done
)
# Release notes, shown by the Updates page before an update (notes/<version>.md).
if [ -d packaging/release-notes ]; then
  mkdir -p "$REPO/notes"
  for n in packaging/release-notes/[0-9]*.md; do
    [ -f "$n" ] || continue
    { cat "$n"; [ -f packaging/release-notes/footer.md ] && cat packaging/release-notes/footer.md; } > "$REPO/notes/$(basename "$n")"
  done
fi
gpg --batch --yes --export "$KEYID" > "$REPO/strataos-archive.gpg"
echo ">> Repository ready in $REPO: stable $(ls "$REPO/pool/main/s/strataos" | wc -l) package(s), testing $(find "$REPO/pool" -name '*.deb' | wc -l), $(du -sh "$REPO" | cut -f1)"
