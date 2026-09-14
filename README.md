# Frame admin

See [the migration architecture](docs/architecture/independent-deployment.md) for the current deployment contract. [The historical design and delivery roadmap](docs/design.md) describes the legacy foundation and migration background.

A photo-booth admin product with three independently deployable units: the Taro miniapp, a React/Vite web frontend, and a Go web backend based on the PicImpact MQTT implementation. The existing Node/Express/EJS application remains as a migration source while the SPA and Go API reach parity.

## Independent deployment

- `miniapp/` builds native WeChat and Alipay packages. It contains only public API configuration; platform and backend secrets stay server-side.
- `web-frontend/` builds a static `dist/` artifact for its own CDN or web server. It calls the separately deployed backend through `VITE_API_BASE_URL` and `VITE_WS_BASE_URL`.
- `web-backend/` builds the Go HTTP/MQTT service for its own server/container. It owns the database, storage, payments, MQTT credentials, ACLs, outbox and realtime WebSocket.

Deploy these units independently: serve `web-frontend/dist/` from the static web server/CDN, run `web-backend` as the API/MQTT service on its backend server, and publish `miniapp/dist/weapp` or `miniapp/dist/alipay` through the corresponding platform tooling. The SPA uses the versioned `/api/v1` and `/api/v1/ws` contract; the Go service retains `/api` as a rollback alias. Backend secrets never belong in the frontend or miniapp build environment.

See [the independent deployment boundary](docs/architecture/independent-deployment.md) and [the MQTT upgrade contract](docs/architecture/mqtt-upgrade-contract.md). The Go source was copied from `C:\projects\photo-booth\PicImpact\backend` without its local `.env`, databases, uploads, caches or binaries; that reference checkout is not modified.

For the EU development host, [the Compose deployment guide](deploy/eu/README.md) provides one Git-managed project containing PostgreSQL, Flowie, the Go backend, web frontend, private miniapp artifacts, and the HTTPS edge. The miniapp container produces native packages for operator retrieval; platform publication remains a separate release step.

## Run

### New independently deployed products

The preferred admin path is the three-package deployment described above. The web admin uses username-only login; email is not an input requirement.

```powershell
# API/MQTT server
cd web-backend
go test ./...
go run ./cmd/server

# Static web server / CDN build
cd ../web-frontend
npm ci
$env:VITE_API_BASE_URL = 'https://api.example.com'
$env:VITE_WS_BASE_URL = 'wss://api.example.com'
npm run build

# Native customer packages
cd ../miniapp
npm ci
$env:FRAME_MINIAPP_API_ORIGIN = 'https://api.example.com'
npm run build:weapp
npm run build:alipay
```

Deploy `web-backend` to the API/MQTT server, publish only `web-frontend/dist/` to the static web server, and publish the two `miniapp/dist/` targets through their platform tooling. Do not place JWT, MQTT, storage, or payment secrets in either client build.

### Legacy rollback runtime

The following root scripts and notes are retained for legacy Node/EJS rollback acceptance only. They are not the runtime or deployment contract for the new admin products.

Requires Node.js 22.13 or newer. This milestone uses the built-in `node:sqlite` driver, which emits an experimental-feature warning on Node 22/24.

```powershell
npm install
npm run user:create -- --email admin@example.com --workspace "Frame Studio" --role admin
npm start
```

The legacy provisioning command prompts for a hidden password (minimum 12 characters). There are no default credentials. For automation, supply `FRAME_ADMIN_PASSWORD` through the process environment; never pass passwords as command-line arguments. Use `--role viewer` to provision a read-only account. Its email-shaped account identifier is legacy rollback behavior only; the new web frontend provisions and logs in with a username. Re-running the command for an existing email fails without changing its credentials.

Open http://127.0.0.1:3000/login. Startup type-checks and builds the server, client script and component CSS automatically. Use `npm run dev` for TypeScript server watch mode and `npm test` for the integration tests.

When editing templates or the theme, run `npm run watch:css` in a second terminal. When editing the client script, use `npm run watch:client`. Install dev dependencies when building, including for `npm start` / `npm run dev`.

## Legacy TypeScript workflow

