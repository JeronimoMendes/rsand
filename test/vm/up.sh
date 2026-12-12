#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

name=rsand
include="Include ~/.lima/$name/ssh.config"
ssh_config="$HOME/.ssh/config"

if ! limactl list -q | grep -qx "$name"; then
  limactl create --name "$name" --tty=false rsand.yaml
fi
limactl start --tty=false "$name"

mkdir -p "$HOME/.ssh"
touch "$ssh_config"
if ! grep -qxF "$include" "$ssh_config"; then
  { echo "$include"; cat "$ssh_config"; } >"$ssh_config.rsand.tmp"
  cat "$ssh_config.rsand.tmp" >"$ssh_config"
  rm "$ssh_config.rsand.tmp"
fi

RSAND_TEST_HOST="lima-$name" ../host/deploy.sh
