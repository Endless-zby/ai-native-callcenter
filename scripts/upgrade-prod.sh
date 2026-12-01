#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
set -Eeuo pipefail

fail() {
  printf 'Upgrade refused: %s\n' "$*" >&2
  exit 1
}

main() {
  if [[ ${1:-} == --help || ${1:-} == -h ]]; then
    printf 'Usage: bash upgrade-prod.sh [branch]\nRun as root on 10.1.91.56. Default branch: custom. Checkout: /opt/aicc.\n'
    return
  fi
  [[ $# -le 1 ]] || fail 'expected at most one branch argument'
  [[ $EUID -eq 0 ]] || fail 'sign in as home, run sudo -i, then run this script'

  local branch=${1:-custom}
  local repository=https://github.com/Endless-zby/ai-native-callcenter.git
  local checkout=/opt/aicc
  local step=preflight
  trap 'printf "Upgrade failed during %s (exit %s). No automatic rollback was attempted.\n" "$step" "$?" >&2' ERR

  local required
  for required in git docker flock python3 timeout; do
    command -v "$required" >/dev/null || fail "missing command: $required"
  done
  git check-ref-format --branch "$branch" >/dev/null || fail 'invalid branch name'
  exec 9>/run/lock/aicc-upgrade.lock
  flock -n 9 || fail 'another host-local upgrade is running'

  cd "$checkout"
  [[ $(git rev-parse --show-toplevel) == "$checkout" ]] || fail 'expected a Git checkout at /opt/aicc'
  [[ -f deploy/.env ]] || fail 'missing /opt/aicc/deploy/.env; this script upgrades an existing deployment'
  local dirty untracked
  dirty=$(git status --porcelain --untracked-files=no)
  [[ -z $dirty ]] || fail 'tracked files have local changes; commit them locally and push first'
  untracked=$(git ls-files --others --exclude-standard -- . \
    ':(exclude)deploy/.env' ':(exclude)deploy/.env.bak.*' ':(exclude)deploy/flows/**')
  [[ -z $untracked ]] || fail 'untracked files exist outside deployment configuration/flows; move them out before building'
  docker info >/dev/null
  docker compose version

  step='fetching source'
  printf '== Fetch %s from %s\n' "$branch" "$repository"
  local attempt fetched=0
  for attempt in 1 2 3; do
    if GIT_TERMINAL_PROMPT=0 timeout --kill-after=5s 45s git fetch --no-tags "$repository" "+refs/heads/$branch:refs/remotes/origin/$branch"; then
      fetched=1
      break
    fi
    printf 'Fetch attempt %s/3 failed; checking out or publishing code has not started.\n' "$attempt" >&2
    if [[ $attempt -lt 3 ]]; then sleep 3; fi
  done
  [[ $fetched -eq 1 ]] || fail 'could not fetch the requested branch after three attempts'
  local revision
  revision=$(git rev-parse --verify "refs/remotes/origin/$branch^{commit}")
  if git cat-file -e "$revision:deploy/.env" 2>/dev/null; then
    fail 'the fetched branch tracks deploy/.env; refusing to replace production configuration'
  fi
  if git show-ref --verify --quiet "refs/heads/$branch"; then
    git merge-base --is-ancestor "refs/heads/$branch" "$revision" || fail 'local branch has commits absent from the requested remote branch'
    git switch --no-overwrite-ignore "$branch"
    git merge --ff-only "$revision"
  else
    git switch --no-overwrite-ignore --create "$branch" "$revision"
  fi
  [[ $(git rev-parse HEAD) == "$revision" ]] || fail 'checkout does not match the fetched commit'
  git log -1 --oneline

  step='validating compose configuration'
  cd "$checkout/deploy"
  local settings
  settings=$(docker compose config --format json | python3 -c '
import json
import sys
services = json.load(sys.stdin)["services"]
app = services["aicc"]
if not app.get("build") or not app.get("image"):
    sys.exit("The aicc service must have a source build and an image name.")
print(app["image"])
print("PUBLIC_IP=" + (services.get("freeswitch", {}).get("environment", {}).get("FS_EXTERNAL_IP") or ""))
')
  local image=${settings%%$'\n'*}
  local public_ip=${settings#*$'\n'}
  public_ip=${public_ip#PUBLIC_IP=}
  local host_addrs=10.1.91.56,127.0.0.1
  [[ -z $public_ip ]] || host_addrs+=",$public_ip"

  local previous_container previous_image backup_tag
  previous_container=$(docker compose ps --all --quiet aicc)
  if [[ -n $previous_container ]]; then
    previous_image=$(docker inspect --format '{{.Image}}' "$previous_container")
    backup_tag="aicc:before-upgrade-$(date -u +%Y%m%dT%H%M%SZ)-$$"
    docker image tag "$previous_image" "$backup_tag"
    printf '== Previous application image retained as %s\n' "$backup_tag"
  fi

  step='building the application image'
  printf '== Build commit %s as %s; the current container keeps running during the build\n' "$revision" "$image"
  docker compose build --build-arg "VERSION=$revision" aicc
  local expected_image
  expected_image=$(docker image inspect --format '{{.Id}}' "$image")

  step='recreating the application container'
  printf '== Replace aicc; active application calls may be interrupted\n'
  docker compose up -d --no-deps --force-recreate --no-build --pull never aicc
  local container actual_image
  container=$(docker compose ps --quiet aicc)
  [[ -n $container ]] || fail 'the application container is not running'
  actual_image=$(docker inspect --format '{{.Image}}' "$container")
  [[ $actual_image == "$expected_image" ]] || fail 'the container is not running the image that was just built'

  step='checking the upgraded application'
  docker compose exec -T aicc aicc doctor --host-addrs "$host_addrs" --wait 60s
  docker compose ps
  printf '== Upgrade complete: branch=%s commit=%s image=%s\n' "$branch" "$revision" "$actual_image"
}

main "$@"
