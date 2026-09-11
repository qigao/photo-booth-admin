# Web frontend

This directory is the independently deployable static admin SPA. It does not run Express, EJS, MQTT, or a database. The Go service in `../web-backend` owns those responsibilities.

## Run locally

```powershell
npm ci
$env:VITE_API_BASE_URL = 'http://127.0.0.1:8081'
$env:VITE_WS_BASE_URL = 'ws://127.0.0.1:8081'
npm test
npm run typecheck
npm run build
npm run preview
```

Only public origins belong in `VITE_*` variables. Never put JWT signing keys, MQTT credentials, storage credentials, or payment secrets in this package.

The current build includes username-only session bootstrap, Go analytics overview cards and detailed trends, operator-scoped station status and commands, device list/detail pages with MQTT credential retrieval, device print settings, device realtime events and command acknowledgements, plus gallery, paginated order/detail views, role-aware member directory, operator settings and price plans, payment-channel configuration, settlement views, the first real operations contract (heartbeat-based alerts and work orders), a service-center contract for device/simulation warranties and replenishment requests, and a photo-delivery collection view with one-time customer claim issuance. Existing EJS pages remain in the legacy Node application while feature-by-feature SPA migration proceeds; standalone supplies inventory and full configuration publishing remain explicit migration work. Photo-delivery retention holds/cleanup, operations attachments/notification history/alert timing, and the remaining service-center history/detail polish are still pending.
