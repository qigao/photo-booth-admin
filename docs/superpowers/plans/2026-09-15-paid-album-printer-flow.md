# Paid Album Printer Flow Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Bind paid orders to verified mini-program customer identities and make the customer flow `view existing MinIO photos → scan printer → confirm print`.

**Architecture:** Extend the verified payment-callback transaction with an idempotent customer-identity/order binding. Keep MinIO access, printer validation, print request idempotency, and MQTT fulfillment in the backend; simplify the Taro client so a selected paid album is carried into a printer-only scanner.

**Tech Stack:** Go, Gin, GORM/SQLite tests, Taro 4.2.1, React 18, TypeScript, Node test runner, WeChat and Alipay native builds.

**Spec:** `docs/superpowers/specs/2026-09-15-paid-album-printer-flow.md`

## Global Constraints

- Payment ownership comes only from a verified provider callback payer subject and matching provider AppID.
- Never copy provider secrets, raw callback bodies, session tokens, or MinIO credentials into client code, logs, fixtures, or errors.
- Never reassign an order already associated with another customer.
- A permanent ownership conflict must not roll back successful payment settlement.
- The client never uploads photos and never receives MinIO credentials; it uses backend-issued short-lived HTTPS URLs.
- Printing uses all printable order items and immutable order copy quantities; no per-photo or copy editing is added.
- Existing claim/payment endpoints remain available for migration compatibility but disappear from the normal mini-program UI.
- Preserve the user's real AppID change in `miniapp/project.config.json`.

---

### Task 1: Transactional paid-order ownership binding

**Files:**
- Create: `web-backend/internal/services/customeridentity/payment_binding.go`
- Modify: `web-backend/internal/services/customeridentity/service_test.go`

**Interfaces:**
- Consumes: existing `models.CustomerAccount`, `models.CustomerPlatformIdentity`, `models.CustomerAlbum`, and a caller-owned `*gorm.DB` transaction.
- Produces: `func BindPaidOrder(tx *gorm.DB, provider, appID, subject, tenantID, orderID, operatorID string) (string, error)` and `var ErrOrderOwnershipConflict error`.

- [ ] **Step 1: Write failing identity-service tests**

  Add table-backed tests using the real in-memory database that prove a verified `(wechat, appId, subject)` creates one customer account, one platform identity, and one album association; a repeat returns the same customer ID without duplicates; malformed identity fields are rejected; and an association owned by another customer returns `ErrOrderOwnershipConflict` without changing either row.

- [ ] **Step 2: Run the focused test and verify RED**

  Run: `go test ./internal/services/customeridentity -run 'TestBindPaidOrder' -count=1`

  Expected: build failure because `BindPaidOrder` and `ErrOrderOwnershipConflict` do not exist.

- [ ] **Step 3: Implement the minimal transaction helper**

  Implement validation with the package's existing identity bounds, find-or-create the customer identity inside the supplied transaction, load any existing `(tenant_id, order_id)` association, return idempotently for the same customer, reject a different owner, and create `CustomerAlbum{TenantID, OrderID, CustomerID, OperatorID}` only when unowned.

- [ ] **Step 4: Run the focused test and verify GREEN**

  Run: `go test ./internal/services/customeridentity -run 'TestBindPaidOrder' -count=1`

  Expected: PASS with no duplicate account, identity, or album rows.

- [ ] **Step 5: Commit the identity boundary**

  ```sh
  git add web-backend/internal/services/customeridentity/payment_binding.go web-backend/internal/services/customeridentity/service_test.go
  git commit -m "feat: bind paid orders to customer identities"
  ```

### Task 2: Connect verified payment callbacks to customer albums

**Files:**
- Modify: `web-backend/internal/api/payment.go`
- Modify: `web-backend/internal/api/payment_test.go`

**Interfaces:**
- Consumes: `customeridentity.BindPaidOrder`, `Payment.PaymentConfigID`, `PaymentConfig.AppID`, verified `payerSubject`, and the provider-specific `FRAME_WECHAT_APP_ID` or `FRAME_ALIPAY_APP_ID`.
- Produces: successful real-payment settlement that also makes the paid order visible to the matching mini-program identity.

