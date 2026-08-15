#!/usr/bin/env sh
set -eu

NAME=loom
MIN_GO=1.24

say()  { printf '%s\n' "$*"; }
warn() { printf '%s\n' "$*" >&2; }
die()  { printf 'install: %s\n' "$*" >&2; exit 1; }

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

case "${1:-}" in
  -h|--help)
    cat <<EOF
usage: ./install.sh [-p PREFIX] [-n]

  -p PREFIX  install into PREFIX/bin instead of choosing one
  -n         build only, do not install

Installs a prebuilt binary if one sits beside this script, otherwise builds
from source with Go $MIN_GO or newer.
EOF
    exit 0
    ;;
esac

PREFIX=
BUILD_ONLY=0
while getopts ':p:n' opt 2>/dev/null; do
  case "$opt" in
    p) PREFIX=$OPTARG ;;
    n) BUILD_ONLY=1 ;;
    *) die "unknown option; try --help" ;;
  esac
done

os=$(uname -s 2>/dev/null || echo unknown)
arch=$(uname -m 2>/dev/null || echo unknown)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
esac

binary=

if [ -x "$here/$NAME" ] && [ ! -d "$here/cmd" ]; then
  binary="$here/$NAME"
  say "found a prebuilt binary: $binary"
elif [ -x "$here/dist/${NAME}_$(printf '%s' "$os" | tr 'A-Z' 'a-z')_$arch/$NAME" ]; then
  binary="$here/dist/${NAME}_$(printf '%s' "$os" | tr 'A-Z' 'a-z')_$arch/$NAME"
  say "found a prebuilt binary: $binary"
fi

if [ -z "$binary" ]; then
  [ -d "$here/cmd/$NAME" ] || die "no prebuilt binary and no source tree here"

  command -v go >/dev/null 2>&1 || die "building needs Go $MIN_GO or newer: https://go.dev/dl/"

  have=$(go env GOVERSION 2>/dev/null | sed 's/^go//')
  lowest=$(printf '%s\n%s\n' "$MIN_GO" "$have" | sort -t. -k1,1n -k2,2n | head -1)
  [ "$lowest" = "$MIN_GO" ] || die "Go $have is too old; $MIN_GO or newer is needed"

  say "building $NAME with Go $have for $os/$arch"
  ( cd "$here" && CGO_ENABLED=0 go build -trimpath -o "$here/$NAME" ./cmd/$NAME )
  binary="$here/$NAME"
fi

if [ "$BUILD_ONLY" -eq 1 ]; then
  say "built $binary"
  exit 0
fi

if [ -z "$PREFIX" ]; then
  if [ -w /usr/local/bin ] 2>/dev/null; then
    PREFIX=/usr/local
  else
    PREFIX="$HOME/.local"
  fi
fi
dest="$PREFIX/bin"

mkdir -p "$dest" || die "cannot create $dest"
[ -w "$dest" ] || die "cannot write to $dest; re-run with sudo, or -p ~/.local"

install -m755 "$binary" "$dest/$NAME" 2>/dev/null || {
  cp "$binary" "$dest/$NAME" && chmod 755 "$dest/$NAME"
} || die "could not install into $dest"

say "installed $dest/$NAME"

case ":$PATH:" in
  *":$dest:"*) ;;
  *)
    warn ""
    warn "$dest is not on your PATH. Add it:"
    warn "    export PATH=\"$dest:\$PATH\""
    ;;
esac

if [ -x "$dest/$NAME" ]; then
  found=$("$dest/$NAME" probe 2>/dev/null | sed -n '/^capabilities/,/^$/p' | grep ' yes$' | awk '{print $1}' | tr '\n' ' ')
  say ""
  if [ -n "$found" ]; then
    say "detected here: $found"
  else
    say "nothing detected that needs a daemon; the core, values, files,"
    say "system, network and program I/O nodes still work."
  fi
  say ""
  say "run '$NAME' to open the editor, '$NAME probe' for the full scan,"
  say "or '$NAME examples/disk-panel.loom.json' for something that runs anywhere."
fi
