#!/usr/bin/env bash
# Push the working tree to the ct106 build container and run a command there.
#
# The source lives on the Windows workstation while the toolchain lives in an
# LXC on the Proxmox node, so every build round-trips through here. Extraction
# uses --no-same-owner because the Windows tar records uids the unprivileged
# container cannot map.
set -euo pipefail

HOST=${LOOM_HOST:-root@192.168.178.85}
CTID=${LOOM_CTID:-106}
DEST=/root/loom

cd "$(dirname "$0")/.."

tar -czf /tmp/loom-src.tgz \
  --exclude='.loom-backups' \
  --exclude='*.tgz' \
  --exclude='.git' \
  go.mod $( [ -f go.sum ] && echo go.sum ) cmd internal scripts examples deploy 2>/dev/null

# accept-new: the script may run from WSL, Git Bash or Windows OpenSSH, and a
# known_hosts that has not yet seen the node must not stop an unattended build.
SSH_OPTS="-o BatchMode=yes -o StrictHostKeyChecking=accept-new"

scp $SSH_OPTS -q /tmp/loom-src.tgz "$HOST":/tmp/loom-src.tgz


# The synced trees are cleared before extraction, because tar only adds. A file
# deleted here otherwise lived on in the container forever: a scratch test I had
# removed kept passing on the builder, which is the same lie as the stale binary
# -- the container quietly disagreeing with the source about what the project
# contains. Only the trees in the tarball are cleared, so the built binary and
# the module cache survive.
ssh $SSH_OPTS "$HOST" "
  pct exec $CTID -- mkdir -p $DEST
  pct exec $CTID -- rm -rf $DEST/cmd $DEST/internal $DEST/scripts $DEST/examples $DEST/deploy
  pct push $CTID /tmp/loom-src.tgz $DEST/src.tgz
  pct exec $CTID -- tar -xzf $DEST/src.tgz -C $DEST --no-same-owner
  pct exec $CTID -- rm -f $DEST/src.tgz
"

if [ $# -gt 0 ]; then
  # The command travels through two shells (the node's, then the container's),
  # so it is base64'd rather than quoted. Interpolating it into a single-quoted
  # `bash -lc '...'` silently truncated any command that contained a quote of
  # its own: a build chained after `grep -v 'no test files'` was dropped on the
  # floor, the deploy copied a stale binary, and the timestamp still looked
  # fresh. Encoding removes the whole class of failure.
  payload=$(printf 'cd %s && export HOME=/root\n%s\n' "$DEST" "$*" | base64 | tr -d '\n')
  ssh $SSH_OPTS "$HOST" \
    "pct exec $CTID -- bash -lc \"echo $payload | base64 -d | bash\""
fi
