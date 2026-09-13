# EU web deployment

This directory is the Git-managed deployment path for the web frontend and Go
backend on the EU host. It creates one HTTPS edge on ports 80/443:

| Public origin | Container target |
| --- | --- |
| `https://admin.dev.my-photo.xyz` | static `web-frontend` SPA and its same-origin `/gateway/v1` API + WebSocket proxy |
| `https://api.dev.my-photo.xyz` | Go `web-backend` API and `/api/v1/ws` |

The miniapp remains a separate native package and is not part of this Compose
stack. It may use the HTTPS API origin only after its own platform-domain
configuration is ready.

The SPA is deliberately built to call the same-origin admin `/gateway/v1` path.
This keeps embedded browsers that block an `api` subdomain or `/api` path from
preventing login, while retaining `api.dev.my-photo.xyz` as the separately
addressable public API for miniapp and non-browser integrations.

## One-time host setup

1. Clone the repository on the EU server with its deploy key and keep the
   checkout managed by Git. Do not copy source files into the deployment path.
2. Copy `deploy/eu/.env.example` to `deploy/eu/.env` on that server. Generate
   unique values for `JWT_SECRET` and `FRAME_BOOTSTRAP_ADMIN_PASSWORD`, set a
   monitored `ACME_EMAIL`, and restrict the file to the deployment user.
3. Set the MQTT and Flowie variables only from the intended existing MQTT
   deployment. The stack intentionally does not create a broker or invent a
   payment/MQTT identity.
4. Confirm both DNS names already resolve to this host and that ports 80 and
   443 are unused.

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

Bring up the HTTP-only ACME listener, request one certificate with both DNS
names as SANs, then replace it with the HTTPS edge. `certbot` writes only to
the named Docker volume; private keys never enter Git.

```sh
cd /root/dev/incoming/photo-booth-admin

docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile bootstrap up -d edge-bootstrap

docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile renew run --rm --entrypoint certbot certbot certonly --webroot \
  -w /var/www/certbot --email "$(sed -n 's/^ACME_EMAIL=//p' deploy/eu/.env)" \
  --agree-tos --no-eff-email --cert-name admin.dev.my-photo.xyz \
  -d admin.dev.my-photo.xyz -d api.dev.my-photo.xyz

docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile bootstrap down
docker compose --env-file deploy/eu/.env -f deploy/eu/docker-compose.yml \
  --profile edge --profile renew up -d --build
```

The final command starts the frontend, backend, HTTPS edge, and the renewal
loop. The backend starts only after the persistent data volume has been given
ownership appropriate for the non-root Go image.

## Verify and update

```sh
curl --fail --location https://admin.dev.my-photo.xyz/edge-health
curl --fail --location https://api.dev.my-photo.xyz/health
curl --fail --location https://api.dev.my-photo.xyz/edge-health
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
backend simulation readiness. It is expected to remain non-200 until its real
production dependencies are configured. Do not publish the temporary tunnel
ports used during development.

The smoke command checks `/health`, `/ready`, `/metrics` and the frontend SPA
mount. `--check-gateway` additionally calls the admin edge's same-origin
`/gateway/v1/auth/me` path and requires the Go unauthenticated JSON contract;
this catches a static-host or Nginx rewrite that serves the SPA while silently
breaking API proxying. It accepts `503 not_ready` while dependencies are being
staged; add `--require-ready` for the final cutover gate. It never prints
response bodies or credential-like values. The TLS edge sends HSTS on both
public HTTPS server blocks; certificate and DNS acceptance remain deployment
steps.

The edge resolves Compose service names through Docker DNS on each proxied
request. This keeps the API reachable when a `--build` update recreates the
frontend or Go backend container with a different internal IP address.
