#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Build the branch this production host checks out and restart the stack.
#
#   scripts/deploy-prod.sh [branch]     # default: custom
#
# The application image is built on the production host from its own clone at
# /opt/aicc: no registry is involved, and PostgreSQL and FreeSWITCH are left
# running with their volumes. The deploy ends with aicc doctor.
set -euo pipefail

BRANCH="${1:-custom}"
HOST="${AICC_PROD_HOST:-aicc-root}"
DEPLOY_DIR=/opt/aicc/deploy
# The address doctor checks against: the host's own, read from the host
# rather than written down here.
EXTERNAL_IP="${AICC_PROD_IP:-}"

echo "== $HOST: check the build checkout is clean"
# The production checkout is a build source, never an edit target. Refuse to
# reset over somebody's local change: it would be destroyed silently, and the
# image would look deployable while the code it was built from was never in
# the repository. Untracked deployment artifacts (.env, flows/, backups) are
# not reported by --untracked-files=no and do not block.
if ! DIRTY=$(ssh "$HOST" "cd /opt/aicc && git status --porcelain --untracked-files=no"); then
  echo "cannot inspect /opt/aicc on $HOST (SSH failed); deploy aborted" >&2
  exit 1
fi
if [ -n "$DIRTY" ]; then
  echo "refusing: /opt/aicc has uncommitted tracked changes; edit locally, push, then deploy" >&2
  printf '%s\n' "$DIRTY" >&2
  exit 1
fi

echo "== $HOST: pull $BRANCH"
ssh "$HOST" "cd /opt/aicc && git fetch origin --prune && git checkout '$BRANCH' && git reset --hard 'origin/$BRANCH' && git log --oneline -1"

echo "== build the application image"
ssh "$HOST" "cd $DEPLOY_DIR && docker compose build aicc"

echo "== restart the application container"
# --force-recreate: rebuilding with the same tag does not always make compose
# replace the container, and a deploy that leaves the old binary running looks
# like a success. Only aicc is recreated; PostgreSQL and the switch stay up.
ssh "$HOST" "cd $DEPLOY_DIR && docker compose up -d --force-recreate aicc && docker compose ps"

echo "== doctor"
if [ -z "$EXTERNAL_IP" ]; then
  EXTERNAL_IP=$(ssh "$HOST" "hostname -I | cut -d' ' -f1")
fi
# This deployment advertises FS_EXTERNAL_IP (the public NAT address) for
# media, and doctor checks it against --host-addrs. The address is not on the
# host's interfaces, so pass it explicitly beside the host's own address;
# without it every deploy reports EXTERNAL_IP_NOT_ON_HOST.
PUBLIC_IP=$(ssh "$HOST" "cd $DEPLOY_DIR && grep '^FS_EXTERNAL_IP=' .env | head -1 | cut -d= -f2-")
HOST_ADDRS="$EXTERNAL_IP,127.0.0.1"
if [ -n "$PUBLIC_IP" ] && [ "$PUBLIC_IP" != "$EXTERNAL_IP" ]; then
  HOST_ADDRS="$HOST_ADDRS,$PUBLIC_IP"
fi
ssh "$HOST" "cd $DEPLOY_DIR && docker compose exec -T aicc aicc doctor --host-addrs $HOST_ADDRS --wait 60s"
