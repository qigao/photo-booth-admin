# MQTT orders and S3 photos

> **Legacy rollback runtime only.** New products do not publish these
> `v1/{workspace}/...` topics. Use the canonical Go MQTT contract in
> [`architecture/mqtt-upgrade-contract.md`](architecture/mqtt-upgrade-contract.md);
> the Go backend rejects legacy Node topics during the upgrade.

Orders replaces the old event Bookings UI. Order photos reuses the Booth models card grid, with a photo cover and machine/order information on each card. Open a card for full-size previews and photo actions. The list includes order ID, authenticated machine ID/serial, expected/available photo counts, reported payment amount/currency and paid time. Open **Order & photos** for modal details. Device Data links to its filtered orders. Lists default to real device data; simulation stays separate. Dates use Asia/Shanghai. CSV exports the current filtered page (50 rows maximum).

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

The authenticated download `/bookings/:orderId/photos/:index` route verifies workspace membership and order ownership, then creates a 60-second signed GetObject URL with attachment disposition. Photo URLs are generated on demand, not stored in records or traffic logs. Responses use no-store and no-referrer. Without S3 configuration, the modal shows object references and an explicit unavailable message. Signing does not prove an object exists; missing/removed objects still return S3 errors.

Implementation follows [AWS SDK presigning](https://docs.aws.amazon.com/AWSJavaScriptSDK/v3/latest/Package/-aws-sdk-s3-request-presigner/) and [RustFS S3 compatibility](https://docs.rustfs.com/en/developer/sdk).

## Simulation and verification

With the local broker running, `npm run orders:simulate -- admin@example.com` provisions a dedicated demo machine and sends three repeatable order snapshots over MQTT, including late photo completion. Open `/bookings?source=simulation` or `/photos?source=simulation`. The command generates photo references; it does not grant upload permission or upload objects. Six labeled SVG demo objects were separately uploaded under those order-owned paths in the configured bucket for this integration check.

Automated coverage includes MQTT ingestion, payment dedupe, conflicting/late photo snapshots, malformed keys, tenant isolation, modal navigation, photo-only CSV, pagination, persistence and path-style signing. Live checks confirmed signed download 200, unsigned photo access 403, scoped credential writes 403 and foreign-prefix reads 403. Browser visual/keyboard verification remains pending because no browser is connected.

## Preview and deletion

Cards use the first available photo as a cover; the order modal shows larger previews and downloads. Previews pass through an authenticated backend endpoint, use no-store/no-referrer, and limit content to image MIME types and 10 MiB. SVGs are served with a sandbox CSP that prevents active scripts. Read/delete storage calls have 15-second abort deadlines. Viewer accounts can view and download; only administrators see deletion controls.

Within the order modal, expand **Delete photo**, check the named-photo confirmation and submit. The operation removes the current S3 object and persists a deletion marker in SQLite. Order IDs, original expected photo counts and payment totals are preserved. Removed photo indices are never reused. MQTT retries/late snapshots do not restore deleted photos in the UI. Pending deletion immediately blocks new previews/downloads; if storage or final audit persistence fails, the pending state remains with a retry control. Requests and completed deletions are audited transactionally. Existing signed links expire within 60 seconds or stop working when storage deletion succeeds.

Deletion uses a separate credential with only `s3:DeleteObject` under the authorized workspace prefix:

```text
FRAME_S3_DELETE_ACCESS_KEY=<restricted delete access key>
FRAME_S3_DELETE_SECRET_KEY=<restricted delete secret>
```

The read-only credentials remain unchanged. No bucket deletion, upload, policy management or version-purge rights are granted. For versioned buckets, [S3 DeleteObject creates a delete marker](https://docs.aws.amazon.com/AmazonS3/latest/API/API_DeleteObject.html); historical versions follow the bucket retention policy. The UI does not offer undo or purge historical versions.

Live verification deleted one synthetic demo photo: preview was 200 before deletion, S3 read became 404, and backend preview/download became 410. Its order/payment records were unchanged. Remaining demo photos remain available for the gallery.

## Entire collections

One collection contains the photos reported for one order. Administrators can choose **Delete collection** on a photo card, then confirm inside the order modal. Deletion marks the collection and every known photo pending before contacting S3. It resumes unfinished objects after a failure and hides completed collections from the photo gallery; the Orders list and payment history remain intact. Collection tombstones reject late photo uploads/replayed MQTT snapshots, including for orders whose expected photos had not all arrived.

The action deletes all reported object references, not arbitrary unreported files under a bucket prefix. As with single-photo deletion, bucket version retention remains in force. Photos navigation is preserved and pagination resets to the first page after collection removal.

Three photographic demo collections are uploaded and available under Simulation; see [asset names and generation prompts](demo-photo-assets.md).

## Thumbnails and collection viewer

Cards and the modal thumbnail strip load a separate authenticated `/thumbnail` endpoint. The backend generates WebP images bounded to 640×480, preserves aspect ratio and orientation, and does not enlarge small images. These are independent thumbnail bytes, not original images resized by CSS. Generation follows [Sharp resize options](https://sharp.pixelplumbing.com/api-resize/).

Thumbnails use an in-process 60-second LRU cache capped at 128 entries/8 MiB. At most two conversions run concurrently with 16 total pending requests; input is bounded to 10 MiB/40 megapixels and conversion has a five-second timeout. XML-like images with external references and compressed SVG are rejected. Cache hits still enforce workspace and photo/collection tombstone checks. Browser responses remain no-store. Thumbnails are not uploaded to S3 and original photo objects are unchanged.

**View photos** opens the selected collection with one full-size photo at a time, Previous/Next buttons, a selectable thumbnail strip, and Zoom in/Fit image. Arrow keys switch photos except in forms; in the focused zoomed viewport they pan. Boundary buttons remain focusable. Original image requests occur only for the current selection. Order metadata is collapsed below the viewer; single-photo and collection deletion stay in the same modal. Pending deletion rows retain retry controls.

An additional three-photo simulated collection was uploaded and reported through MQTT to demonstrate navigation. Its local manifest is `data/demo-photos/viewer-collection.json`. Live PNG-to-WebP checks returned 640×480 thumbnails, with a 2.16 MB source reduced to about 28 KiB. The application has no connected browser for live interaction/visual verification.


### Album loading and session revocation

Opening a collection modal suppresses background card-cover requests until the modal closes. Only the selected full-size image gets a source URL; that image uses eager loading and high fetch priority. The normal card gallery resumes on close.

Thumbnail, original-preview and customer-photo endpoints share an unfinished read of the same S3 key. The shared reader admits at most16 distinct pending keys and removes entries on both success and failure. It does not retain original photo bytes after a read completes; the existing bounded thumbnail cache remains separate. Every route retains its own authorization checks. Admin original/thumbnail/download routes recheck the exact session after asynchronous storage work, so logout or workspace switching cannot release an in-flight response to the old session.

This reduces unnecessary transfers; it does not establish a fixed S3 latency bound. The local live-image acceptance environment uses FRAME_PHOTO_HTTP_TIMEOUT_MS=60000 after observed15-second timeouts on large PNGs. Actual image delivery still depends on the storage/network path.
