#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

NAME=loom
VERSION=${1:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
OUT=dist

TARGETS="
linux/amd64
linux/arm64
darwin/amd64
darwin/arm64
windows/amd64
"

rm -rf "$OUT"
mkdir -p "$OUT"

echo "building $NAME $VERSION"

for target in $TARGETS; do
  os=${target%/*}
  arch=${target#*/}
  dir="$OUT/${NAME}_${os}_${arch}"
  bin="$dir/$NAME"
  [ "$os" = windows ] && bin="$bin.exe"

  mkdir -p "$dir"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w" -o "$bin" ./cmd/$NAME

  cp README.md LICENSE install.sh "$dir/"
  cp -r examples "$dir/"
  mkdir -p "$dir/docs" && cp docs/NODES.md "$dir/docs/"

  if [ "$os" = windows ] && command -v zip >/dev/null 2>&1; then
    ( cd "$OUT" && zip -qr "${NAME}_${VERSION}_${os}_${arch}.zip" "$(basename "$dir")" )
  else
    if [ "$os" = windows ]; then
      echo "  note: zip not installed, shipping windows as .tar.gz" >&2
    fi
    tar -czf "$OUT/${NAME}_${VERSION}_${os}_${arch}.tar.gz" -C "$OUT" "$(basename "$dir")"
  fi

  printf '  %-24s %s\n' "$os/$arch" "$(du -h "$bin" | cut -f1)"
done

( cd "$OUT" && sha256sum ./*.tar.gz ./*.zip 2>/dev/null > SHA256SUMS || true )

echo
echo "archives in $OUT/"
ls -1 "$OUT" | grep -E '\.(tar\.gz|zip)$' || true
