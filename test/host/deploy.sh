#!/usr/bin/env bash
# Installs this tree's Server and prepares the test accounts.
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

archive="rsand-server_linux_$arch.tar.gz"
tar --format=ustar -czf "$out/$archive" -C "$out" rsand-server rsand-serverd
remote="$(ssh "$host" mktemp -d)"
trap 'rm -rf "$out"; ssh "$host" rm -rf "$remote"' EXIT
scp -q "$root/install.sh" "$out/$archive" "$host:$remote/"
ssh "$host" bash -s "$remote" "$archive" "$outsider" "$peer" <<'EOF'
set -euo pipefail
cd "$1"
sha256sum "$2" >checksums.txt
if ! (curl -fsSL "file://$PWD/install.sh" | sudo RSAND_RELEASE_BASE_URL="file://$PWD" sh -s -- server) >install.log 2>&1; then
  cat install.log >&2
  exit 1
fi
sudo usermod -aG docker "$(id -un)"
id "$3" >/dev/null 2>&1 || sudo useradd --system --no-create-home "$3"
id "$4" >/dev/null 2>&1 || sudo useradd --system --no-create-home -G rsand "$4"
EOF
if ! ssh "$host" 'id -nG | grep -qw rsand && id -nG | grep -qw docker'; then
  # Reconnect so a pre-existing multiplexed login sees the new groups.
  ssh -O exit "$host" 2>/dev/null || true
fi
