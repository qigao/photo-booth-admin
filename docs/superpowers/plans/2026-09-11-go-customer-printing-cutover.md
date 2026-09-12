# Legacy Admin UI and Go MQTT Payment Cutover Implementation Plan

> **Status (2026-09-12): historical design record.** The implementation was
> incorporated into the current three-package migration. The authoritative
> checklist is now
> [`2026-09-11-admin-directory-split.md`](2026-09-11-admin-directory-split.md),
> with runtime evidence in
> [`migration-validation.md`](../../architecture/migration-validation.md).
> In particular, `miniapp/` owns the native customer UI,
> `web-frontend/` owns the legacy-aligned admin SPA, and the Go backend owns
> the canonical MQTT payment transport. Do not use the old Node topic examples
> in this historical plan for a new deployment.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Migrate the new legacy admin design into the independent React web frontend while keeping its business semantics authoritative and implementing Go payment transport with the proven PicImpact MQTT uplink/downlink contract.

**Architecture:** Treat `legacy-node/views`, `legacy-node/src/client`, and the legacy domain services as the product specification for page structure, state transitions, permissions, and copy. The React frontend owns the static UI and calls compatibility-shaped Go APIs. Go owns persistence and MQTT; payment request/confirmation/refund behavior follows legacy domain semantics, while the wire format, topic routing, outbox, and device result reconciliation are based on `PicImpact/backend`.

**Tech Stack:** Go, Gin, GORM, SQLite/Postgres, existing MQTT protocol/outbox, httptest.

**Spec:** `docs/customer-printing.md`, `docs/architecture/independent-deployment.md`, and `docs/architecture/mqtt-upgrade-contract.md`

## Global Constraints

- Same-tenant printing only; a printer QR code never grants album ownership.
- Existing order settings are immutable after the order snapshot is written.
- Legacy UI and domain behavior are authoritative; Go API shapes must adapt to them.
- Payment requests remain pending until trusted backend processing confirms them.
- MQTT commands/events use the PicImpact topic and envelope contract; browser code never talks MQTT directly.
- Legacy Node remains available for rollback until all migration gates pass.

---

### Task 1: Establish the legacy UI/API compatibility inventory

**Files:**
- Create: `web-frontend/src/legacyRoutes.ts`
- Create: `web-frontend/src/legacyCapabilities.ts`
- Modify: `web-frontend/src/routes.ts`
- Modify: `web-frontend/src/App.tsx`
- Test: `web-frontend/src/legacyCapabilities.test.ts`

**Interfaces:**
- `legacyRoutes.ts` maps every legacy page/action to a React route and capability key.
- `legacyCapabilities.ts` records the source file and Go API contract needed by each page; it is a migration checklist, not a second business implementation.
- The shell preserves legacy navigation groups, message/event surfaces, permission visibility, and responsive layout.

- [ ] **Step 1: Write a failing capability test requiring all legacy top-level pages and customer/admin print routes to be represented.**
- [ ] **Step 2: Run `npm test -- --run legacyCapabilities` and verify the missing capability list fails.**
- [ ] **Step 3: Add the route/capability inventory and migrate the shell navigation without changing domain behavior.**
- [ ] **Step 4: Run the focused frontend tests, typecheck, and build.**
- [ ] **Step 5: Commit `feat(web-frontend): establish legacy admin compatibility surface`.**

### Task 2: Port legacy admin pages and interactions

**Files:**
- Create/modify: `web-frontend/src/pages/**`
- Create/modify: `web-frontend/src/components/**`
- Modify: `web-frontend/src/styles.css`
- Modify: `web-frontend/src/api.ts`
- Test: `web-frontend/src/**.test.tsx`

**Interfaces:**
- Each migrated page consumes a typed adapter whose response fields match the legacy view model (device, order, event, operation, settlement, supply, configuration, and customer-print models).
- Buttons, modal forms, confirmation states, pagination/filter behavior, and permission gates reproduce legacy behavior; API loading/error states are explicit.

