#!/bin/bash
# Installs speech to text: ffmpeg from Debian and whisper.cpp (MIT). Debian
# 13 (trixie) has no whisper.cpp package (it arrives in forky), so the
# upstream build of the pinned release b5907 (whisper.cpp 1.9.6) is
# downloaded and checked against its SHA-256: a portable build (amd64: every
# CPU generation through dynamic backends; arm64: plain ARMv8-A, so it runs
# on a Raspberry Pi 4 or 5), its libraries next to the program ($ORIGIN).
# The model is downloaded by StrataOS itself afterwards (pinned SHA-256).
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends ffmpeg libgomp1 curl ca-certificates

REL=b5907
case "$(dpkg --print-architecture)" in
  amd64) TGZ=whisper-bin-ubuntu-x64.tar.gz; SUM=a6199027fe5b4239c84171d2bca4c0ff44ec86a515494d5a39b237b212d429bd ;;
  arm64) TGZ=whisper-bin-ubuntu-arm64.tar.gz; SUM=da2e86ac058e1db0281167355428665b82c0d92e4506d186a3894bec55ceefef ;;
  *) echo "speech to text is available on amd64 and arm64 only" >&2; exit 1 ;;
esac
DIR=/usr/local/lib/strata/whisper
if [ -x "$DIR/whisper-cli" ] && [ "$(cat "$DIR/.release" 2>/dev/null)" = "$REL" ]; then
  echo ">> whisper.cpp $REL already installed"
  exit 0
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo ">> downloading whisper.cpp ($REL)"
curl -fsSL --proto '=https' --tlsv1.2 --retry 3 -o "$tmp/$TGZ" "https://github.com/ggml-org/whisper.cpp/releases/download/$REL/$TGZ"
echo "$SUM  $tmp/$TGZ" | sha256sum -c --quiet || { echo "checksum mismatch for $TGZ: download refused" >&2; exit 1; }
mkdir "$tmp/x"
# Only plain files and the library links of the archive's own folder.
tar -xzf "$tmp/$TGZ" -C "$tmp/x" --no-same-owner --no-same-permissions
src=$(find "$tmp/x" -mindepth 1 -maxdepth 1 -type d | head -1)
[ -x "$src/whisper-cli" ] || { echo "whisper-cli missing from $TGZ" >&2; exit 1; }
rm -rf "$DIR.new"
install -d -m 755 "$DIR.new"
for f in "$src"/whisper-cli "$src"/lib*.so*; do
  [ -e "$f" ] || continue
  if [ -L "$f" ]; then
    t=$(readlink "$f")
    case "$t" in */*) echo "unexpected link $f" >&2; exit 1 ;; esac
    ln -s "$t" "$DIR.new/$(basename "$f")"
  else
    install -m 755 "$f" "$DIR.new/"
  fi
done
echo "$REL" > "$DIR.new/.release"
rm -rf "$DIR"
mv "$DIR.new" "$DIR"
# The models: readable by the sandbox account whisper runs as (not under
# the daemon's 0700 /var/lib/strata).
install -d -m 755 /usr/local/lib/strata/whisper-models
"$DIR/whisper-cli" --help >/dev/null 2>&1 || { echo "whisper.cpp does not start on this machine" >&2; exit 1; }
echo ">> whisper.cpp is installed"
