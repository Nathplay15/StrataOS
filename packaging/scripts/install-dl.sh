#!/bin/bash
# Installs the "Download manager" component: aria2, which runs as
# strata-dl.service with its RPC API on the loopback interface only
# (127.0.0.1:6800, secret token in /var/lib/strata/dl/aria2.conf, mode 0600).
# The download folder, the limits and the watched feeds are set in the
# Downloads page of the web interface.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends aria2
echo ">> Download manager (aria2) is installed: enable it and choose its folder in Downloads"
