# Customer-linked albums and configurable printing

User scope (2026-09-11): device/payment operations use MQTT, referencing PicImpact/backend. Web settings choose immediate printing after confirmed payment or deferred printing after upload and customer selection. Provide a working mobile web demonstrator and reusable backend routes. The dual-platform client, verified login adapters and persistent accounts are now implemented in the same PR; see [mini-programs.md](mini-programs.md) for configuration and remaining native acceptance/release steps. Payments stay dealer-owned Alipay/WeChat Pay/PayPal simulation.

## Invariants

- Per-device web settings: mode immediate/deferred, copies, printer enabled. Snapshot mode/copies/operator when the order is first ingested; settings never rewrite sold orders. Old orders retain immediate behavior.
- Immediate confirmation uses the existing durable print job; deferred confirmation creates no executable attempt until a customer has claimed the album, all reported photo keys are present, and selects an enabled same-dealer printer by its QR code.
- Customer sessions are separate opaque, hashed and expiring tokens backed by permanent customer accounts. Album association uses a short-lived single-use random QR claim, issued only by an authorized operator. GET/preview does not consume a claim. Explicit POST associates it atomically with one customer. Printer QR selects a target, never grants an album or payment entitlement.
- Customer can view associated S3 albums and request simulated Alipay/WeChat/PayPal payment. Read the immutable stored order amount/currency and dealer merchant on the backend; payment requests cannot override them. When a pricing package exists, the reported order must match it. Unconfigured demonstration orders retain their simulated MQTT order amount; this is not a real payment pricing authority. Payment requests enter a durable queue and are processed by the Go payment transition. Confirmed provider/simulation state is delivered to the source camera through the canonical `picimpact.payment.v1` `payment_update` envelope; device reports never confirm funds.
- Reuse existing PrintJobStore attempts, result sequencing, refund holds, remaining-copy accounting and unknown-result querying. Target printer is a separate field from source booth. The target ownership epoch and location are captured and rechecked. Same-dealer printing only; cross-dealer settlement is outside scope.
- A customer print request is idempotent and consumes one initial print entitlement. Another scan cannot create duplicate attempts; partial/failed/unknown recovery remains an authorized admin workflow. Refund hold, deletion, incomplete photos, disabled/transferred printer and insufficient payment prevent dispatch.
- Print material endpoints require the actual target device credential or active simulation lease. Private photo keys/signatures and MQTT credentials never appear in public QR data. Recheck authorization after async S3 reads/signing. Retain source attribution and no real-money claims.
- Reference principles: PicImpact backend/internal/services/mqttprotocol/topics.go (device identity-derived scope), backend/internal/api/print_fulfillment.go (manifest, target, correlation and durable outbox), backend/internal/api/payment.go (server-authoritative payment). Keep admin's existing versioned wire format; reference does not mean pretend protocol compatibility.

## Implementation plan

- [x] Domain: migration29, CustomerPrintStore, immutable mode snapshots, customer claims/payments, PrintJobStore deferred release/target routing and material authorization. Tests cover ownership, replay, frozen settings, amount/provider binding, refunds/deletion, target receipts and legacy behavior.
- [x] MQTT: durable payment request queue processed by Go, reauthorized before the transaction, and delivered through the canonical camera command topic with `payment_update`; canonical device application/failure results close the outbox idempotently. Actual broker integration tests ensure device reports cannot create trusted payment state and replay produces one payment/job.
- [x] UI/HTTP: native modal print settings and QR issuance from device/order pages; mobile customer session, album claim, gallery/payment, printer QR and purchased-album selection. CSRF/origin/rate limits, scoped reads and accessible responsive dialogs. qrcode 1.5.4 creates local SVG QR codes.
- [x] Verification: backend/build/full-browser, actual mobile browser flow, independent review and migration rehearsal. Issue/PR based directly on main; track native acceptance and publishing explicitly. No PicImpact business files are modified.

## Domain contract for integration

`store.customerPrint` exposes:
- `settings(actor, deviceId)` -> {mode, copies, enabledPrinter, revision}
- `saveSettings(actor, deviceId, {mode,copies,enabledPrinter,expectedRevision})`
- `issueAlbumClaim(actor, orderId)` -> {token,expiresAt}
- `issuePrinterCode(actor, deviceId)` -> {token}; `printer(token)` -> {deviceId,workspaceId,name,locationName}
- `createCustomer()` -> {token,csrf,id,expiresAt}; `customer(token)` -> {id,csrf,expiresAt}|null; `revokeCustomer(token)`
- `claimAlbum(customerId, token)` -> {workspaceId,orderId}; `albums(customerId, printerToken?)` -> album summaries; `album(customerId,orderId)` -> {orderId,workspaceId,deviceId,deviceName,mode,amountMinor,currency,photoCount,availablePhotos,paid,ready,printState,paymentStatus}
- `photo(customerId,orderId,index)` -> {key}
- `requestPayment(customerId, orderId, provider, requestKey)` -> {id,status}; `requestAutomationPayment(actor,orderId,{requestKey,provider?})` -> {id,status}; `requestDevicePayment(device,orderId,provider,requestKey,source)` -> {id,status}
- `pendingPayments()` -> {id}[]; `processPayment(id)` -> void (trusted runtime only)
- `requestPrint(customerId,orderId,printerToken,requestKey,photoIndex?)` -> print attempt; omit `photoIndex` for the full album, or provide the zero-based photo index for a single photo
- `printMaterials(device,source,orderId,attemptId)` -> {key,index}[] (target/epoch/attempt/entitlement rechecked)

