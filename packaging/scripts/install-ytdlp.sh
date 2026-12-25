#!/bin/bash
# Installs the optional "Video page resolution" component: yt-dlp, used by
# the download manager to turn a video page (YouTube, PeerTube…) into the
# direct media address aria2 can fetch.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends yt-dlp
echo ">> yt-dlp is installed: the download manager can resolve video pages (Downloads settings)"
