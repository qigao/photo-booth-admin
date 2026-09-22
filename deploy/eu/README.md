# EU web deployment

This directory is the single Git-managed Compose deployment for the EU host.
It owns PostgreSQL, Flowie, the Go backend, web frontend, protected miniapp
artifacts, and one TLS edge on ports 80/443/8883:

| Public origin | Container target |
| --- | --- |
| `https://admin.dev.my-photo.xyz` | static `web-frontend` SPA, same-origin `/gateway/v1` API + WebSocket proxy, and protected `/mini-artifacts/` downloads |
| `https://api.dev.my-photo.xyz` | Go `web-backend` API and `/api/v1/ws` |
| `mqtts://mqtt.dev.my-photo.xyz:8883` | Native MQTT TLS, proxied to Flowie's loopback TCP listener |

PostgreSQL, Flowie, the backend, frontend and mini artifacts bind only host
loopback ports. The edge is the only public listener. Nginx stream terminates
device MQTT TLS on 8883 and forwards to `127.0.0.1:${FLOWIE_MQTT_PORT}`; the
Go backend continues to use Flowie's private listener. The mini container builds
both native targets and serves them at `127.0.0.1:4174`; the edge makes those
files remotely retrievable only through an authenticated administrator session.
It does not run or publish either native platform application.

The SPA is deliberately built to call the same-origin admin `/gateway/v1` path.
This keeps embedded browsers that block an `api` subdomain or `/api` path from
preventing login, while retaining `api.dev.my-photo.xyz` as the separately
addressable public API for miniapp and non-browser integrations.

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
   Configure `STORAGE_DRIVER=s3` and the `S3_*` values for the RustFS data
   account. The super-admin RustFS settings flow checks `S3_BUCKET` and creates
   it if absent when account sync is enabled and saved; this can happen after
   the backend starts, but `/ready` remains unavailable until the bucket exists.
   The data account also needs permission to create `ord-*` buckets and
   read/write/delete their objects for Trident uploads. Do not reuse the
   RustFS IAM manager credential for the data account.
4. Confirm all three DNS names already resolve to this host and that ports 80,
   443 and 8883 are unused. Do not expose Flowie's plain TCP port.

```sh
cd /root/dev/incoming/photo-booth-admin
cp deploy/eu/.env.example deploy/eu/.env
chmod 600 deploy/eu/.env
node deploy/eu/validate-config.mjs --config-file deploy/eu/.env
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml config
```

The configuration check is read-only and never prints secret values. It
rejects placeholder values, duplicate keys, unsafe domains, weak secrets and
Flowie URLs that contain credentials or fragments. It accepts an omitted
`FRAME_BOOTSTRAP_ADMIN_PASSWORD` after the first administrator has been
created; all persistent runtime credentials remain server-side.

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
The backend waits for healthy Flowie and for
its persistent data volume to have non-root ownership.

## Retrieve native miniapp artifacts

The container health endpoint and both output trees remain available locally:

```sh
curl --fail http://127.0.0.1:4174/health
docker cp frame-admin-eu-mini-1:/usr/share/nginx/html/weapp ./weapp
docker cp frame-admin-eu-mini-1:/usr/share/nginx/html/alipay ./alipay
```

Import those directories into the corresponding platform developer tools.

For remote retrieval, first sign in to `https://<ADMIN_DOMAIN>/` as an
administrator, then open:

- `https://<ADMIN_DOMAIN>/mini-artifacts/weapp/`
- `https://<ADMIN_DOMAIN>/mini-artifacts/alipay/`

现场运维小程序使用同一套受保护的边缘路径：

- `https://<ADMIN_DOMAIN>/field-artifacts/weapp/`
- `https://<ADMIN_DOMAIN>/field-artifacts/alipay/`

现场小程序 API 请求仍发送到 `https://<API_DOMAIN>/api/v1/tenant/field/*`，登录
使用现有账号体系；`printer_store` 账号只获得租户范围内的现场接口权限。

The edge validates the current admin cookie with the Go backend on every
request. Anonymous users and non-administrator accounts receive an HTTP 401 or
403 response. The loopback port `4174` is never exposed directly.

## Clean Flowie reset

A clean reset is destructive and is not part of routine updates. Stop the old
Flowie/PostgreSQL containers first, resolve each path to its absolute value, and
limit deletion to `${FLOWIE_DATA_DIR}/postgres` and
`${FLOWIE_DATA_DIR}/flowie/state`. Preserve `flowie/config`, `flowie/certs`, and
`flowie/plugins`; preserve the Frame Admin backend volume and unrelated Docker
projects. Start the unified stack immediately afterward so PostgreSQL and
Flowie initialize under one Compose owner.

## Verify and update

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

`/health` proves the Go process is alive. `/ready` also requires database,
storage, MQTT, and Flowie-management readiness, and reports payment
configuration independently as `configured`, `unconfigured`, or
`unavailable`; an unconfigured payment channel is visible but does not block
backend simulation readiness. Require HTTP 200 from `/ready` for cutover.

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
