#!/bin/bash
# Installs WireGuard for the VPN server of StrataOS.
set -euo pipefail
# apt-get waits for another package manager instead of failing.
. "$(dirname "$0")/apt-wait"
export DEBIAN_FRONTEND=noninteractive
apt-get update
apt-get install -y --no-install-recommends wireguard-tools nftables
echo ">> WireGuard is installed"
