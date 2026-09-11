# Pricing and configuration implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development for bounded implementation and independent review. Work in existing isolated admin-dealer worktree, branch feat/dealer-configuration based on PR56.

**Goal:** Implement #45 versioned packages, prices, opening hours and device configuration with actual per-device activation evidence.
**Architecture:** A ConfigurationStore owns immutable published versions, mutable optimistic-revision drafts, explicit location bindings and custody/source-bound deployments. MQTT configuration commands use a separate state machine and compare-and-set expected device version; orders preserve reported sold-package snapshots validated against that immutable version.
**Tech Stack:** Existing TypeScript/Express/EJS/SQLite/MQTT stack, no new dependencies.
**Spec:** GitHub issue45 under issue38, requirements copied below.

## Constraints and decisions

All edit/publish/retry/rollback actions use modal dialogs, display impact devices and field differences. Workspace defaults require global configuration.publish; explicit location overrides require paired local permission. Removing an override is an explicit publish operation selecting inherited default, not silent fallback. Device/source deployment history retains original location and custody epoch. Simulated evidence is distinct. Fixed allowlist payload only: currency CNY/USD/EUR, 1–8 packages {id,name,priceMinor,copies}, timezone, weekly hours (7 entries, null closed or start/end minutes), capture countdown seconds and printEnabled. No arbitrary key/value editor or credentials. Bounded payload <=4096 bytes. Price integer minor units >0, copies1–100. Overnight periods not supported in first version: UI asks split at midnight. IANA timezone validated with Intl.

Drafts contain entire config and optimistic revision; publish compares revision plus current binding version to prevent lost updates. Published content immutable. Each source has independent workspace/location bindings. Location scope absence inherits default; explicit overrides persist across default changes. Publish previews affected devices and before/after configuration. Device capabilities config-apply/config-rollback are advertised separately from existing order capabilities. Unsupported devices get failed deployment with clear reason, never invented support. Every publication creates independent device deployments with queued/sent/acknowledged/applied/failed/expired states. Newer intent supersedes pending prior deployments. Expected version comes from independently confirmed current deployment state or reported heartbeat version; firmware must compare before applying. Retries use new deployment IDs, preserve target version, reauthorize and reject stale binding. Rollback requires current advertised config-rollback, creates a new deployment pointing to a previous published version and visibly distinguishes target from binding; later retry cannot accidentally restore superseded intent.

Dispatch/forward and receipt handlers recheck actor permission, credential generation, workspace/location/custody and source. Receipts contain deploymentId,versionId,sequence,status(acknowledged/applied/failed),occurredAt,message; terminal states cannot regress, late/expired/cross-source receipts do not change actual version. An applied receipt must match target version and prior expected version CAS. MQTT receipt alone never means applied. Offline command expiry is enforced at both server forward and simulator receive. Heartbeat config string is observed firmware data, separate from confirmed deployment evidence.

Orders optionally report pricing {versionId,packageId}; server validates immutable published config bound to authenticated device deployment/custody/source at sale time and stores package name, copies, configured price/currency and reported amount snapshot without rewriting historical orders. Legacy/unverified pricing is explicitly unknown, never fabricated from current prices.

## Task 1: Core store, schema and core tests

Create src/configuration.ts, test/configuration.test.ts; append migration20 in src/database.ts and update test/schema-fixtures.ts. Export ConfigurationStore(db,authorize,audit), config types and parseConfiguration. Store APIs: saveDraft(actor,{id?,revision?,locationId:null|string,source,config,reason}), preview(actor,draftId), publish(actor,draftId,revision,expectedVersionId:string|null,now?), report(actor,scope,source), retry(actor,deploymentId,now?), rollback(actor,deploymentId,targetVersionId,now?). Runtime APIs pending(device,source,now?), forward(device,source,deploymentId,now?) returning allowed payload or null, receipt(device,event,source,now?) inside existing telemetry transaction, expire(now?), snapshotForOrder(device,source,pricing,paidAt) returning verified snapshot or null. Runtime helpers must not nest transactions when called from telemetry. Export exact returned types for UI/root. Notify root early of final signatures. State mutations and audit atomic.

- [ ] Write core failing tests: optimistic publish conflict; explicit override survives default update; immutable content; scoped actor cannot publish workspace; forged secrets rejected; custody/source separation; terminal receipt order/duplicate/expiry; unsupported rollback; retry superseded target; immutable order pricing.
- [ ] Run `npx tsx --test test/configuration.test.ts`, confirm red before implementation.
- [ ] Implement core methods and migration, run focused tests and typecheck; review transaction boundaries and immutable evidence.

## Task 2: Dashboard and modal actions

Create src/configuration-routes.ts, views/configuration/page.ejs, test/configuration-http.test.ts. Consume store.configuration. Read dashboard via device.read scope; mutating functions enforce configuration.publish. Native forms expose typed package fields and weekly hours (no raw JSON primary UI), default/override/source selection, revision hidden input, publish diff + device impact, deployment statuses and unsupported reasons, retry and rollback confirmations.

- [ ] Write failing HTTP coverage for unauthenticated/scoped reads, CSRF and duplicate form fields, escaped labels, stale revision, modal action routes, no secret text in output.
- [ ] Implement routes and view against exported core types; run focused test and strict typecheck.

## Task 3: Runtime, simulator and order integration

Modify src/store.ts, src/app.ts, src/devices/telemetry.ts, src/devices/runtime.ts, src/simulator.ts, src/orders.ts and sidebar/device links. Keep existing order-operation capability type unchanged; introduce separately validated configCapabilities heartbeat field. Integrate configuration dispatch on subscribe/change/tick, reject stale forwards and record sent only at real forwarding. Receipt ingestion uses existing telemetry event dedupe/custody transaction. Orders persist a pricing snapshot with legacy default null; detail UI displays recorded snapshot. Simulator handles version CAS, expiry, ordered ack/applied and persists current version across reconnects; test harness injects partial failure and out-of-order messages.

- [ ] Write real MQTT tests proving sent != applied, offline expiry, partial failure, source/custody isolation, out-of-order receipt and version conflict, supported rollback.
- [ ] Implement integration, run targeted suite, then `npm test` and `npm run build`.

## Task 4: Review and delivery

- [ ] Independent spec/quality review, fix concrete findings and rerun relevant/full checks.
- [ ] Backup v19 and rehearse v20 preserving all prior columns, integrity/FK checks; update local server only after evidence. Isolated simulated demonstration and authenticated page smoke.
- [ ] Document protocol/counting/limits/recovery and remaining physical/browser gates; staged secret scan, commit/push feature branch, draft PR based on PR56, update #45/#38. No merge. Keep full goal active until all issue38 acceptance gates are proved.
