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

## Device management

**设备管理**, **发布包**, **定价发布**, and **消息记录** open separate pages from the sidebar. Platform administrators also have **设备型号**. The older `/device-management/pricing` and `/device-management/packages` links still resolve.

Use **Windows**, **应用**, **打印**, or **更新** on a device row to open a modal with authorized v3 commands. A package or pricing shortcut from its catalog preselects the version or plan for the chosen target. After confirmation the row displays the receipt as an icon. Reopening the list reads each device's latest saved receipt. Device and receipt icons update independently of the list, search and pagination. Select **设备数据** to view the history charts, operation records, faults and MQTT events on a separate page.

Operator administrators with device management permission can enable or disable **远程运维** under **设备资料 → 设备信息**. Windows, application, print, and update actions use the command targets reported by the device, subject to any existing whitelist. Older devices use the configured whitelist or, if explicitly enabled without usable configured commands, the Windows status query. The device list opens the command dialog and shows its receipt. Full history is under **设备数据**.

If a station registers and its MQTT sync fails, open the station's **MQTT 连接** card from the registration notice and choose **重试 MQTT 同步**. Once it succeeds, **在安全窗口获取凭据** displays the existing station credentials. MQTT sync uses the operator's fixed region and group. Group IDs are unique throughout the Flowie domain.

Old device print-settings links open **机器运维**. Its print section supports v3 queue and job operations.

Select **机器状态** to open `/devices/{id}/maintenance` and read Windows, application, and print status. Windows shows the boot identifiers from the last two successful queries. Use the heartbeat and the reported boot identifiers to verify power operations. Application and print views show the latest state observed in a successful receipt for each target. Platform administrators can read these records.

In **发布包**, use **上传 ZIP** and select software, screensaver, photo templates, or background. Select the device model, platform and version, then choose a ZIP up to 512 MiB. Software also requires an application component. History supports category filtering and pagination. Platform history shows platform and operator records with their owners. Operator history shows its own records and completed platform uploads shared in its catalog. An uploader can continue a pending row with the same file or finish verification after S3 receives it.

Go registers a pending record through `POST /api/v1/operator/software-uploads`. The browser sends the ZIP directly to the configured S3 bucket at a unique key under `software-uploads/`. Keep this prefix private. The S3 origin must permit the Web origin's CORS `PUT` preflight with `Content-Type` and `If-None-Match`. The signed length comes from the browser's file body. `If-None-Match: *` lets an upload create its object once. [S3 conditional writes](https://docs.aws.amazon.com/AmazonS3/latest/userguide/conditional-writes.html) · [RustFS S3 compatibility](https://github.com/rustfs/rustfs/blob/main/docs/architecture/s3-compatibility-matrix.md)

`POST /api/v1/operator/software-uploads/{id}/complete` checks the stored size, MIME type and ZIP header, then streams the object to compute its SHA-256 and marks the record uploaded. Download permissions follow the package owner and the platform's shared catalog. Select **选择设备下发** on an uploaded package to filter devices by model. The device maintenance snapshot checks whether the selected version is available for that device's platform and operation policy. Review and confirm the target in **更新**, then check the receipt and installed version in **设备数据**.

The Go backend signs a download URL scoped to the object and sends the ZIP size and SHA-256 over the MQTT v3 command outbox. Installation and release signature verification are the device's responsibility. Existing media packages remain selectable in device maintenance. Screensaver, template, and background uploads use `software-uploads/screensaver/`, `software-uploads/photo_templates/`, and `software-uploads/background/` respectively. To install a background uploaded here, the target Windows Trident's `resources.background_update_prefix` must permit that S3 HTTPS prefix. [Field app device setup](../field-miniapp/README.md#retro-mqtt-v3-设备运维)

Deploy Go before the updated Web client. Rollback can retain the release records, S3 objects, and outbox entries.

The current build includes username-only session bootstrap, the backend-owned dealer overview at `/` and `/dealer` with Day/Week/Month and currency controls, confirmed income/refunds/net receipts, online/offline/blocked/unknown device totals, trend bars and location comparisons, operator-scoped station status and commands, device list/detail pages with MQTT credential retrieval, device print settings, device realtime events and command acknowledgements, paginated order/detail views with order-scoped photo preview, role-aware member directory, operator settings and price plans, payment-channel configuration, legacy-aligned settlement bills with evidence sync, review/freeze, receipt verification, reconciliation cases and CSV export, operations alerts/work orders with delayed recovery, escalation/reminder notifications, ticket history, notes, constrained attachments and authenticated attachment download, service-center warranties/replenishment requests with custody-bound revisions, device/request ticket associations and a legacy-aligned help page, the legacy-aligned supplies workspace for device/simulation observations, stock, model capacity, revisions, and history, the device lifecycle workspace for delivery, activation, disable/resume, relocation, ownership snapshots, and immutable events, and the device workspace for price plans, release packages, and maintenance operations. The overview does not expose a frontend simulation selector; the Go service selects the tenant's active source and scopes the data. The events center reads the same scoped MQTT evidence stream. The retired Node and EJS implementation remains available in Git history.

## Platform and operator administration

- **服务检查** is available to super administrators at `/service-health`. It opens with the saved results. Click **检查** to probe PostgreSQL, MQTT subscriptions, S3 service access, and RustFS management one at a time. Each row shows its last successful check time. The backend keeps that time when a subsequent check fails. Previous MQTT, storage, and ACL settings URLs open the same view. Flowie management is checked in the user synchronization workflow.
- **运营商管理** keeps the operator status. The backend startup migration drops the retired `tenants.billing_plan` column. A rollback to an image that writes that column requires restoring the old schema. Field miniapp account enrollment uses an administrator-approved binding request.
- Platform administrators can open **经营分析** and **设备** from the sidebar or from an operator's row. Analytics compares operators, then registered terminals within the selected operator. Selecting a terminal opens its own income, refunds, paid order counts, and period trend. The terminal list and MQTT event history remain scoped to the selected operator. The platform device views are read-only.
- Operator administrators select a location from their own fleet when registering or editing a device. The selector can also enter a new location label. Platform administrators maintain the shared device model catalog.
- The period revenue chart places time on the vertical axis. The orders workspace supports order ID, status and local date-range filters with server-side pagination.
- A member's **绑定微信** action lists verified requests from that operator. Match the self-reported display name and the request ID suffix with the staff member before approval. The alert bar shows tenant-scoped device alerts and selected device events. Platform administrators see all operators and can open the originating device.
- **告警规则** is a platform administrator workspace. Rules saved there apply to all operators. Existing operator-scoped rules keep their scope and appear in the same list. The evaluator runs each applicable enabled rule and groups duplicate alert kinds within one event. Go keeps the built-in fault rule for operators with no applicable enabled rules.