Public web route names begin `/customer`; device material route `/device-print/:orderId/:attemptId/materials`. The root integration installs customer routes BEFORE installAuth and admin settings routes AFTER installAuth. Root owns app.ts/store.ts/print-jobs.ts/order-workflows.ts/database.ts; UI task owns new routes/views/client plus device/order entry links; MQTT task owns devices/runtime.ts/devices/telemetry.ts/simulation-daemon.ts and broker tests.


## Customer and device integration

The mobile browser entry `/customer` creates an independent customer session; it does not reuse an administrator account. The native WeChat and Alipay clients use verified platform login and permanent customer accounts. Browser sessions last seven days; use the explicit account-link workflow while the cookie is available to retain historical albums through a platform identity. Losing an unlinked anonymous cookie does not prove album ownership. A browser cookie never authenticates the native Bearer API.

1. An authorized operator opens an order's customer album QR modal. The customer follows `/customer/claim/:token` and explicitly associates the album. Merely viewing the link does not consume it.
2. The album page shows private photos and the order's amount. Its payment modal selects Alipay, WeChat Pay or PayPal. These channels remain simulated. Prices and merchant attribution are read on the backend; the form submits only the provider and an idempotency key.
3. For deferred orders, the customer follows `/customer/printer/:token`, selects a purchased, fully uploaded album and confirms printing. The printer code identifies a destination only. It cannot disclose other customers' photos or grant a purchased album.
4. The selected printer receives `print.execute` through its existing authenticated MQTT commands topic. Deferred commands include a relative `manifestPath`. A device fetches that path using HTTP Basic authentication with its device ID and current credential (or active simulator lease). Production transport must use HTTPS. The response contains short-lived private S3 URLs; neither the QR nor the MQTT command carries a broker password or permanent S3 credential.
5. The printer reports progress/results using the existing operation ID and monotonic sequence. Backend state distinguishes command dispatch, unknown outcomes, partial output and confirmed success. A second customer scan cannot issue another initial attempt; authorized recovery uses the existing remaining-copy workflow.

### Payment uplink/downlink

The customer browser or miniapp sends only `requestKey` to the Go HTTP API at
`/api/v1/customer/albums/:id/payment`. It does not publish MQTT messages and
cannot provide an amount, currency, merchant, transaction ID or trusted result.
The request is persisted as `pending`; a duplicate key replays the same request
and a conflicting order/provider binding is rejected.

For deferred printing, the printer request uses `orderId`, `requestKey`, and an
optional zero-based `photoIndex` at `/api/v1/customer/printers/:token/print`.
Omit `photoIndex` to queue every photo in the album; provide it to queue only
that photo. The request binds the queued print job(s) to the scanned printer.

After a verified provider callback, or an explicitly labelled backend simulation,
the Go payment transition writes the authoritative payment state and publishes
the device notification using the canonical PicImpact command topic:
`{domain}/groups/{group}/devices/{device}/camera/command`.
The downlink uses the `picimpact.payment.v1` envelope and the durable outbox:

```json
{
  "schema": "picimpact.payment.v1",
  "kind": "event",
  "type": "payment_update",
  "message_id": "payment:payment-1:success",
  "operation_id": "payment:payment-1",
  "correlation_id": "order-1",
  "causation_id": "provider:wechat:transaction-1",
  "aggregate_id": "payment-1",
  "generation": "payment-v1",
  "aggregate_sequence": 1,
  "payload": {
    "payment_id": "payment-1",
    "order_id": "order-1",
    "status": "success",
    "amount": 12.5,
    "provider": "wechat",
    "transaction_id": "transaction-1"
  }
}
```

The device reports application/failed results back through the canonical event
topic `{domain}/service/{client}/camera/event` (or `trident/event`) using the
`picimpact.device.v2` event envelope. `payment.complete.applied` and
`payment.failed` carry the command `causation_id` and result `message_id`; the
backend checks both against the outbox and closes the command exactly once.
Device reports never create money or confirm a payment on their own. The old
Node topics `v1/{workspace}/devices/{device}/events|commands` and the former
`v1/internal/payment/events` bridge are not part of this upgrade and remain
rejected.

### Integration still required for a real mini-program

- Configure real WeChat/Alipay AppIDs and server credentials; validate the implemented login, linking, scan/navigation and gallery flows in both developer tools and on physical devices, then complete platform review/release.
- Real dealer-specific payment adapters, verified callbacks and refund reconciliation. The current implementation moves no real funds.
- Physical printer manifest consumption and idempotent durable receipts; validate partial prints, paper accounting and unknown outcomes with actual firmware.

These are integration boundaries, not substitutes for the working simulated browser/MQTT flow. Cross-dealer print settlement is outside this version.


## Initial web/MQTT verification (2026-09-11)

- Backend: 349 tests passed, including actual MQTT payment queue processing, target custody receipt admission and distinct-device deferred printing through the background simulator.
- Browser: 35 tests passed in Chrome, including mobile claim/gallery/payment/print flow, native dialog keyboard handling, CSRF, session isolation and asynchronous credential revocation.
- Build, TypeScript and diff checks passed. Independent review found and verified fixes for simulator manifest rejection and expired-session capacity exhaustion.
- SQLite migration 28 to 29 rehearsed against a verified backup: all 71 pre-existing business tables retain their original data; integrity and foreign-key checks pass. Historical orders keep immediate behavior and unknown print quantities.
- The printer simulator validates and persists the manifest identity but does not fetch S3 material or operate hardware; it reports explicitly simulated outcomes. Private S3 material signing/authorization is covered separately by HTTP tests. Native provider/device acceptance, real payment adapters and physical printing remain integration work above. Current expanded verification is recorded in [mini-programs.md](mini-programs.md).
