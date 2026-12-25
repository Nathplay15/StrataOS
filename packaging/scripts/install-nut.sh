#!/bin/bash
# Installs Network UPS Tools.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y nut-client nut-server
upsc -V
echo ">> NUT is ready"