- `npm run typecheck` checks server, client and test types with strict mode.
- `npm run build` checks types and compiles all application assets.
- `npm test` runs the HTTP integration test using `tsx`.
- `legacy-node/src/server.ts` is the legacy server entry point; `legacy-node/src/types.ts` defines booking and booth types.
- Legacy server modules compile to `legacy-node/dist/` as Node ESM. `npm start` runs that previously built server after the normal build.
- `legacy-node/src/client/app.ts` compiles to `legacy-node/public/app.js`, a regular deferred browser script using the existing Alpine global.
- Generated legacy JavaScript, source maps and CSS are git-ignored. EJS templates retain their inline Alpine expressions.

The legacy compiled server expects `legacy-node/views/`, `legacy-node/public/`, root `node_modules/` and root `data/` alongside `legacy-node/dist/`. Keep that layout only for the rollback/migration runtime. TypeScript types do not replace runtime validation of submitted form values.

## Legacy UI architecture

- daisyUI supplies buttons, cards, form inputs/selects, tables, status badges, alerts and the native dialog's modal styling.
- `legacy-node/src/styles.css` configures Tailwind source scanning and the shared `frame` daisyUI theme. Change its tokens to customize component colors and radii.
- `legacy-node/public/styles.css` retains the studio layout, typography, responsive rules and decorative artwork.
- The migration source uses Alpine.js for navigation/dialogs and HTMX for server-rendered fragments. The new `web-frontend` SPA does not load either library.

## Features

- Read-only monitoring Overview with Leaflet device status and MQTT traffic, plus a separate dealer operating home with scoped financial and serviceability comparisons.
- MQTT machine orders, reported payment history, confirmed-payment/refund workflows and versioned settlement bills. Simulation remains explicitly separate from channel evidence.
- Independent user creation with initial-password confirmation and mandatory first-login replacement; fixed role templates and paired workspace/location scopes. No invitation onboarding.
- Device registry, credential rotation, delivery/activation, ownership handover, historical custody and quarantine of stale device evidence.
- Operations alerts and repair tickets, consumable stock/load tracking, versioned pricing/configuration and device acknowledgements.
- Private order-photo collections with thumbnails, modal viewing, scoped short-lived delivery claims, retention holds and deletion tombstones.
- Shared navigation and modal management actions throughout the dealer pages. Automated HTTP coverage does not substitute for outstanding browser acceptance.

## Legacy rollback runtime notes

The sections below describe the retained Node/Express/EJS application. The independently deployed Go backend, React frontend and miniapp are documented above and in their package READMEs.

### Legacy data and boundaries

Use [the recovery operator guide](docs/recovery.md) for consistent SQLite bundles, verification and isolated restore rehearsals (`npm run db:recovery -- ...`). Photo objects and deployment secrets require separate recovery procedures.

See [component health checks](docs/health.md) for public liveness/core-readiness probes, platform-only diagnostics and the optional read-only S3 sentinel probe.

The server binds to loopback and stores data in `data/admin.sqlite`. Set `FRAME_DATABASE` to override the path. Schema migrations run transactionally on startup. The database starts with no users or bookings, and no JSON data is imported automatically. Existing `data/bookings.json` is left untouched.

To deliberately import legacy bookings into an existing administrator's workspace:

```powershell
npm run bookings:import -- --file data/bookings.json --actor admin@example.com --confirm-legacy
```

Review the source first: it may contain sample bookings. Import validates every row and commits the batch atomically. Repeating an identical batch is a no-op; conflicting IDs reject the whole batch. The source file is never modified. Legacy amounts remain integer cents in SQLite; the order UI reads MQTT order reports and keeps currencies separate.

Users are independent identities created by authorized administrators. Membership grants pair a role with its workspace/location scope; server writes recheck current grants inside transactions. Duplicate email never attaches an existing account. See [dealer access and account provisioning](docs/dealer-access.md). Session tokens are hashed, expire after eight hours, rotate on login and are revoked on logout. Anonymous login-form sessions expire after 20 minutes. Sign-in rate limits use the directly connected IP; forwarded client IPs are not trusted by default.


## Device management

Open `/locations` to create a store/venue, then `/devices` to register a physical booth. Each device has a UUID, globally unique serial (trimmed and uppercased), model and location. Names and locations can be updated; serial/model identity stays fixed in this milestone. Search by name/serial/model/location or filter by location and credential state.