- [ ] **Step 1: Add one failing component test per migrated capability for route rendering, permission visibility, and the primary legacy action.**
- [ ] **Step 2: Run the focused frontend tests and verify failures identify missing legacy behavior.**
- [ ] **Step 3: Port the pages in independent groups: dealer/devices; orders/photos/customer-print; event/operations/service; supplies/configuration; settlement/audit/platform/members.**
- [ ] **Step 4: Run all frontend tests, typecheck, and build after each group.**
- [ ] **Step 5: Commit each independently reviewable page group.**

### Task 3: Implement legacy payment semantics in Go with reference MQTT transport

**Files:**
- Create/modify: `web-backend/internal/models/customer_payment.go`
- Create/modify: `web-backend/internal/services/customerpayment/service.go`
- Modify: `web-backend/internal/api/payment.go`
- Modify: `web-backend/internal/api/station_runtime.go`
- Modify: `web-backend/internal/services/deviceoutbox/service.go`
- Test: `web-backend/internal/api/customer_payment_test.go`
- Test: `web-backend/internal/api/station_runtime_test.go`

**Interfaces:**
- The browser/miniapp payment request creates a pending durable request with legacy idempotency and provider/merchant/amount binding.
- A backend worker/trigger processes pending requests only after authorization and binding checks, then uses the PicImpact MQTT payment command/event envelope and device topic routing.
- Device payment result/ack handling is idempotent, closes the outbox, updates the trusted payment state, and emits the legacy-compatible realtime/event payload.
- Refund holds and print entitlement checks consume the same authoritative payment state.

- [ ] **Step 1: Add failing tests proving customer payment stays pending, duplicate request keys replay, conflicting bindings fail, and only trusted MQTT completion confirms payment.**
- [ ] **Step 2: Run the focused payment/runtime tests and verify the expected failures.**
- [ ] **Step 3: Implement pending processing and reference-compatible MQTT command/result handling; do not make the HTTP request itself authoritative.**
- [ ] **Step 4: Run focused tests, all Go tests, vet, and build.**
- [ ] **Step 5: Commit `feat(payment): process legacy requests through MQTT transport`.**

### Task 4: Port customer printing and settings on top of legacy semantics

**Files:**
- Modify: `web-frontend/src/pages/customer/**`
- Modify: `web-backend/internal/models/order.go`
- Modify: `web-backend/internal/api/customer.go`
- Modify: `web-backend/internal/api/print_fulfillment.go`
- Test: `web-backend/internal/api/customer_test.go`

- [ ] **Step 1: Add failing tests for immutable settings snapshots, printer QR scope, deferred-only release, and durable fulfillment/outbox creation.**
- [ ] **Step 2: Implement the Go compatibility APIs and React customer/admin flows from legacy behavior.**
- [ ] **Step 3: Run focused tests and full package validation.**
- [ ] **Step 4: Commit `feat(customer): migrate legacy printing semantics to Go API`.**

### Task 5: Verify UI, MQTT, and deployment cutover gates

**Files:**
- Modify: `web-backend/README.md`
- Modify: `web-frontend/README.md`
- Modify: `docs/architecture/independent-deployment.md`
- Modify: `docs/customer-printing.md`
- Modify: `docs/superpowers/plans/2026-09-11-admin-directory-split.md`

- [ ] **Step 1: Run root legacy tests, miniapp tests/typecheck/builds, web frontend tests/typecheck/build, and all Go tests/vet/build.**
- [ ] **Step 2: Run browser smoke flows against Go: login → legacy dashboard → event/message bar → order detail → payment pending/confirmed → printer command → logout.**
- [ ] **Step 3: Verify MQTT traces contain the reference topics/envelopes and duplicate delivery is harmless.**
- [ ] **Step 4: Confirm static frontend artifacts contain no server-only secrets and the three deployable worktrees remain isolated.**
- [ ] **Step 5: Document native-device acceptance and rollback gates; do not remove `legacy-node` until they pass.**
