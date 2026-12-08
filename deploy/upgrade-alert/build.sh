#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BASE="${FS_ALERT_BASE_IMAGE:-${AICC_FS_IMAGE:-rasonyang/freeswitch-aicc:v0.9.1}}"
echo "building aicc-freeswitch:upgrade-alert from ${BASE}"
docker build \
  -f "$ROOT/upgrade-alert/Dockerfile" \
  --build-arg FS_BASE_IMAGE="$BASE" \
  -t aicc-freeswitch:upgrade-alert \
  "$ROOT/upgrade-alert"
