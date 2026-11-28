# Frame admin

See [the migration architecture](docs/architecture/independent-deployment.md) for the current deployment contract. [The historical design and delivery roadmap](docs/design.md) describes the legacy foundation and migration background.

A photo-booth business reporting and operator-management product with a React/Vite web frontend and a Go BSI provider. The repository also preserves the historical customer and field miniapps. The previous Node/Express/EJS application is retired and is available in Git history.

## Development entry points

Start with [repository instructions](AGENTS.md) and [current handoff notes](HANDOFF.MD).
Use the [Frame Admin business skill](.agents/skills/frame-admin-business/SKILL.md)
for BSI, operator APIs, financial projections and database migrations.

## Independent deployment

- `miniapp/` preserves the historical WeChat and Alipay customer clients. Their original customer and payment execution APIs are outside the current Admin server.
- `field-miniapp/` contains the staff clients. Their legacy station and maintenance URLs require a device-management backend before rollout.
- `web-frontend/` builds the business workspace for analytics, operators, orders, payments and settlements. It calls the separately deployed backend through `VITE_API_BASE_URL`.
- `web-backend/` serves business reporting, operator accounts, order and payment history, and settlement. It receives business facts from IoTPortal over BSI HTTPS. IoTPortal manages devices and Flowie, and RulesForge shapes authorized events in the signed gateway package. [Business boundary and BSI](web-backend/README.md#bsi-provider-for-iotportal)

Serve `web-frontend/dist/` from a static web server or CDN. Run `web-backend` independently as the HTTPS business API and BSI provider. The SPA uses the versioned `/api/v1` contract; the Go service retains `/api` as a rollback alias. Backend secrets never belong in the frontend or miniapp build environment.

See [the independent deployment boundary](docs/architecture/independent-deployment.md) and [the historical MQTT upgrade contract](docs/architecture/mqtt-upgrade-contract.md). The Go source was copied from `C:\projects\photo-booth\PicImpact\backend` without its local `.env`, databases, uploads, caches or binaries; that reference checkout is not modified.

For the EU development host, [the Compose deployment guide](deploy/eu/README.md) provides one Git-managed project containing PostgreSQL, Flowie, the Go backend, web frontend, local miniapp artifacts, and the HTTPS edge. The miniapp container produces native packages for operator retrieval; platform publication remains a separate release step.

## Run

### Admin API and SPA

Start the Go service and build the Admin SPA from the two package directories. The web admin uses username-only login; email is not an input requirement.

```powershell
# HTTPS API server
cd web-backend
go test ./...
go run ./cmd/server

# Static web server / CDN build
cd ../web-frontend
npm ci
$env:VITE_API_BASE_URL = 'https://api.example.com'
npm run build

```

For historical native client build and migration workflows, see [mini-programs](docs/mini-programs.md). The static Admin build uses public API addresses and keeps server secrets in the backend.

## Repository tools and verification

Run `npm ci` from the repository root with Node.js 22.13 or newer, then `npm run typecheck` and `npm test` for the offline tools and deployment checks. The Go service and each client package have their own build and test commands.

For browser checks, build `web-frontend` with its default same-origin API configuration and start the preview with `node web-frontend/node_modules/vite/bin/vite.js preview web-frontend --host 127.0.0.1 --port 4178 --strictPort`. From the repository root, run `npx playwright-core install chromium`, then `npm run test:browser` to check the business overview, operator management and the retired device routes. Set `UI_REVIEW_URL` to use another preview address or `UI_REVIEW_CHROME` to use a local browser executable.

- `npm run migration:export -- --database data/admin.sqlite --output migration.json` exports a read-only migration snapshot for the Go importer. See [legacy data migration](docs/architecture/legacy-data-migration.md).
- `npm run db:recovery -- ...` inspects, backs up, or restores legacy SQLite databases. See [database recovery](docs/recovery.md).
- `npm run miniapp:preflight` checks server-side release configuration locally. See [miniapp preflight](docs/mini-programs.md#read-only-configuration-preflight).

See the package READMEs for current workflows and [deployment acceptance](docs/deployment.md) for external verification.
