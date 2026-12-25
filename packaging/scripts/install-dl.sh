#!/bin/bash
# Installs the "Download manager" component: aria2, which runs as
# strata-dl.service under the unprivileged account strata-dl, with its RPC
# API on the loopback interface only (127.0.0.1:6800, secret token in
# /var/lib/strata-dl/aria2.conf, mode 0600). It downloads into private
# staging folders (<volume>/.strata-dl); StrataOS delivers the complete
# files into the chosen folder as the user who added them.
# The download folder, the limits and the watched feeds are set in the
# Downloads page of the web interface.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends aria2
id strata-dl >/dev/null 2>&1 || useradd --system --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin --user-group strata-dl
echo ">> Download manager (aria2) is installed: enable it and choose its folder in Downloads"
