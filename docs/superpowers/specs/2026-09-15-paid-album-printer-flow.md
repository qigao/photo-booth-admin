# Paid Album Printer Flow

## Business reality

- Camera/device workflows upload every printable photo to the order album in MinIO before the customer prints.
- A verified payment-provider callback binds the paid order to the payer's customer account. A claim QR is not the ownership proof for new orders.
- The customer opens an already-owned album, scans a printer QR to select the physical printer, confirms the immutable order photo count and copy count, and submits the print request.
- The mini-program never uploads photos. It reads short-lived HTTPS URLs produced by the backend for existing MinIO objects.

## Required customer flow

1. The customer logs in with the current mini-program platform identity.
2. The home page lists orders bound to that identity by successful payment.
3. The customer opens an album and reviews the available MinIO-backed photos.
4. From that album, the customer chooses `扫码选择打印机`.
5. The scanner accepts only a printer QR for this flow and keeps the selected order ID.
6. The customer reviews printer name/location, photo count, and copies, then confirms once.
7. The backend binds the print job to the scanned printer and returns the queued state. Final state remains backend/MQTT owned.

## Ownership and security

- Only a provider-signed successful payment callback may use a payer subject to create customer ownership.
- The payer subject is interpreted under the payment account AppID. That AppID must exactly match the configured customer mini-program AppID for the provider.
- Binding is idempotent for the same provider identity and order.
- An order already owned by another customer is never reassigned. Payment settlement still completes and the conflict is recorded without exposing either identity.
- Login later reuses `(provider, appId, subject)` and therefore sees the previously bound order.
- A customer can print only an order already associated with their customer account, paid successfully, containing MinIO storage keys, and belonging to the scanned printer's tenant.
- Bearer sessions, signed photo URLs, idempotent print request keys, and MQTT-owned final print state remain unchanged.

## Compatibility boundaries

- Existing claim records and claim endpoints remain available for historical links during migration, but the mini-program does not present claim as its normal workflow.
- Existing simulated-payment backend contracts remain available for tests and rollback, but the mini-program does not initiate or describe simulated payment.
- Printing includes all printable items and the copy quantities already fixed by the order. This change does not add per-photo editing, upload, or copy controls.
- Account linking remains a separate explicit workflow.

## Acceptance criteria

- A new successful WeChat or Alipay payment with a verified payer subject and matching AppID creates/reuses a customer identity and associates the order.
- Replaying the same successful payment remains idempotent.
- AppID mismatch, missing payer subject, and ownership conflict never expose or reassign an album.
- Payment success is not rolled back by a permanent ownership conflict.
- The home and album pages describe paid-order ownership and MinIO-backed photo viewing, not claim-first or simulated-payment behavior.
- Printer scanning starts from one selected album; claim and account-link QR values are rejected by the printer scanner.
- The confirmation names the printer and exact order photo/copy totals before one print request is submitted.
- Backend tests, mini-program unit tests, type checking, both platform builds, and artifact checks pass.