The detail page separates connectivity, availability and hardware health. These start as not connected/unknown, with no last-seen or firmware/config report. No telemetry is fabricated. The monitoring Overview uses actual registered devices and locations; `/dealer` provides separate operating metrics with explicit sources and denominators.

Administrators can issue a random device credential displayed only in that POST response. Only its SHA-256 hash is stored; subsequent GETs and audit events never return it. Rotation invalidates the old credential, and revocation clears the hash. Do not refresh the issuance POST unless you intend to rotate again. Registration, updates, issuance and revocation share a transaction with their audit event.

The server now runs an authenticated MQTT-over-WebSocket broker at `/mqtt`, with device topic ACLs, 30-second heartbeat expiry and read-only diagnostic commands. Device detail pages receive authenticated live updates at `/live`; the registry refreshes every 10 seconds. See [MQTT protocol and simulator](docs/mqtt.md) for provisioning and deployment. Map actions support device deletion and empty-location deletion with retained history; cross-workspace handover requires destination acceptance and cuts device credentials and runtime state at the ownership boundary.

Orders come from MQTT reports and include authenticated machine IDs and photo references. Analytics uses reported payments/refunds. CSV exports the current filtered order page within the signed-in workspace.

The legacy Node runtime does not own the new Go payment/MQTT service, real hardware integration, account recovery/MFA or PicImpact integration. It is a single-host rollback foundation, not a horizontally scaled deployment. For HTTPS deployment set `NODE_ENV=production` and `FRAME_PUBLIC_ORIGIN=https://your-host` (origin only) behind an HTTPS reverse proxy; cookies are then Secure. Back up SQLite consistently using SQLite backup tooling or stop the process before copying the database; WAL files may contain recent writes. Restrict access to the database and backups because they contain account and booking data. Fonts use Google Fonts with local sans-serif fallbacks; scripts are served locally.

The legacy Node application remains rooted at `legacy-node/src/`, `legacy-node/views/` and `legacy-node/public/` until the migration is complete. Its paths are not the deployment contract for the new products. Go backend ownership is documented in [`web-backend/README.md`](web-backend/README.md), and the SPA ownership in [`web-frontend/README.md`](web-frontend/README.md).

References: [HTMX documentation](https://htmx.org/docs/), [Alpine state](https://alpinejs.dev/directives/data), and [daisyUI with the Tailwind CLI](https://daisyui.com/docs/install/cli/).

All legacy authenticated pages share `legacy-node/views/partials/sidebar.ejs`, `topbar.ejs` and `icons.ejs`, including Devices, Locations and Audit. Navigation consistently shows icons, active-page markers and the mobile menu.

Locations and Overview share Leaflet maps and fleet status cards. Overview is read-only. Authorized users manage addresses, pins, WGS84 coordinates and venue status through the Locations map and dialogs. See [location maps and provider configuration](docs/location-maps.md).

Left-click the location map for contextual address/device actions. The editor opens on demand; save/delete updates the map in place. Empty locations can be deleted after their devices are moved or deleted. Deleting a device revokes its credential and preserves diagnostic/audit history.

Analytics: open `/analytics` for ECharts revenue/device/reliability comparisons. Generate the explicitly simulated 45-day dataset with `npm run analytics:demo -- <admin-email>`. [Data contract and calculation boundaries](docs/analytics.md).

## Machine orders and photos

Bookings now displays MQTT machine orders; Order photos replaces the illustrative Booth models page. See [order protocol, RustFS configuration and simulation](docs/orders.md). Legacy bookings remain stored but are not shown as orders.

See [deployment acceptance](docs/deployment.md) for canonical HTTPS origin configuration, proxy limitations and the remaining external verification gates.

Use the [isolated MQTT load rehearsal](docs/pilot-load.md) to generate parameterized simulation and recovery evidence (`npm run pilot:load -- ...`).

Run the [integrated dealer pilot suite](docs/pilot-acceptance.md) with `npm run pilot:acceptance` for isolated role, refund, reconciliation and recovery evidence.

See the [58-item dealer acceptance ledger](docs/dealer-acceptance-ledger.md) for implementation evidence and the outstanding browser, deployment, hardware and provider gates under #38.

See [current S3 deployment evidence](docs/storage-acceptance.md) for verified application credential scope and remaining rotation/backup work.
