# Upgrading the fork on 10.1.91.56

`scripts/upgrade-prod.sh` is the host-local upgrade entry point. It uses the
existing checkout at `/opt/aicc` and the deployment configuration at
`/opt/aicc/deploy/.env`. Its default branch is `custom` in
`https://github.com/Endless-zby/ai-native-callcenter`.

The full upgrade script has not been run against the server. On 2026-12-01,
SSH/root access, a clean tracked checkout and fetch-only access were checked:
the server fetched `custom` at `8ac7cbe`, while its worktree stayed at `26dacda`
and application containers were left running. Direct GitHub requests also
timed out, so the script bounds each fetch to 45 seconds and retries at most
three times. Network access is not consistently reliable.
Login passwords are entered interactively and are not stored in the script.

## Run an upgrade

First commit and push the intended application changes to `custom`. The
script deploys the fetched GitHub commit, not unpublished local changes.
Choose a maintenance window: replacing the application container can interrupt
active calls. PostgreSQL and FreeSWITCH must already be running.

For a first run, copy the locally reviewed script outside the server checkout.
From the local project directory:

```sh
scp scripts/upgrade-prod.sh home@10.1.91.56:/tmp/aicc-upgrade.sh
ssh home@10.1.91.56
```

On the server, enter the login password when SSH asks, then elevate and run:

```sh
sudo -i
bash /tmp/aicc-upgrade.sh custom
```

Once this script is committed, pushed and present in the server checkout,
subsequent upgrades can use:

```sh
sudo -i
bash /opt/aicc/scripts/upgrade-prod.sh custom
```

The server needs Bash, Git, Docker Engine, Docker Compose v2, `flock` and
Python 3 and GNU `timeout`, plus network access to GitHub and the configured build registries.
It uses the existing `.env` Compose topology and build mirrors. It never
sources `.env` as shell code or prints the resolved configuration and secrets.

## Upgrade behavior

1. Require root and a single host-local upgrade at a time. Refuse tracked
   edits, unexpected untracked files and local branch commits absent from the
   fetched branch. Existing ignored artifacts, `deploy/.env`, its dot-suffixed
   backups and `deploy/flows/` are retained.
2. Fetch the requested branch from the fork and fast-forward the server
   checkout to that exact commit. Missing branches and diverged histories
   stop the upgrade; there is no forced reset or branch fallback. Fetch failure
   after three bounded attempts stops before any checkout or image operation.
3. Resolve the existing Compose configuration, require a source build for
   `aicc`, and retain the current container image under an
   `aicc:before-upgrade-...` tag when one exists.
4. Build `aicc` with the fetched commit as its version. The current container
   continues running during the build. A failed build does not replace it.
5. Recreate only `aicc`, with dependency recreation, implicit builds and
   registry image pulls disabled. Verify that its image ID matches the build.
6. Run `aicc doctor --wait 60s`, including the known LAN and configured public
   NAT addresses, and print the deployed commit and container status.

The script does not run `compose down`, remove volumes, rewrite `.env`,
rebuild FreeSWITCH, prune images or deploy changes to FreeSWITCH configuration.
Such changes still follow [the fork deployment workflow](../CUSTOM-WORKFLOW.md).
The lock coordinates this host-local entry point; do not run another deployment
tool concurrently.

Application migrations run at startup as usual. Take the normal database
backup before a release that changes schema; the retained image is not a
database backup. The script does not automatically roll back after a failed
startup or doctor check. Review the failure and migration compatibility before
using a previous image. A failed upgrade can leave the checkout and image tag
advanced even when the previous container remains running.

Inspect application output after an upgrade:

```sh
cd /opt/aicc/deploy
docker compose logs --tail 200 -f aicc
```
