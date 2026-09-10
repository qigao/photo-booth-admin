# Customer photo delivery and retention

Tracks #46 under #38, stacked on configuration PR57.

Existing order cards and collection viewers remain available. Photo delivery links open `/bookings/:orderId/delivery`; `/photo-delivery` provides retention policy and paginated cleanup preview. Creating links, revoking links, setting holds, editing policy and confirming cleanup use native modal dialogs. Existing single-photo and collection deletion confirmations also use modal dialogs.

## Customer access

A claim link grants anonymous access to one collection without creating a customer account. Its secret is 32 random bytes encoded as base64url; only a SHA-256 digest is stored. The secret is shown once when created and is never listed, audited or logged. Each order supports up to 20 unexpired, unrevoked links; active claims appear first so every active link can be revoked. Lost links can be revoked and replaced. No external message or QR service is used; share the exclusive link with its intended recipient.

The issuer needs photo.share and photo.view, plus photo.download to permit downloads. Public requests recheck the issuer's current permissions at the original order location and the claim's immutable order/source binding. An expired/revoked claim, disabled issuer, withdrawn grant or pending/deleted collection cannot authorize new access. Preview-only claims do not grant the download endpoint; this cannot prevent someone saving images already displayed in their browser.

Public routes have no-store, no-referrer, nosniff and noindex headers. They return generic unavailable responses and rate limit requests to 240 per minute per Express request IP. The current server has no implicit forwarded-IP trust; a production reverse proxy must be explicitly configured and verified under #49 rather than trusting arbitrary client headers. No customer machine identifiers, payment details, audit records or object keys appear on the public collection page. Reads and signatures reauthorize after asynchronous work. Preview responses sandbox SVG content; thumbnails use bounded rasterization.

## Independent lifetime controls

| Setting | Default | Bounds | Scope |
| --- | --- | --- | --- |
| Claim link lifetime | 86400 seconds | 60–2592000 seconds | Workspace default, optional bounded value when issuing |
| S3 signed download lifetime | 60 seconds | 15–900 seconds | Workspace policy, applied on demand after authorization |
| Photo retention | Disabled | 1–3650 days when enabled | Days since server received the order |
| HTTP storage timeout | 15000 ms | 1000–120000 ms | Server `FRAME_PHOTO_HTTP_TIMEOUT_MS` |

These are separate controls. Claim revocation stops new signatures; an already issued S3 URL can remain usable until its own remaining TTL ends. Changing a policy does not retrospectively rewrite existing claims. The HTTP setting controls application S3 requests and response-body reads; it does not change RustFS server configuration. Policy editing requires whole-workspace photo.delete and uses an optimistic revision.

## Retention and deletion boundaries

Cleanup is explicitly confirmed per collection, with 50 rows per preview page, source selection, deadlines, exclusion reasons, holds and pending retry status. There is no automatic destructive job enabled by default. Confirmation rechecks the current policy revision, deadline, original location permission and hold in the same transaction that creates collection/photo tombstones. Holds exclude collections from retention cleanup; they cannot rescue deletion already started. A pending cleanup can be retried after policy disablement because its irreversible deletion intent already exists.

S3 failure or interrupted permission/audit persistence leaves tombstones pending and blocks access. A retry skips photos already marked deleted and resumes unfinished objects. MQTT replay cannot restore deleted collections. Direct manual photo deletion remains separately authorized by photo.delete; a retention hold protects against retention cleanup, not an explicitly confirmed manual deletion.

Deletion targets current object keys in the selected order only; it does not list/delete the bucket, remove historical S3 versions or erase backups. The shared bounded memory thumbnail cache is invalidated when deletion begins. Epochs captured at task admission stop both running and queued thumbnail generation from repopulating cache. Access reauthorization still applies to cached bytes. Already delivered browser images cannot be recalled.

Actual read-only inspection of the configured S3 principal returned AccessDenied (403) for both bucket versioning and lifecycle configuration. These capabilities remain unverified and are disclosed in the UI. No claim of historical-version or backup erasure is made.

## Verification and local deployment

203 tests pass, including 16 delivery/core/HTTP/cache tests. Strict TypeScript checks and production build pass. Tests cover hashed-only claims, expiry/revocation, single-order and original scope, disabled issuers, separate download permission, guess limiting, permission/revocation during asynchronous storage/signing, policy limits/conflicts, holds, pagination, transactional rollback, interrupted cleanup retries and queued cache invalidation. Independent review findings were fixed and rechecked.

An isolated v20→v21 migration preserved original columns in 56 business tables and passed SQLite integrity and foreign-key checks. Backup: `C:/projects/photo-booth/admin/data/backups/pre-photo-delivery-1788949610285.sqlite`. Rehearsal: `C:/projects/photo-booth/admin-dealer/data/recovery-check/photo-delivery-1788949610285.sqlite`. Local service was upgraded after verification; five authenticated pages and the anonymous collection were checked.

An existing simulated demo collection was used for actual configured-S3 thumbnail, preview and signed-download verification. The signature used 60 seconds. Revoked claims returned 404 while the previously issued URL retained its remaining lifetime. The test claim and administrative session were revoked; no existing photos were deleted and no link was sent externally. Demo management: `/bookings/22996071-c558-4e74-a613-092d5fe2bc00/delivery?source=simulation`.

For rollback, stop writers, preserve current SQLite data and sidecars, restore the consistent backup to a separate path and run the v20 application against that database. Do not downgrade schema in place. Reconcile claims/holds/tombstones created since backup before any production rollback; never restore access to data whose deletion intent has already been committed.

Actual browser visual/keyboard/reflow verification remains unavailable (browser discovery returned no sessions). Production version/backup deletion boundaries and a production retention cleanup exercise remain open acceptance gates. This draft increment does not close #38 or imply merged/production acceptance.
