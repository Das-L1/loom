#!/usr/bin/env bash
# Build in the container and install onto the Proxmox node, verifying that the
# binary which lands is the binary that was just built.
#
# This exists because the obvious check is the wrong one. `pct pull` gives the
# copy a fresh mtime whether or not the source was rebuilt, so a build that
# never ran still produced a plausible-looking `ls -l` on the node — the editor
# ran for hours against a binary hours older than its source. The only honest
# check is the content: compare the digest on both sides and refuse to claim
# success when they differ.
set -euo pipefail

HOST=${LOOM_HOST:?set LOOM_HOST, e.g. root@build-host}
CTID=${LOOM_CTID:?set LOOM_CTID, the LXC id}
DEST=/root/loom
TARGET=${LOOM_TARGET:-/usr/local/bin/loom}

cd "$(dirname "$0")/.."

echo "→ syncing and building"
./scripts/sync.sh "set -e
  go vet ./...
  go test -count=1 ./... 2>&1 | grep -Ev 'no test files|^ok' || true
  CGO_ENABLED=0 go build -o $DEST/loom ./cmd/loom
  sha256sum $DEST/loom | cut -d' ' -f1 > $DEST/loom.sha"

built=$(ssh -o BatchMode=yes "$HOST" "pct exec $CTID -- cat $DEST/loom.sha")
if [ -z "$built" ]; then
  echo "✗ no digest came back — the build did not run" >&2
  exit 1
fi
echo "→ built $built"

echo "→ installing to $TARGET"
ssh -o BatchMode=yes "$HOST" "bash -s" <<EOF
set -e
pkill -x loom 2>/dev/null || true
pct pull $CTID $DEST/loom $TARGET.new
chmod +x $TARGET.new
mv -f $TARGET.new $TARGET
EOF

live=$(ssh -o BatchMode=yes "$HOST" "sha256sum $TARGET | cut -d' ' -f1")
if [ "$built" != "$live" ]; then
  echo "✗ deployed binary does not match the build" >&2
  echo "  built $built" >&2
  echo "  live  $live" >&2
  exit 1
fi

echo "✓ $TARGET is $live"
