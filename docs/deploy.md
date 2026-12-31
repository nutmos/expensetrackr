# Deploying

The `Deploy (Lightsail)` workflow ([`.github/workflows/deploy.yml`](../.github/workflows/deploy.yml))
runs [`deploy/lightsail/deploy.sh`](../deploy/lightsail/deploy.sh) on a
Lightsail instance over SSH. The script runs three containers on one Docker
network:

```
browser ──HTTPS──▶ [Cloudflare] ──HTTPS──▶ Caddy :443 ──HTTP──▶ app :8080 ──▶ Postgres
```

Caddy ([`deploy/lightsail/Caddyfile`](../deploy/lightsail/Caddyfile))
terminates TLS and proxies to the app. The app trusts the `X-Real-IP` and
`X-Forwarded-Proto` headers only from the Docker network's subnet
(`EXPENSE_TRUSTED_PROXIES`, set by the script), so it sees the real client
address (failed-login throttling is per username and address) and marks the
session cookie `Secure`.

## Settings

Repository variables (or secrets) used by the workflow:

| Setting | Required | Meaning |
|---|---|---|
| `LIGHTSAIL_IP_ADDR` | yes | Public IP of the instance (SSH target) |
| `LIGHTSAIL_SSH_KEY_PAIR` | yes (secret) | Private key (.pem) of the instance's key pair |
| `LIGHTSAIL_USER` | no | SSH user, default `ec2-user` |
| `LIGHTSAIL_DOMAIN` | no | Domain to serve instead of the bare IP |
| `LIGHTSAIL_CLOUDFLARE` | no | `true` when `LIGHTSAIL_DOMAIN` is proxied by Cloudflare |
| `CLOUDFLARE_ORIGIN_CERT` | no (secret) | Cloudflare Origin CA certificate (PEM) |
| `CLOUDFLARE_ORIGIN_KEY` | no (secret) | Its private key (PEM) |
| `LIGHTSAIL_KNOWN_HOSTS` | recommended (variable) | The instance's SSH host key ([Setting up GitHub](#setting-up-github)) |
| `DEPLOY_HOLD` | no (variable) | While set, releases do not deploy ([Rolling back](#rolling-back-and-holding-deploys)) |
| `BACKUP_*` | recommended | Copy the nightly backups to a bucket ([Backups](backups.md#3-give-the-instance-the-settings)) |

## Releases

A merge to `main` is released by one run of the `Release` workflow
([`.github/workflows/release.yml`](../.github/workflows/release.yml)), for one
commit:

1. **CI** ([`ci.yml`](../.github/workflows/ci.yml)), which builds the image and
   uploads it.
2. **Publish**: that image is pushed to ghcr.io as `sha-<commit>` and `latest`
   (not built again).
3. **Deploy** (`deploy.yml`): that image, by digest, with `deploy/lightsail`
   from the same commit.

Last, the workflow asks `https://<your address>/api/readyz` from outside
whether the site answers, reaches its database and runs that commit. If not,
the job fails but **the new version keeps running**: look at DNS, the
instance's firewall, Cloudflare and the certificate first.

**Run workflow** on `Release` does the same for the current `main`; on another
branch it publishes nothing.

A release skips the deploy, with a notice on the run, when:

- the `DEPLOY_HOLD` variable is set;
- the commit does not come after the deployed one, for example when an old run
  is run again;
- nothing in the image (`Dockerfile`, `.dockerignore`, `go.mod`, `go.sum`,
  `Makefile`, `cmd/`, `pkg/`) or in `deploy/lightsail/` changed since the
  deployed commit.

A change to anything else, such as `deploy.yml` or a setting, does not deploy
by itself: run `Deploy (Lightsail)` by hand.

The deployed commit is the newest successful deployment of the `production`
environment with the task `deploy:image`; the workflow records it, also for a
manual deploy. A failed deploy is not counted, so the next release tries its
changes again. With none recorded, a release deploys. If GitHub cannot be asked,
or the recorded commit is not in the repository, the deploy job fails and
deploys nothing: run it again, or deploy by hand. A deploy that you run on the
instance yourself is not recorded.

Deploys run one at a time and never cancel a running one. When several are
waiting, GitHub keeps only the last one that arrived and shows the others as
cancelled, a deploy that you started by hand included: set `DEPLOY_HOLD` before
a rollback, and check that it ran. Every commit that passes CI still gets its
`sha-` image, also when its deploy was cancelled. The last to arrive is not always
the newest commit: when CI finishes out of order, the newest merge can be left
undeployed. If its run shows a cancelled job, run `Release` on `main`.

### Rolling back, and holding deploys

Without a hold, the next merge deploys the newest commit again, with the bad
change in it. In this order:

1. Set the repository variable `DEPLOY_HOLD` to any value (**Settings →
   Secrets and variables → Actions → Variables**). Merges still publish. A
   release that has already started may not see the variable, so wait for any
   running one (Actions tab) to finish, or cancel it.
2. If the newer version migrated the database, restore the dump first
   ([Restoring a dump by hand](#restoring-a-dump-by-hand)).
3. Run `Deploy (Lightsail)` on `main` with the `sha-<commit>` tag to go back
   to. A manual deploy works during a hold, and uses the current
   `deploy/lightsail` of `main`, not the old one.
4. Revert the bad change on `main`.
5. Delete `DEPLOY_HOLD`, then run `Release` to deploy what was merged
   meanwhile.

### Setting up GitHub

Once, in the repository's **Settings**:

1. **Environments → New environment**, named `production`. Under *Deployment
   branches and tags*, choose *Selected branches* and allow only `main`. This is
   what stops a workflow on another branch from using the secrets.
2. Add `LIGHTSAIL_SSH_KEY_PAIR`, `CLOUDFLARE_ORIGIN_CERT` and
   `CLOUDFLARE_ORIGIN_KEY` to that environment. Run `Deploy (Lightsail)` once,
   then delete the repository secrets of the same names (**Secrets and
   variables → Actions**) and check that a deploy still works.
3. Add the variable `LIGHTSAIL_KNOWN_HOSTS`, the instance's SSH host key, so
   that the workflow refuses to talk to anything else. Get it from the
   Lightsail console (**Connect using SSH**), not over the network, and put the
   instance's address, exactly as in `LIGHTSAIL_IP_ADDR`, in front:

   ```sh
   echo "<public IP> $(cut -d' ' -f1,2 /etc/ssh/ssh_host_ed25519_key.pub)"
   ```

   Until it is set, each deploy trusts whatever key answers and warns about it.
   Set it again if the instance is replaced.

## Backups and rollback

The server migrates the database when it starts, and an older build refuses
to open a database that a newer one has migrated. So on every deploy the
script stops the app and dumps the database before it starts the new image.
If the dump fails, nothing is deployed and the previous image starts again.

Dumps are kept in `~/expensetrackr/backups/` on the instance, readable only by
the deploy user, as `expense-<UTC time>-v<schema version>-<image tag>.dump`.
A successful deploy keeps the newest five, and those of the last seven days up to 40 in all.
They are on the same disk as the database, so they do not protect against
losing the instance: see [Backups and restore](backups.md) for the nightly
dumps and the copy off the instance.

The tag in the name is that of the image that was running when the dump was
made: the one to deploy with it. Dumps made by older versions of the script have
none.

When the new container does not become healthy, or the script is stopped
before that, it starts the last healthy image again and fails. That image is
kept on the instance under the local tag `expensetrackr:last-good`, which moves
when a new app container is healthy, even if Caddy or the HTTPS check fails
afterwards: the new app then keeps running.

After a successful deploy only that image and the healthy one before it
(`expensetrackr:previous`) are kept; older app images are removed from the
instance. They can still be pulled again by their `sha-` tag.

- If the new image did not migrate the database, the database is left alone.
- If it did, the dump is restored first. The migrated database, with anything
  written to it in the meantime, is kept under the name
  `expense_failed_<time>`. Drop it when you no longer need it:

  ```sh
  sudo docker exec expensetrackr-db dropdb -U expense expense_failed_<time>
  ```

### If Caddy is misconfigured

A change to the Caddyfile, the site address, the origin certificate or the
Caddy version is checked with `caddy validate` before the app is stopped. If
it is not valid, the deploy fails and nothing is changed. CI runs the same
check on the Caddyfile (`make caddy-check`).

Once the new app is healthy, the deploy fails if Caddy cannot start or the final
HTTPS check of `/api/healthz` fails. **The new app keeps running** in either
case. If the deploy replaced Caddy, the script tries to restore the last working
Caddy configuration when one is available.

Each configuration is kept in `~/expensetrackr/caddy/<hash>/`, including the
origin certificate's private key, readable only by the deploy user.
`caddy/last-good` links to the last working one. Old directories are not
removed; you can delete those that `last-good` does not link to.

### Logs

The workflow log is public, so a failed deploy does not print container logs:
they hold visitor addresses and request URLs, and database errors can quote
data. The script saves them, and the errors of a failed dump or restore, to
`~/expensetrackr/logs/failed-<UTC time>-<id>-<name>.log` on the instance,
readable only by the deploy user (the last thirty are kept), and prints the path.
Of the server's own startup error it shows only the kind, the migration number
and the Postgres error code (`SQLSTATE`); the message is in the file.

```sh
cd ~/expensetrackr
ls -t logs/failed-*.log
sudo docker logs --tail 100 expensetrackr-app   # or -db, -caddy
```

Docker keeps at most three files of 10 MB for each container. The limit is set
when a container is created: the app gets it on every deploy, the database
(see below) and Caddy are replaced once for it.

### Postgres versions

The script creates the database container again, on the same data, when
`PG_IMAGE` in `deploy.sh` or the log limit differs from what the container was
created with. It does so after the app is stopped and the dump is made. The old
container is set aside as `expensetrackr-db-previous` until the new one answers
with the same schema version; if it does not, or the deploy is interrupted, the
old one is started again. If the script is killed or the instance restarts in
between, run the workflow again: it starts by putting the old container back.
After a replacement that worked, the old container is renamed to
`expensetrackr-db-replaced` and removed; if one is left over, the next deploy
removes it.

A container created before the log limit existed is therefore replaced once, by
the first deploy that has this script.

Keep the same kind of image (`-alpine`): another C library can sort text
differently, which damages indexes.

**A new major version is refused** before anything is changed: it cannot read
the old data. It needs a planned dump and restore into an empty data volume,
with the app stopped, and the same change to `compose.yaml` (and local
databases) and CI. There is no automated procedure for it.

### If a deploy is interrupted

The deploy runs in the background on the instance and the workflow only
follows its log. If the connection drops or the job is cancelled, the job
fails or stops, but **the deploy still finishes**. To see how it ended, read
the newest log on the instance (the last ten are kept):

```sh
cd ~/expensetrackr
tail "$(ls -t logs/deploy-*.log | head -n 1)"
```

Running the workflow again is safe: a second deploy waits up to 15 minutes for
the first one.

If the instance itself restarts during a deploy, nothing starts the app again.
Run the workflow again. If that fails too, it goes back to the last healthy
image. Without that image (a first install, or an app container that was
already gone before the first deploy that sets the tag) there is nothing to go
back to: run the workflow with a `sha-` tag that you know works.

### Restoring a dump by hand

For example to go back to an older image after a successful deploy that
migrated the database. Everything written since the dump is left behind in
`expense_old`.

```sh
cd ~/expensetrackr
sudo docker stop expensetrackr-app
sudo docker exec expensetrackr-db createdb -U expense expense_new
sudo docker exec -i expensetrackr-db pg_restore -U expense -d expense_new --exit-on-error < backups/<file>.dump
sudo docker exec expensetrackr-db psql -U expense -d postgres \
  -v ON_ERROR_STOP=1 --single-transaction \
  -c "ALTER DATABASE expense RENAME TO expense_old" \
  -c "ALTER DATABASE expense_new RENAME TO expense"
```

Then run the deploy workflow with the tag of the image that matches the dump
(the `sha-` part at the end of its name).

## Behind the Cloudflare proxy

To serve the domain through Cloudflare (DNS record with the orange cloud,
"Proxied"):

1. **DNS**: in Cloudflare, add an `A` record for the domain pointing at the
   instance's public IP, Proxy status **Proxied**. Set `LIGHTSAIL_DOMAIN` to
   that name.
2. **Origin certificate** (recommended): in Cloudflare, SSL/TLS → Origin
   Server → Create Certificate (RSA or ECDSA, hostnames covering the domain).
   Store the certificate as the `CLOUDFLARE_ORIGIN_CERT` secret and the
   private key as `CLOUDFLARE_ORIGIN_KEY`. Caddy then serves it instead of
   asking Let's Encrypt.
3. **SSL/TLS mode**: set SSL/TLS → Overview to **Full (strict)**. Never
   **Flexible**: Cloudflare would talk plain HTTP to the instance, Caddy
   redirects HTTP to HTTPS, and browsers loop.
4. Set the repository variable `LIGHTSAIL_CLOUDFLARE` to `true` and run the
   deploy workflow with the current `sha-` tag.

With `LIGHTSAIL_CLOUDFLARE=true` the script fetches Cloudflare's IP ranges
(<https://www.cloudflare.com/ips/>, with a built-in copy as fallback) on each
deploy and configures Caddy to:

- take the visitor's address from `CF-Connecting-IP`, but only on
  connections from those ranges (so nobody can fake it), and pass it to the
  app as `X-Real-IP`;
- drop connections to the site that do not come from Cloudflare (or from the
  instance itself, for the deploy's smoke test), so the WAF and rate limits
  in front of it cannot be bypassed by connecting to the IP directly.

Caddy is recreated when the ranges change, so a later deploy picks up new
Cloudflare ranges.

### Without an origin certificate

Caddy falls back to Let's Encrypt. Its HTTP-01 challenge reaches Caddy
through Cloudflare, but the very first certificate cannot be obtained while
Cloudflare is in **Full (strict)** mode and redirects HTTP to HTTPS (there is
no valid origin certificate yet). Either use an origin certificate, or for
the first deploy use **Full** mode (or turn off "Always Use HTTPS"), then
switch to **Full (strict)** once the deploy reports healthy.

### Firewall

The Caddy check above is the second line. For the first, restrict ports 80
and 443 in the Lightsail firewall (Networking → IPv4/IPv6 Firewall) to
Cloudflare's ranges; keep SSH (22) open for the workflow.

## Without Cloudflare

Leave `LIGHTSAIL_CLOUDFLARE` unset. A domain gets a Let's Encrypt
certificate (ports 80 and 443 open, DNS pointing at the instance); a bare IP
gets one from Caddy's internal CA (browsers warn).

## Public uptime alerts

Set `LIGHTSAIL_DOMAIN` to the public hostname as a repository variable or
repository secret. The **Public readiness** workflow runs outside Lightsail
without access to the production environment. GitHub schedules it every 15
minutes on main. Runs can be delayed, and GitHub disables schedules after
60 days without repository activity in public repositories.

Three failed attempts to get HTTP 200 and JSON status `ok` from
`/api/readyz`, or a public certificate with 14 days or less remaining,
open a GitHub issue. A Cloudflare challenge also fails the check. The
certificate check sees the proxy certificate when Cloudflare is enabled.

Subscribe to issues under **Watch → Custom → Issues** and enable email or
mobile notifications. In **Actions → Public readiness → Run workflow** on
main, select the test alert and verify the notification arrives. Run again
without the test option to check the site. After recovery, close the incident
issue to rearm notifications. Repeated failures leave the same issue open.
