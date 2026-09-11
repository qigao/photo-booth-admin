# Independent deployment boundaries

The admin product is split into three deployment units:

| Unit | Directory | Artifact | Owns | Must not contain |
| --- | --- | --- | --- | --- |
| Miniapp | `miniapp/` | WeChat/Alipay native packages | customer UI, platform login, public API origin | backend credentials, database, MQTT management |
| Web frontend | `web-frontend/` | static Vite `dist/` | admin SPA, API client, realtime event reducer | Go/Node runtime, secrets, database |
| Web backend | `web-backend/` | Go server/container | HTTP JSON API, auth, persistence, storage, payments, MQTT and realtime WS | EJS/templates, SPA build output, browser secrets |

The old root Node/EJS application is a migration source and rollback path. It is not a fourth production deployment target. It remains until the Go API and SPA pass parity and end-to-end cutover checks.

## Server contracts

- Web frontend is deployed to a static host/CDN. `VITE_API_BASE_URL` and `VITE_WS_BASE_URL` are public origins only.
- Web backend is deployed separately and receives database, storage, payment, Flowie, JWT/OIDC, and MQTT secrets through server-side environment/secret injection.
- Miniapp builds are separate from both servers. The package embeds only the HTTPS API origin selected for that build.
- CORS and WebSocket origin allowlists are configured in the Go backend for the exact frontend and miniapp origins. Wildcard origins are not acceptable when credentials are enabled.
- Media URLs may be served by the backend or object storage, but the API returns them as short-lived, scoped URLs; the frontend never constructs storage credentials.

## Local development

Run the Go backend with disposable data and point the frontend at its HTTP origin. The existing Node app may still be used for legacy UI acceptance, but it must not be treated as the SPA backend contract.

```text
web-frontend dev server  --->  web-backend HTTP /api
                         --->  web-backend WebSocket /api/ws
web-backend              --->  MQTT broker, database, object storage
miniapp native runtime   --->  web-backend HTTP /api/customer (until versioned API migration)
```

The `/api` paths in the copied Go baseline are retained during the first slice. They will be exposed under `/api/v1` only after route and client contract tests are updated together; a compatibility alias must remain during rollout.
