#!/bin/sh
set -eu

main() {
  repo="JeronimoMendes/rsand"
  case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux) os=linux ;;
    *) echo "unsupported operating system: $(uname -s)" >&2; exit 1 ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
  esac

  if [ -n "${RSAND_RELEASE_BASE_URL:-}" ]; then
    base=${RSAND_RELEASE_BASE_URL%/}
  elif [ "${RSAND_VERSION:-latest}" = latest ]; then
    base="https://github.com/$repo/releases/latest/download"
  else
    base="https://github.com/$repo/releases/download/$RSAND_VERSION"
  fi
  component=rsand
  if [ "${1:-}" = server ]; then
    if [ "$os" != linux ]; then
      echo "Server install requires a Linux Host" >&2
      exit 1
    fi
    component=rsand-server
  fi
  archive="${component}_${os}_${arch}.tar.gz"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT HUP INT TERM
  curl -fsSL "$base/$archive" -o "$tmp/rsand.tgz"
  curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt"
  want=$(awk -v file="$archive" '$2 == file { print $1 }' "$tmp/checksums.txt")
  if [ -z "$want" ]; then
    echo "no checksum for $archive" >&2
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum "$tmp/rsand.tgz" | cut -d' ' -f1)
  else
    got=$(shasum -a 256 "$tmp/rsand.tgz" | cut -d' ' -f1)
  fi
  if [ "$want" != "$got" ]; then
    echo "checksum mismatch for $archive" >&2
    exit 1
  fi

  if [ "$component" = rsand-server ]; then
    tar -xzf "$tmp/rsand.tgz" -C "$tmp" rsand-server rsand-serverd
    "$tmp/rsand-server" install
    return
  fi

  tar -xzf "$tmp/rsand.tgz" -C "$tmp" rsand
  dir=${RSAND_INSTALL_DIR:-$HOME/.local/bin}
  mkdir -p "$dir"
  install -m 0755 "$tmp/rsand" "$dir/rsand"
  echo "installed rsand to $dir/rsand"
  case ":$PATH:" in
    *":$dir:"*) ;;
    *) echo "add $dir to PATH" ;;
  esac
}

main "$@"
