# Frame admin

See [the migration architecture](docs/architecture/independent-deployment.md) for the current deployment contract. [The historical design and delivery roadmap](docs/design.md) describes the legacy foundation and migration background.

A photo-booth admin product with independent customer and staff Taro miniapps, a React/Vite web frontend, and a Go web backend based on the PicImpact MQTT implementation. The previous Node/Express/EJS application is retired and is available in Git history.

## Independent deployment

- `miniapp/` builds native WeChat and Alipay packages. It contains only public API configuration; platform and backend secrets stay server-side.
- `field-miniapp/` builds separate WeChat and Alipay staff packages. Authorized staff can monitor and manage Retro stations through the Go service. See the [field app setup](field-miniapp/README.md#retro-mqtt-v3-设备运维).
- `web-frontend/` builds a static `dist/` artifact for its own CDN or web server. It calls the separately deployed backend through `VITE_API_BASE_URL` and `VITE_WS_BASE_URL`.
- `web-backend/` builds the Go HTTP/MQTT service for its own server/container. It owns the database, storage, payments, MQTT credentials, ACLs, outbox and realtime WebSocket.

Deploy these units independently: serve `web-frontend/dist/` from the static web server/CDN, run `web-backend` as the API/MQTT service on its backend server, and publish `miniapp/dist/weapp` or `miniapp/dist/alipay` through the corresponding platform tooling. The SPA uses the versioned `/api/v1` and `/api/v1/ws` contract; the Go service retains `/api` as a rollback alias. Backend secrets never belong in the frontend or miniapp build environment.

See [the independent deployment boundary](docs/architecture/independent-deployment.md) and [the MQTT upgrade contract](docs/architecture/mqtt-upgrade-contract.md). The Go source was copied from `C:\projects\photo-booth\PicImpact\backend` without its local `.env`, databases, uploads, caches or binaries; that reference checkout is not modified.

For the EU development host, [the Compose deployment guide](deploy/eu/README.md) provides one Git-managed project containing PostgreSQL, Flowie, the Go backend, web frontend, private miniapp artifacts, and the HTTPS edge. The miniapp container produces native packages for operator retrieval; platform publication remains a separate release step.

## Run

### New independently deployed products

Start the Go service and build each client from its own package. The web admin uses username-only login; email is not an input requirement.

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

## Repository tools and verification

Run `npm ci` from the repository root with Node.js 22.13 or newer, then `npm run typecheck` and `npm test` for the offline tools and deployment checks. The Go service and each client package have their own build and test commands.

For browser checks, build `web-frontend` with its default same-origin API configuration and start the preview with `node web-frontend/node_modules/vite/bin/vite.js preview web-frontend --host 127.0.0.1 --port 4178 --strictPort`. From the repository root, run `npx playwright-core install chromium`, then `npm run test:browser` to check device history and ZIP upload/download. Set `UI_REVIEW_URL` to use another preview address or `UI_REVIEW_CHROME` to use a local browser executable.

- `npm run migration:export -- --database data/admin.sqlite --output migration.json` exports a read-only migration snapshot for the Go importer. See [legacy data migration](docs/architecture/legacy-data-migration.md).
- `npm run db:recovery -- ...` inspects, backs up, or restores legacy SQLite databases. See [database recovery](docs/recovery.md).
- `npm run miniapp:preflight` checks server-side release configuration locally. See [miniapp preflight](docs/mini-programs.md#read-only-configuration-preflight).

The Web device model workspace includes [software ZIP uploads and history](web-frontend/README.md#software-zip-uploads). See the package READMEs for current workflows and [deployment acceptance](docs/deployment.md) for external verification.
