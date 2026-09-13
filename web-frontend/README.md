# Web frontend

This directory is the independently deployable static admin SPA. It does not run Express, EJS, MQTT, or a database. The Go service in `../web-backend` owns those responsibilities.

## Run locally

```powershell
npm ci
npm test
npm run typecheck
npm run build
npm run dev
npm run preview
```

During `npm run dev`, requests under `/api` and the authenticated WebSocket are proxied to `http://127.0.0.1:8081` by default. Set `VITE_DEV_BACKEND_ORIGIN` to override that local Go address. For a separately deployed static artifact, set the public HTTPS `VITE_API_BASE_URL` and `VITE_WS_BASE_URL` values shown in `.env.example`; a reverse-proxy deployment may use the relative `/gateway` API base path so browser requests stay same-origin and do not expose the Go `/api` prefix. `npm run preview` does not proxy to a backend.

Admin browser sign-in and sign-out use native form submissions and the Go
backend's Secure, HttpOnly session cookie, matching the legacy admin flow.
JSON login responses and bearer JWTs remain available for non-browser API
clients, but the SPA does not persist its session token in browser storage.

The Dockerfile accepts the same public origins as build arguments. When the
static image is deployed on a different server from the Go API, pass both
arguments at image build time:

```powershell
docker build `
  --build-arg VITE_API_BASE_URL=https://api.example.com `
  --build-arg VITE_WS_BASE_URL=wss://api.example.com `
  -t frame-admin-web-frontend .
```

These values are public origins only; never pass backend secrets as build
arguments.

Only public origins belong in `VITE_*` variables. Never put JWT signing keys, MQTT credentials, storage credentials, or payment secrets in this package.

The current build includes username-only session bootstrap, the backend-owned dealer overview at `/` and `/dealer` with Day/Week/Month and currency controls, confirmed income/refunds/net receipts, online/offline/blocked/unknown device totals, trend bars and location comparisons, operator-scoped station status and commands, device list/detail pages with MQTT credential retrieval, device print settings, device realtime events and command acknowledgements, plus gallery, paginated order/detail views, role-aware member directory, operator settings and price plans, payment-channel configuration, legacy-aligned settlement bills with evidence sync, review/freeze, receipt verification, reconciliation cases and CSV export, operations alerts/work orders with delayed recovery, escalation/reminder notifications, ticket history, notes, constrained attachments and authenticated attachment download, service-center warranties/replenishment requests with custody-bound revisions, device/request ticket associations and a legacy-aligned help page, photo-delivery collections with one-time customer claim issuance and legacy-aligned retention policy, hold/release, cleanup tombstones and retry, the legacy-aligned supplies workspace for device/simulation observations, stock, model capacity, revisions, and history, the device lifecycle workspace for delivery, activation, disable/resume, relocation, ownership snapshots, and immutable events, and the versioned configuration workspace for source selection, revisioned drafts, impact preview, immutable versions, bindings, deployment evidence, and retry. The overview does not expose a frontend simulation selector; the Go service selects the tenant's active source and scopes the data. The events center reads the same scoped MQTT evidence stream. Existing EJS pages remain in the legacy Node application as the migration source and rollback path until production provider, hardware, native-platform and full browser acceptance gates are closed.
