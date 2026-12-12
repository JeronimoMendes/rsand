#!/usr/bin/env bash
# Installs Docker and Sysbox on an Ubuntu 24.04 test Host. Run as root; idempotent.
# Stopgap until `rsand-server install` provisions Hosts.
set -euo pipefail

SYSBOX_VERSION=0.7.2
user="${1:-${SUDO_USER:-}}"

if ! command -v docker >/dev/null; then
  curl -fsSL https://get.docker.com | sh
fi
if [ -n "$user" ]; then
  usermod -aG docker "$user"
fi

if [ "$(dpkg-query -W -f='${Version}' sysbox-ce 2>/dev/null)" != "${SYSBOX_VERSION}.linux" ]; then
  arch="$(dpkg --print-architecture)"
  deb="$(mktemp -d)/sysbox.deb"
  curl -fsSL -o "$deb" "https://github.com/nestybox/sysbox/releases/download/v${SYSBOX_VERSION}/sysbox-ce_${SYSBOX_VERSION}.linux_${arch}.deb"
  docker rm -f $(docker ps -aq) 2>/dev/null || true
  DEBIAN_FRONTEND=noninteractive apt-get install -y jq "$deb"
fi

docker info --format '{{json .Runtimes}}' | grep -q sysbox-runc
