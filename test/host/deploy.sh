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

remote="$(ssh "$host" mktemp -d)"
trap 'rm -rf "$out"; ssh "$host" rm -rf "$remote"' EXIT
scp -q "$out/rsand-server" "$out/rsand-serverd" "$host:$remote/"
ssh "$host" sudo bash -s "$remote" "$outsider" "$peer" <<'EOF'
set -euo pipefail
remote="$1" outsider="$2" peer="$3"
if ! "$remote/rsand-server" install >"$remote/install.log" 2>&1; then
  cat "$remote/install.log" >&2
  exit 1
fi
usermod -aG rsand,docker "$SUDO_USER"
id "$outsider" >/dev/null 2>&1 || useradd --system --no-create-home "$outsider"
id "$peer" >/dev/null 2>&1 || useradd --system --no-create-home -G rsand "$peer"
EOF
if ! ssh "$host" 'id -nG | grep -qw rsand && id -nG | grep -qw docker'; then
  # Reconnect so a pre-existing multiplexed login sees the new groups.
  ssh -O exit "$host" 2>/dev/null || true
fi
