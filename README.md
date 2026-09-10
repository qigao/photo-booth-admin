# Frame admin

See [the design and delivery roadmap](docs/design.md) for planned device management, MQTT connectivity, orders, payment analysis and operations.

A responsive photo-booth admin dashboard built with TypeScript, Express, EJS, HTMX, Alpine.js, Tailwind CSS 4 and daisyUI 5.

## Run

Requires Node.js 22.13 or newer. This milestone uses the built-in `node:sqlite` driver, which emits an experimental-feature warning on Node 22/24.

```powershell
npm install
npm run user:create -- --email admin@example.com --workspace "Frame Studio" --role admin
npm start
```

The provisioning command prompts for a hidden password (minimum 12 characters). There are no default credentials. For automation, supply `FRAME_ADMIN_PASSWORD` through the process environment; never pass passwords as command-line arguments. Use `--role viewer` to provision a read-only account. Re-running the command for an existing email fails without changing its credentials.

Open http://127.0.0.1:3000/login. Startup type-checks and builds the server, client script and component CSS automatically. Use `npm run dev` for TypeScript server watch mode and `npm test` for the integration tests.

When editing templates or the theme, run `npm run watch:css` in a second terminal. When editing the client script, use `npm run watch:client`. Install dev dependencies when building, including for `npm start` / `npm run dev`.

## TypeScript workflow

- `npm run typecheck` checks server, client and test types with strict mode.
- `npm run build` checks types and compiles all application assets.
- `npm test` runs the HTTP integration test using `tsx`.
- `src/server.ts` is the server entry point; `src/types.ts` defines booking and booth types.
- Server modules compile to `dist/` as Node ESM. `node dist/server.js` runs a previously built server without rebuilding.
- `src/client/app.ts` compiles to `public/app.js`, a regular deferred browser script using the existing Alpine global.
- Generated JavaScript, source maps and `public/components.css` are git-ignored. EJS templates retain their inline Alpine expressions.

The compiled server expects `views/`, `public/`, `node_modules/` and `data/` alongside `dist/` in the project root. Keep that layout when packaging it. TypeScript types do not replace runtime validation of submitted form values.

## UI architecture

- daisyUI supplies buttons, cards, form inputs/selects, tables, status badges, alerts and the native dialog's modal styling.
- `src/styles.css` configures Tailwind source scanning and the shared `frame` daisyUI theme. Change its tokens to customize component colors and radii.
- `public/styles.css` retains the studio layout, typography, responsive rules and decorative artwork.
- Alpine.js controls navigation and opens/closes the native dialog; HTMX continues to request server-rendered booking fragments and submit forms.

## Features

- Read-only monitoring Overview with Leaflet device status and MQTT traffic, plus a separate dealer operating home with scoped financial and serviceability comparisons.
- MQTT machine orders, reported payment history, confirmed-payment/refund workflows and versioned settlement bills. Simulation remains explicitly separate from channel evidence.
- Independent user creation with initial-password confirmation and mandatory first-login replacement; fixed role templates and paired workspace/location scopes. No invitation onboarding.
- Device registry, credential rotation, delivery/activation, ownership handover, historical custody and quarantine of stale device evidence.
- Operations alerts and repair tickets, consumable stock/load tracking, versioned pricing/configuration and device acknowledgements.
- Private order-photo collections with thumbnails, modal viewing, scoped short-lived delivery claims, retention holds and deletion tombstones.
- Shared navigation and modal management actions throughout the dealer pages. Automated HTTP coverage does not substitute for outstanding browser acceptance.

## Data and boundaries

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

Payment processing, real hardware integration, account recovery/MFA and PicImpact integration are not implemented. This is a single-host foundation, not a horizontally scaled deployment. For HTTPS deployment set `NODE_ENV=production` and `FRAME_PUBLIC_ORIGIN=https://your-host` (origin only) behind an HTTPS reverse proxy; cookies are then Secure. Back up SQLite consistently using SQLite backup tooling or stop the process before copying the database; WAL files may contain recent writes. Restrict access to the database and backups because they contain account and booking data. Fonts use Google Fonts with local sans-serif fallbacks; scripts are served locally.

`src/app.ts` owns HTTP routes; `src/auth.ts` owns authentication/authorization middleware; `src/database.ts` owns migrations; `src/store.ts` owns scoped persistence; `src/manage.ts` owns operator commands; `src/booths.ts` holds illustrative inventory. `views/` holds server-rendered pages and fragments; `public/` holds CSS and generated browser assets.

References: [HTMX documentation](https://htmx.org/docs/), [Alpine state](https://alpinejs.dev/directives/data), and [daisyUI with the Tailwind CLI](https://daisyui.com/docs/install/cli/).

All authenticated pages share `views/partials/sidebar.ejs`, `topbar.ejs` and `icons.ejs`, including Devices, Locations and Audit. Navigation consistently shows icons, active-page markers and the mobile menu.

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