- [ ] **Step 1: Write failing payment-callback integration tests**

  Extend the real payment handler tests with literal fixtures for: matching WeChat AppID + payer subject binds the order; a replay stays single-row idempotent; missing payer subject leaves ownership absent; mismatched payment-account AppID leaves ownership absent; and a pre-existing different owner remains unchanged while `Payment.Status` and `PrintOrder.Status` still become successful/paid.

- [ ] **Step 2: Run the focused test and verify RED**

  Run: `go test ./internal/api -run 'Test.*Payment.*CustomerAlbum' -count=1`

  Expected: FAIL because successful order settlement does not create `CustomerPlatformIdentity` or `CustomerAlbum` rows.

- [ ] **Step 3: Pass the verified payer subject into order settlement**

  Extend `settleSuccessfulOrderPayment` to receive `payerSubject`. Resolve the payment account with `PaymentConfigID`, require its `AppID` to equal the trimmed configured mini-program AppID for the provider, and call `BindPaidOrder` only for a non-empty verified subject. Include the order's existing `user_id` as the migration audit/operator field.

- [ ] **Step 4: Preserve payment truth on ownership conflict**

  Catch only `customeridentity.ErrOrderOwnershipConflict`, leave the existing association untouched, emit a redacted diagnostic containing tenant/order/payment IDs but no payer subject, and continue the payment transaction. Return all other database failures so the provider callback can be retried.

- [ ] **Step 5: Run focused and package tests**

  Run: `go test ./internal/api -run 'Test.*Payment.*CustomerAlbum' -count=1`

  Run: `go test ./internal/api ./internal/services/customeridentity`

  Expected: PASS; successful payments settle even when a conflicting legacy association is preserved.

- [ ] **Step 6: Commit callback integration**

  ```sh
  git add web-backend/internal/api/payment.go web-backend/internal/api/payment_test.go
  git commit -m "feat: attach paid albums to miniapp accounts"
  ```

### Task 3: Make printer selection album-first and printer-only

**Files:**
- Create: `miniapp/src/print-flow.ts`
- Create: `miniapp/test/print-flow.test.ts`
- Modify: `miniapp/src/pages/album/index.tsx`
- Modify: `miniapp/src/pages/scan/index.tsx`
- Modify: `miniapp/src/pages/home/index.tsx`

**Interfaces:**
- Consumes: existing `Album`, `parseScan`, `api`, `requestKey`, `confirm`, `scanCode`, and backend printer/print routes.
- Produces: `printerSelectionPath(orderID: string): string`, `parsePrinterSelection(value: string, origin: string): {kind:'printer';token:string}`, and `printSummary(album: Album, printer: {name:string;locationName:string}): string`.

- [ ] **Step 1: Write failing print-flow unit tests**

  Test literal outcomes: a normal order ID is encoded into `/pages/scan/index?orderId=...`; printer HTTPS and relative QR values are accepted; claim/link QR values are rejected; blank order IDs are rejected; and the confirmation text contains the selected printer, available photo total, and copy count.

- [ ] **Step 2: Run the client test and verify RED**

  Run: `npm test -- --test-name-pattern='printer selection'`

  Expected: build failure because the `print-flow` module does not exist.

- [ ] **Step 3: Implement the pure print-flow helpers**

  Build the route with `encodeURIComponent`, delegate QR validation to `parseScan`, narrow the result to `kind === 'printer'`, and construct the confirmation from `album.availablePhotos`, `album.copies`, printer name, and location. Do not accept raw order IDs or photo URLs from scan input.

- [ ] **Step 4: Refactor album and home actions**

  Remove the simulated-payment button and copy from the album page. Show the printer action only for `album.paid && album.ready && album.mode === 'deferred'`, route with the current order ID, and explain that paid orders appear automatically. Change home copy to `查看照片` and an empty state that says paid photos will appear automatically; remove the generic `扫码领取 / 打印` action.

