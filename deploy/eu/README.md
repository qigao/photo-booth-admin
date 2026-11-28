# EU web deployment

This directory is the single Git-managed Compose deployment for the EU host.
It owns PostgreSQL, Flowie, the Go backend, web frontend, local miniapp
artifacts, and one TLS edge on ports 80/443/8883:

| Public origin | Container target |
| --- | --- |
| `https://admin.dev.my-photo.xyz` | static `web-frontend` SPA, same-origin `/gateway/v1` API proxy |
| `https://api.dev.my-photo.xyz` | Go `web-backend` API and BSI HTTPS |
| `mqtts://mqtt.dev.my-photo.xyz:8883` | Native MQTT TLS, proxied to Flowie's loopback TCP listener |

PostgreSQL, Flowie, the backend, frontend and mini artifacts bind only host
loopback ports. The edge is the only public listener. Nginx stream terminates
device MQTT TLS on 8883 and forwards to `127.0.0.1:${FLOWIE_MQTT_PORT}`; the
Go backend connects to PostgreSQL and S3. Portal manages Flowie releases. Local
mini containers can build historical artifacts for retrieval on the host.

The SPA is deliberately built to call the same-origin admin `/gateway/v1` path.
This keeps embedded browsers that block an `api` subdomain or `/api` path from
preventing login, while retaining `api.dev.my-photo.xyz` as the separately
addressable public HTTPS API for BSI and other business clients.

## One-time host setup

1. Clone the repository on the EU server with its deploy key and keep the
   checkout managed by Git. Do not copy source files into the deployment path.
2. Copy `deploy/eu/.env.example` to `deploy/eu/.env` on that server. Generate
   unique values for `JWT_SECRET`, `POSTGRES_PASSWORD`, and the initial admin;
   set a monitored `ACME_EMAIL`; then restrict the file to the deployment user.
