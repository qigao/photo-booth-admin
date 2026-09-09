# MQTT orders and S3 photos

Orders replaces the old event Bookings UI. Order photos replaces Booth models and groups photo references by order. The list includes order ID, authenticated machine ID/serial, expected/available photo counts, reported payment amount/currency and paid time. Open **Order & photos** for modal details. Device Data links to its filtered orders. Lists default to real device data; simulation stays separate. Dates use Asia/Shanghai. CSV exports the current filtered page (50 rows maximum).

Legacy bookings remain in SQLite for explicit legacy import/history compatibility; they are not converted into machine orders. Browser order creation is disabled (POST /bookings returns 405). Registered device model choices remain available to device management.

## MQTT contract

Publish to `v1/{workspaceId}/devices/{deviceId}/events` using the existing authenticated MQTT connection. Machine and workspace IDs are taken from that connection; clients cannot override them in the payload.

```json
{
  "v": 1,
  "id": "11111111-1111-4111-a111-111111111111",
  "type": "order",
  "orderId": "22222222-2222-4222-a222-222222222222",
  "transactionId": "33333333-3333-4333-a333-333333333333",
  "amountMinor": 2500,
  "currency": "CNY",
  "paidAt": 1788832800000,
  "photoCount": 2,
  "photos": []
}
```

IDs are UUIDv4. Payments are positive integer minor units, at most 100,000,000; currency is CNY/USD/EUR. `paidAt` is integer Unix milliseconds, at most five minutes ahead of the server. This reports a successful payment, not payment-provider reconciliation. Order ingestion records the same payment transaction used by Analytics and Device Data, so separate matching `payment` events do not double-count revenue. Refunds reference that payment transaction using the existing refund event.

`photoCount` is the expected count, from 0 to 20. `photos` is an ordered array of uploaded S3 object keys, never access keys or presigned URLs. Each key must start with `{workspaceId}/{deviceId}/{orderId}/`; suffixes use ASCII letters, digits, spaces, underscore, hyphen, dot and slash. Empty, dot and dot-dot path segments are rejected; keys are at most 512 characters. The existing 4096-byte event payload limit still applies.

After uploads complete, republish the same immutable order/payment/count fields with a new event `id` and an extended photo array. Existing photo positions cannot change. Older prefix snapshots are ignored. Message retries, order updates and payment insertion commit atomically. One payment transaction belongs to at most one order. Uploading objects itself remains the machine/storage client's responsibility.

## Private RustFS access

The verified deployment is `https://files.my-photo.xyz`, an S3-compatible RustFS endpoint behind HTTPS; its console is separate. Configure the backend:

```text
FRAME_S3_ENDPOINT=https://files.my-photo.xyz
FRAME_S3_FORCE_PATH_STYLE=true
FRAME_PHOTO_BUCKET=picimpact-test
AWS_REGION=us-east-1
AWS_ACCESS_KEY_ID=<restricted access key>
AWS_SECRET_ACCESS_KEY=<restricted secret>
```

For AWS S3, omit the endpoint and force-path-style setting. Production credentials belong in the deployment secret manager or standard AWS credential provider. This workspace uses ignored `data/s3.env` with user-only filesystem access; run `node --env-file=data/s3.env dist/server.js` after building. It contains a dedicated read-only credential scoped to the local workspace's photo prefix, not the storage administrator key. Additional workspaces require appropriate scoped storage permissions.

The authenticated `/bookings/:orderId/photos/:index` route verifies workspace membership and order ownership, then creates a 60-second signed GetObject URL with attachment disposition. Photo URLs are generated on demand, not stored in records or traffic logs. Responses use no-store and no-referrer. Without S3 configuration, the modal shows object references and an explicit unavailable message. Signing does not prove an object exists; missing/removed objects still return S3 errors.

Implementation follows [AWS SDK presigning](https://docs.aws.amazon.com/AWSJavaScriptSDK/v3/latest/Package/-aws-sdk-s3-request-presigner/) and [RustFS S3 compatibility](https://docs.rustfs.com/en/developer/sdk).

## Simulation and verification

With the local broker running, `npm run orders:simulate -- admin@example.com` provisions a dedicated demo machine and sends three repeatable order snapshots over MQTT, including late photo completion. Open `/bookings?source=simulation` or `/photos?source=simulation`. The command generates photo references; it does not grant upload permission or upload objects. Six labeled SVG demo objects were separately uploaded under those order-owned paths in the configured bucket for this integration check.

Automated coverage includes MQTT ingestion, payment dedupe, conflicting/late photo snapshots, malformed keys, tenant isolation, modal navigation, photo-only CSV, pagination, persistence and path-style signing. Live checks confirmed signed download 200, unsigned photo access 403, scoped credential writes 403 and foreign-prefix reads 403. Browser visual/keyboard verification remains pending because no browser is connected.
