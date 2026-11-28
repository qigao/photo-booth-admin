# Web frontend

This directory provides the static Admin SPA. It calls the [Go business API](../web-backend/README.md). IoTPortal owns device management and Flowie integration.

## Run locally

```powershell
npm ci
npm test
npm run typecheck
npm run build
npm run dev
npm run preview
```

During `npm run dev`, requests under `/api` are proxied to `http://127.0.0.1:8081` by default. Set `VITE_DEV_BACKEND_ORIGIN` to override that local Go address. For a separately deployed static artifact, set the public HTTPS `VITE_API_BASE_URL`; a reverse-proxy deployment may use the relative `/gateway` API base path so browser requests stay same-origin and do not expose the Go `/api` prefix. `npm run preview` does not proxy to a backend.

Admin browser sign-in and sign-out use native form submissions and the Go
backend's Secure, HttpOnly session cookie, matching the legacy admin flow.
JSON login responses and bearer JWTs remain available for non-browser API
clients, but the SPA does not persist its session token in browser storage.

The Dockerfile accepts the same public origins as build arguments. When the
static image is deployed on a different server from the Go API, pass the public API origin
arguments at image build time:

```powershell
docker build `
  --build-arg VITE_API_BASE_URL=https://api.example.com `
  -t frame-admin-web-frontend .
```

These values are public origins only; never pass backend secrets as build
arguments.

Only public origins belong in `VITE_*` variables. Never put JWT signing keys, MQTT credentials, storage credentials, or payment secrets in this package.

## Business workspace

- Operating overview and analytics display confirmed revenue, refunds, net receipts and period comparisons. Platform administrators can compare operators and business results attributed to a terminal.
- Operator management covers operator accounts, business scope and status. Member administration, read-only orders and payments, order-scoped photos and settlement retain role checks.
- Device inventory, runtime maps, remote maintenance, package publishing, device pricing dispatch and broker policy have moved out of this application. Old device links show that the feature has been retired. Historical device identifiers remain available for order attribution.
- Platform service checks show database and object storage probe results. The [provider contract](../web-backend/README.md#bsi-provider-for-iotportal) is for server-to-server use.

The root `npm run test:browser` verifies the current business entry points, read-only order details and retired routes against the built frontend.