3. Set `FLOWIE_SERVER_IMAGE` to an immutable deployed image, set
   `FLOWIE_DATA_DIR` to the prepared absolute data directory, and populate the
   Flowie/MQTT identities from the intended environment. Set
   `PICIMPACT_DOMAIN` to the business domain provisioned in Flowie. Do not
   invent or reuse credentials from another application.
   Provision a separate `frame_admin` PostgreSQL database and login, and set
   `DATABASE_URL` with that login, `sslmode=verify-full` and the mounted CA.
   Configure `STORAGE_DRIVER=s3` and the `S3_*` variables for the business
   storage account. Set `S3_REGION` to the existing signing region used by
   the target S3 endpoint. Configure the Admin BSI credentials and scope
   when Portal event delivery is required. [Admin BSI reference](../../web-backend/README.md#bsi-provider-for-iotportal)
4. Confirm all three DNS names already resolve to this host and that ports 80,
   443 and 8883 are unused. Do not expose Flowie's plain TCP port.

```sh
cd /root/dev/incoming/photo-booth-admin
cp deploy/eu/.env.example deploy/eu/.env
chmod 600 deploy/eu/.env
node deploy/eu/validate-config.mjs --config-file deploy/eu/.env
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml config --quiet
```

The configuration check is read-only and never prints secret values. It
rejects placeholder values, duplicate keys, unsafe domains, weak secrets and
Flowie URLs that contain credentials or fragments. It accepts an omitted
`FRAME_BOOTSTRAP_ADMIN_PASSWORD` after the first administrator has been
created; all persistent runtime credentials remain server-side.

### Service configuration and checks

The platform administrator's **服务检查** page shows saved database, S3 and
RustFS probe results with the last successful check. The S3 probe uses the
application's data account. The optional RustFS IAM probe uses the configured
management account. Portal owns gateway and device readiness independently.

## Provision the application database

Start the PostgreSQL service with its existing TLS directory mounted.
Open `psql` as the cluster bootstrap administrator, for example
`docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml exec postgres psql -U flowie_control -d postgres`.
Create the Admin login and database once. `\password` prompts without putting
the password in shell or SQL history.

```sql
CREATE ROLE frame_admin LOGIN;
\password frame_admin
CREATE DATABASE frame_admin OWNER frame_admin;
REVOKE CONNECT ON DATABASE frame_admin FROM PUBLIC;
```

Set the percent-encoded Admin password in the protected `DATABASE_URL` entry
in `deploy/eu/.env`. The TLS hostname must match the database certificate.
Keep credentials for `flowie_control` in the existing Flowie settings.

## Migrate an existing Go SQLite deployment

1. Rehearse against consistent copies of both SQLite files and a fresh,
   dedicated PostgreSQL database. Before the actual migration, stop the old
   backend and create new consistent backups of `picimpact.db` and
   `picimpact_config.db` using the SQLite backup API. Keep archives available
   to the old image and restrict access to the backups. Preserve the prior
   deployment configuration and image.
2. If the old `system_configs` has a nonempty `FLOWIE_DEVICE_ACL_TEMPLATE`,
   export its value verbatim to the protected template file, set
   `FLOWIE_DEVICE_ACL_TEMPLATE_FILE`, and pass `-acl-file <path>` to the
   importer. Move active infrastructure values to the server environment
   before importing. Business configuration remains in `system_configs`.
3. Run the importer with `DATABASE_URL` supplied via protected environment
   injection. From the host, use the host path of the PostgreSQL CA in the
   URL. The backend container uses `/run/secrets/postgres-ca.pem`.

```sh
cd web-backend
go run ./cmd/migrate-sqlite -main /secure/copy/picimpact.db -config /secure/copy/picimpact_config.db
go run ./cmd/migrate-sqlite -main /secure/copy/picimpact.db -config /secure/copy/picimpact_config.db -apply
```

The first command validates the import in a transaction and rolls it back.
The second commits only if the destination is empty, all rows are accepted,
row counts agree, and foreign keys validate. The importer omits former
infrastructure settings and the ACL template. Their originals are retained in
the SQLite backup. Deprecated columns removed by application migrations
are also omitted.

4. Remove `CONFIG_DATABASE_URL` from the EU environment. Apply the new
   backend and frontend after validating the Compose configuration. Verify
   `/health`, the PostgreSQL result on **服务检查**, operator login, device
   history and representative order and photo records. Confirm PostgreSQL
   backup and restore before retiring the old runtime.
5. For rollback, stop writes and preserve the PostgreSQL state first.
   Restore the previous deployment configuration and SQLite backups with
   the matching old image. Reconcile changes committed to PostgreSQL after
   switching before resuming writes on the old backend.

## Obtain the first certificate

Bring up the HTTP-only ACME listener, request one certificate with all three DNS
names as SANs, then replace it with the TLS edge. `certbot` writes only to
the named Docker volume; private keys never enter Git.

```sh
cd /root/dev/incoming/photo-booth-admin

docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile bootstrap up -d edge-bootstrap

docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile renew run --rm --entrypoint certbot certbot certonly --webroot \
  -w /var/www/certbot --email "$(sed -n 's/^ACME_EMAIL=//p' deploy/eu/.env)" \
  --agree-tos --no-eff-email --cert-name admin.dev.my-photo.xyz \
  -d admin.dev.my-photo.xyz -d api.dev.my-photo.xyz -d mqtt.dev.my-photo.xyz

docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile bootstrap down
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile edge --profile renew up -d --build
```

The final command starts PostgreSQL, Flowie, backend, frontend, customer mini
artifacts, field operations mini artifacts, HTTPS edge, and the renewal loop.
The backend waits for healthy PostgreSQL and for its persistent data volume to have non-root ownership.

## Retrieve native miniapp artifacts

The container health endpoint and both output trees remain available locally:

```sh
curl --fail http://127.0.0.1:4174/health
docker cp frame-admin-eu-mini-1:/usr/share/nginx/html/weapp ./weapp
docker cp frame-admin-eu-mini-1:/usr/share/nginx/html/alipay ./alipay
```

Import those directories into the corresponding platform developer tools.

The public edge returns HTTP 404 from legacy customer and field artifact paths.

## Clean Flowie reset

A clean reset is destructive and is not part of routine updates. Stop the old
Flowie/PostgreSQL containers first, resolve each path to its absolute value, and
limit deletion to `${FLOWIE_DATA_DIR}/postgres` and
`${FLOWIE_DATA_DIR}/flowie/state`. Preserve `flowie/config`, `flowie/certs`, and
`flowie/plugins`; preserve the Frame Admin backend volume and unrelated Docker
projects. Start the unified stack immediately afterward so PostgreSQL and
Flowie initialize under one Compose owner.

## Verify and update

### Source-based backend updates

The backend MQTT/payment fixes are now part of the Git source tree. Build the
regular `web-backend/Dockerfile` from that revision rather than copying a local
binary into the old hotfix image. Keep each image immutable, for example
`frame-admin-backend:git-<12-character-commit>` with an
`org.opencontainers.image.revision` label containing the full commit ID.

For the 2026-10-15 source deployment, release evidence and rollback configuration
are kept under `/root/retro-backend-release-20261015/`. Use the existing base
Compose file and that directory's `backend-release.compose.yml` together:

```sh
cd /root/dev/incoming/photo-booth-admin
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  -f /root/retro-backend-release-20261015/backend-release.compose.yml \
  up -d --no-deps backend
curl --fail http://127.0.0.1:8081/health
curl --fail http://127.0.0.1:8081/ready
```

The override selects only the backend image, leaving frontend, miniapps, broker,
database, credentials and persistent volumes unchanged. The base Compose now
owns backend log rotation. Roll back with the same command and
`backend-rollback.compose.yml` in place of `backend-release.compose.yml`; do not
restore a database backup over new orders. Preserve host-local Nginx and Compose
changes when advancing the Git checkout. The older hotfix image below is retained
for rollback and is historical evidence, not proof of a new client acceptance run.

### MQTT recovery and bounded logs, 2026-10-15

The earlier backend image was
`frame-admin-backend:retro-mqtt-20261015-9d6c24870efe`, deployed using
`/root/retro-mqtt-recovery-20261015T024223Z/backend-hotfix.compose.yml` together
with the existing base Compose file and `.env`. This supersedes the payment-only
override below and includes its payment failure fixes. The release directory
retains the binary/source hashes (including added source files), deployment
identity, recovery evidence, and a `backend-rollback.compose.yml` selecting the
previous payment image. Recreate only `backend` with the same base Compose file
and the selected override; preserve the database and outbox.

Backend logs use Docker `json-file`, `max-size: 20m`, `max-file: 5` (approximately
100 MB per container). Application SQL logging retains errors and queries slower
than one second at Warn, suppresses routine SQL, and does not interpolate bound
parameter values. All backend Go packages passed `go test ./...`.

Three live tests disconnected only the backend's TCP socket to port 18883.
The same backend PID recovered both required subscriptions each time; readiness
reported `disconnected`, then `subscribing`, then HTTP 200 after approximately
3.4, 3.2, and 3.7 seconds. Neither backend nor broker was restarted during these
tests. Local tests additionally cover real Paho heartbeat timeout, SUBACK 0x80,
SUBACK/UNSUBACK deadlines, temporary server failure, permanent authentication
failure, and cancellation while closing.

The subsequent Retro run (`sess-1a13d748618-b471-1d0b`) generated seven photos
and sent two hand-sourced gallery navigation operations, but did not submit an
order. The operator reported unusable gestures and repeated character selection.
The new release's complete Retro payment acceptance is therefore **not passed**;
the prior successful payment below is historical evidence, not this release's
end-to-end result. Further work must reconcile gesture delivery and UI/workflow
state before repeating that acceptance test.

### Retro payment recovery, 2026-10-15

The backend MQTT session was restored and `demo-operator-east` was given one
enabled, non-production `dummy` account (`56e76120-1b24-4c0c-85a7-89b06bf3f737`).
The database backup and configuration audit are retained under
`/root/retro-payment-recovery-20261015T014735Z/`. Disable that account to stop
simulated payments; do not restore the old full database over subsequent orders.

The earlier payment-only backend image was
`frame-admin-backend:retro-payment-20261015-7632892a44d4`. Its release directory
contains the source patch, binary hash, base image identity, and build manifest.
Compose uses the existing Git-managed deployment plus
`/root/retro-payment-recovery-20261015T014735Z/backend-hotfix.compose.yml` to
override only the backend image. The adjacent `backend-rollback.compose.yml`
selects the previous image; use it with the same base Compose file and `.env`,
and recreate only `backend` with `up -d --no-deps --no-build --pull never backend`.
The next regular release must include this source fix and replace the hotfix
override; running the base Compose file alone would select its older image tag.

The live Retro run created order `ord-sess-1a13d4b4a5d-6b3c-bc8e`: five generated
photos, one selected item at CNY 8, `order.ready` applied, dummy payment completed
and applied, then the UI returned to character selection. The payment provider
was `dummy` and the transaction ID starts with `SIMULATED_`. Voice synchronization
was confirmed on the client. A print command was committed and sent through the
normal backend path; physical printing was not verified.

For an existing EU installation, first extend the current certificate to cover
`mqtt.dev.my-photo.xyz` while the current HTTP edge serves ACME challenges:

```sh
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile renew run --rm --entrypoint certbot certbot certonly --webroot \
  -w /var/www/certbot --email "$(sed -n 's/^ACME_EMAIL=//p' deploy/eu/.env)" \
  --agree-tos --no-eff-email --non-interactive --expand \
  --cert-name admin.dev.my-photo.xyz \
  -d admin.dev.my-photo.xyz -d api.dev.my-photo.xyz -d mqtt.dev.my-photo.xyz
```

Then validate the Compose model and recreate only `edge`. A successful TLS
handshake must present a certificate valid for the MQTT hostname, and an
authenticated device must connect and subscribe using its station-scoped ACL.
Opening 8883 expands the public attack surface; Flowie's ACL and credential
checks remain mandatory. Neither Flowie's plain TCP port nor its control API
is published by this change. The certificate expansion is additive; if the
new listener fails, revert the edge configuration commit and recreate `edge`
while leaving the certificate and backend data intact.

```sh
curl --fail --location https://admin.dev.my-photo.xyz/edge-health
curl --fail --location https://api.dev.my-photo.xyz/health
curl --fail --location https://api.dev.my-photo.xyz/edge-health
curl --fail http://127.0.0.1:4174/health
node deploy/eu/smoke.mjs \
  --backend-url https://api.dev.my-photo.xyz \
  --frontend-url https://admin.dev.my-photo.xyz \
  --check-gateway

git pull --ff-only
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile edge --profile renew up -d --build
```

`/health` proves the Go process is alive. `/ready` checks PostgreSQL connectivity
and S3 configuration. Check the BSI descriptor and a published business
delivery separately when enabling intake.

The smoke command checks `/health`, `/ready`, `/metrics` and the frontend SPA
mount. `--check-gateway` additionally calls the admin edge's same-origin
`/gateway/v1/auth/me` path and requires the Go unauthenticated JSON contract;
this catches a static-host or Nginx rewrite that serves the SPA while silently
breaking API proxying. It accepts `503 not_ready` while dependencies are being
staged; add `--require-ready` for the final cutover gate. It never prints
response bodies or credential-like values. The TLS edge sends HSTS on both
public HTTPS server blocks; certificate and DNS acceptance remain deployment
steps.

Flowie, backend, and edge share host networking but bind private components to
loopback. Frontend and mini publish fixed loopback-only ports, so container
recreation cannot expose them or change the edge upstream addresses.
