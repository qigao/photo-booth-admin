# Independent deployment boundaries

The admin product is split into three deployment units:

| Unit | Directory | Artifact | Owns | Must not contain |
| --- | --- | --- | --- | --- |
| Miniapp | `miniapp/` | WeChat/Alipay native packages | customer UI, platform login, public API origin | backend credentials, database, MQTT management |
| Web frontend | `web-frontend/` | static Vite `dist/` | admin SPA, API client, realtime event reducer | Go/Node runtime, secrets, database |
| Web backend | `web-backend/` | Go server/container | HTTP JSON API, auth, persistence, storage, payments, MQTT and realtime WS | EJS/templates, SPA build output, browser secrets |

The old root Node/EJS application is a migration source and rollback path. It is not a fourth production deployment target. It remains until the Go API and SPA pass parity and end-to-end cutover checks.

## Server contracts

- Web frontend is deployed to a static host/CDN. `VITE_API_BASE_URL` and `VITE_WS_BASE_URL` are public HTTPS base URLs; a host-specific reverse-proxy path is allowed when it is still public and contains no secrets.
- Web backend is deployed separately and receives database, storage, payment, Flowie, JWT/OIDC, and MQTT secrets through server-side environment/secret injection.
- Web backend exposes `/health` for liveness, `/ready` for database/storage/Flowie-management/MQTT readiness plus an independent payment configuration status, and `/metrics` for low-cardinality operational counters. Payment being `unconfigured` is visible but does not block backend simulation readiness. These endpoints never return secret values. Operator-scoped admin APIs use `/api/v1/operator/*`; legacy `/api/v1/tenant/*` names remain compatibility aliases.
- Settlement APIs under `/api/v1/operator/settlements` are owned by Go but preserve the legacy admin workflow: confirmed payment/refund evidence becomes an immutable minor-unit ledger, then bills move through draft → reviewed → payable → paid/simulated_paid/settled_zero with independent receipt verification. MQTT device reports are not treated as money.
- Miniapp builds are separate from both servers. The package embeds only the HTTPS API origin selected for that build; the Go backend now owns customer authentication, album claims, photo delivery, simulated payment, printer-code/print, and explicit account linking. Customer payment remains simulated, while printer/payment state-machine parity and final native acceptance remain cutover gates.
- CORS and WebSocket origin allowlists are configured in the Go backend for the exact frontend and miniapp origins. Wildcard origins are not acceptable when credentials are enabled.
- Media URLs may be served by the backend or object storage, but the API returns them as short-lived, scoped URLs; the frontend never constructs storage credentials.

## Local development

Run the Go backend with disposable data and point the frontend at its HTTP origin. The existing Node app may still be used for legacy UI acceptance, but it must not be treated as the SPA backend contract.

```text
web-frontend dev server  --->  web-backend HTTP /api/v1
                         --->  web-backend WebSocket /api/v1/ws
web-backend              --->  MQTT broker, database, object storage
miniapp native runtime   --->  web-backend HTTP /api/v1/customer (customer contract)
```

The copied Go baseline `/api` paths remain as a rollback alias. The SPA and miniapp now target `/api/v1`; both clients use the Go contract while the legacy Node service and rollback alias remain available until runtime parity evidence is complete.

## Deployment checklist

1. Build `web-frontend` in its own workspace and publish only `dist/`; configure its static host to fall back unknown application paths to `index.html`.
2. Build and run `web-backend` in its own workspace; inject `.env.example` values through the server secret manager, expose `/health` and `/ready` through the backend health routing, and do not mount the frontend artifact.
3. Build `miniapp` independently for each native target; inject only the public HTTPS API origin and configure platform request/image domains separately.
4. During rollout, point new SPA and miniapp clients at `/api/v1`, monitor `/ready`, `/metrics`, MQTT traces and command outbox depth, and retain the legacy Node service plus `/api` alias until customer API parity and end-to-end rollback evidence are complete.

The EU Compose deployment has a read-only server configuration preflight:
`node deploy/eu/validate-config.mjs --config-file deploy/eu/.env`. It rejects
placeholder values, duplicate environment keys, non-canonical domains, weak
secrets and credential-bearing Flowie URLs without echoing secret values. Run
it before `docker compose config` or starting the edge.

After the edge is running, use
`node deploy/eu/smoke.mjs --backend-url <api-origin> --frontend-url
<admin-origin> --check-gateway` to check liveness, readiness, metrics, the SPA
mount and the same-origin unauthenticated API boundary. The default accepts a
staged `503 not_ready`; `--require-ready` makes readiness a hard final-cutover
requirement. The managed TLS edge sends HSTS for both public HTTPS hosts;
certificate issuance, DNS and WSS acceptance still require the deployment host.

## EU development convenience stack

The web units can share one EU host while retaining their deployment boundary:
[`deploy/eu/`](../../deploy/eu/README.md) builds `web-frontend` with public
same-origin `/gateway` API/WebSocket base paths for the admin SPA, runs
`web-backend` with server-only configuration, and routes the two public domains
through a TLS edge. The public API domain remains separately addressable; the
same-origin admin proxy is an embedded-browser compatibility path. It does not
package or deploy `miniapp/`, and it keeps MQTT, Flowie, payment, JWT, and
certificate secrets in the host-only `deploy/eu/.env` and Docker volumes.