- [ ] **Step 5: Refactor the scanner around one selected album**

  Require `orderId` from router params, load that authenticated album, label the page `扫码选择打印机`, accept only printer QR input, show printer name/location and selected album photo/copy totals, confirm once, and post `{orderId, requestKey}` to the existing print endpoint. Remove claim, link, album-list, and simulated-payment branches from this page; keep account linking on its dedicated page.

- [ ] **Step 6: Run client tests, typecheck, and WeChat build**

  Run: `npm test`

  Run: `npm run typecheck`

  Run: `$env:FRAME_MINIAPP_API_ORIGIN='https://api.dev.my-photo.xyz'; npm run build:weapp`

  Expected: all tests pass, typecheck passes, and `dist/weapp` is generated with the EU HTTPS origin.

- [ ] **Step 7: Commit the client flow**

  ```sh
  git add miniapp/src/print-flow.ts miniapp/test/print-flow.test.ts miniapp/src/pages/album/index.tsx miniapp/src/pages/scan/index.tsx miniapp/src/pages/home/index.tsx miniapp/project.config.json
  git commit -m "feat: make miniapp printing album first"
  ```

### Task 4: Document deployment configuration and verify both platforms

**Files:**
- Modify: `deploy/eu/.env.example`
- Modify: `miniapp/README.md`
- Modify: `docs/mini-programs.md`
- Modify: `web-frontend/test/eu-deployment.test.ts`

**Interfaces:**
- Consumes: the EU backend `env_file: .env` behavior and the paid-album flow.
- Produces: a deployment template that names all optional platform identity variables without containing real secrets, plus operator documentation for payment-account AppID matching.

- [ ] **Step 1: Write the failing EU configuration contract test**

  Parse `.env.example` through the existing deployment test utilities and assert that it exposes placeholder keys for `FRAME_WECHAT_APP_ID`, `FRAME_WECHAT_APP_SECRET`, `FRAME_ALIPAY_APP_ID`, `FRAME_ALIPAY_PRIVATE_KEY`, and `FRAME_ALIPAY_PUBLIC_KEY`, while Compose continues to pass the host-only file through `backend.env_file`.

- [ ] **Step 2: Run the focused deployment test and verify RED**

  Run: `npm --prefix web-frontend test -- --test-name-pattern='miniapp provider environment'`

  Expected: FAIL because the EU environment example omits the provider keys.

- [ ] **Step 3: Add placeholders and operational documentation**

  Add non-secret `replace-with-...` values to `.env.example`. Document that the payment account AppID must match the login AppID, payment binds ownership, photos already live in MinIO, printer QR selects fulfillment only, and production release still requires registered HTTPS request/download domains.

- [ ] **Step 4: Run complete verification**

  Run: `go test ./...` from `web-backend`.

  Run: `npm test`, `npm run typecheck`, `npm run build:weapp`, `npm run build:alipay`, and `npm run artifact-check` from `miniapp` with `FRAME_MINIAPP_API_ORIGIN=https://api.dev.my-photo.xyz`.

  Run: `npm test` from `web-frontend`.

  Run: `node deploy/eu/validate-config.mjs --config-file deploy/eu/.env.example`.

  Run: `git diff --check`.

  Expected: all runnable checks pass; both native artifact trees contain no credentials.

- [ ] **Step 5: Commit documentation and deployment contract**

  ```sh
  git add deploy/eu/.env.example miniapp/README.md docs/mini-programs.md web-frontend/test/eu-deployment.test.ts
  git commit -m "docs: define paid miniapp ownership flow"
  ```

## Self-review

- Spec coverage: payment-owned identity, MinIO-only photo reading, album-first printer scanning, immutable print quantities, conflict safety, compatibility, configuration, and dual-platform verification each map to a task.
- Placeholder scan: all implementation steps name concrete files, functions, commands, and observable expectations; placeholder strings occur only as deliberate non-secret `.env.example` values.
- Type consistency: `BindPaidOrder`, `ErrOrderOwnershipConflict`, `printerSelectionPath`, `parsePrinterSelection`, and `printSummary` have one signature throughout the plan.
