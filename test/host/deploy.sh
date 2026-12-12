#!/usr/bin/env bash
# Builds the Server binaries and runs rsand-serverd on the test Host as a
# systemd unit. Stopgap until `rsand-server install` replaces it.
set -euo pipefail

host="${RSAND_TEST_HOST:-lima-rsand}"
outsider="rsand-outsider"
peer="rsand-peer"
root="$(cd "$(dirname "$0")/../.." && pwd)"

case "$(ssh "$host" uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) echo "unsupported Host architecture" >&2; exit 1 ;;
esac

out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "$out/" ./cmd/rsand-server ./cmd/rsand-serverd)

tar -C "$root/image/base" -c . | ssh "$host" docker build -q -t rsand/base:latest - >/dev/null

remote="$(ssh "$host" mktemp -d)"
tar -C "$root/image/tmux" -c . | ssh "$host" docker build -q -o "type=local,dest=$remote" - >/dev/null
scp -q "$out/rsand-server" "$out/rsand-serverd" "$host:$remote/"
ssh "$host" sudo bash -s "$remote" "$outsider" "$peer" <<'EOF'
set -euo pipefail
remote="$1" outsider="$2" peer="$3"
install -m 0755 "$remote/rsand-server" "$remote/rsand-serverd" /usr/local/bin/
install -D -m 0755 "$remote/tmux" /usr/lib/rsand/tmux
rm -rf "$remote"
groupadd -f rsand
usermod -aG rsand "$SUDO_USER"
id "$outsider" >/dev/null 2>&1 || useradd --system --no-create-home "$outsider"
id "$peer" >/dev/null 2>&1 || useradd --system --no-create-home -G rsand "$peer"
cat >/etc/systemd/system/rsand-serverd.service <<'UNIT'
[Unit]
Description=rsand Server daemon
After=network.target

[Service]
ExecStart=/usr/local/bin/rsand-serverd
RuntimeDirectory=rsand
Restart=on-failure

[Install]
WantedBy=multi-user.target
UNIT
systemctl daemon-reload
systemctl enable --quiet rsand-serverd
systemctl restart rsand-serverd
for _ in $(seq 50); do [ -S /run/rsand/rsand.sock ] && exit 0; sleep 0.1; done
journalctl -u rsand-serverd -n 20 --no-pager >&2
exit 1
EOF
