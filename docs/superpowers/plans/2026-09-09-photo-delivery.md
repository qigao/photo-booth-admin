# Customer photo delivery implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development. Existing isolated admin-dealer worktree, feat/dealer-photo-delivery based on PR57.

**Goal:** Implement #46 customer order-only photo collection access and explicit retention cleanup.
**Architecture:** PhotoDeliveryStore owns hashed random claims, workspace policy and order holds; existing OrderStore tombstones remain deletion authority. Public routes run before login middleware with bearer token authorization before and after asynchronous storage work. Admin forms stay modal and collection cards/viewer stay intact.
**Tech Stack:** Existing TS/Express/EJS/SQLite/Sharp/S3 SDK, no new dependency.
**Spec:** #46 under #38: exclusive anonymous claim links, short on-demand signing, separate view/download/share/delete, safe audit, retention preview/holds/retry/tombstones, actual deletion boundaries and expiry/revoke/guess/scope/failure tests.

## Constraints

- User creation remains direct independent accounts, no invitation onboarding. Customer claim does not create an account.
- 32 random bytes base64url claim secret, SHA256 digest only in DB. Secret returned once on create, never listed/audited/logged. Single immutable workspace/order/location/source scope; no order ID supplied in public URL apart from bound token. Invalid/revoked/expired claims uniformly404. Tokens do not expose device identity or payment info to visitors.
- Claim grants view, optional download. Issuer must have photo.share+photo.view and photo.download when enabled; public access rechecks current issuer permissions at original order location. Credential-free issuer identity only. Disabled grant, pending/deleted collection, expiry and revocation block new previews/signing. Rate limit public requests by request IP plus existing bounded store limit facilities, not raw token keys.
- Policy defaults: claimTTLSeconds86400 (60..2592000), signedTTLSeconds60 (15..900), retentionDays null disabled or1..3650. Policy editing requires whole-workspace photo.delete. HTTP storage timeout env FRAME_PHOTO_HTTP_TIMEOUT_MS default15000 range1000..120000, separate from user policies. Retention begins order receivedAt, not untrusted payment clock. Policy optimistic revision prevents stale cleanup confirmation. All automatic expiry deletion is opt-in via explicit cleanup modal; no background destructive default.
- Policy preview includes source filter, dueAt, held state, pending/deleted state and exclusion reason, bounded50rows. Per-order hold/unhold requires photo.delete at original location and reason; pending deletion cannot be rescued by hold. Cleanup rechecks current policy revision, deadline and hold atomically with collection tombstone initiation. Pending cleanup retries resume existing photo tombstones even if retention was later disabled, explicitly shown in UI. No broad bucket listing/deletion.
- Public page uses safe generic title and collection modal with thumbnails/preview/next/previous; same-origin local assets, no external image/QR service. Link satisfies exclusive link OR QR requirement. Public responses no-store/no-referrer/nosniff, sandbox previews for SVG, authorization before and after async reads/signs. Existing signed URLs may work until remaining signed TTL; revoke cannot recall an issued S3 URL.
- S3 deletion removes current object only. Versions/backups outside scope and explicitly displayed unverified until actual storage inspection. Thumbnail memory cache evicted when deletion starts; in-flight generation cannot repopulate invalidated cache. Requests reauthorize regardless cache. Original/S3 removal does not claim version or backup erasure.

## Task1 core

Own src/photo-delivery.ts, migration21 src/database.ts, test/photo-delivery.test.ts, test/schema-fixtures.ts. Constructor PhotoDeliveryStore(db,orders:OrderStore,authorize,audit). APIs policy(workspaceId); setPolicy(actor,{revision,claimTTLSeconds,signedTTLSeconds,retentionDays}); issue(actor,orderId,{download:boolean,ttlSeconds?:number},now?) returns {token,claim}; list(actor,orderId,now?) sanitized claims; revoke(actor,id); resolve(token,operation:'view'|'download',now?) returns {claim,order,policy}; hold(actor,orderId,held:boolean,reason); preview(actor,scope,source,now?) returns {policy,rows}; beginCleanup(actor,orderId,revision,now?) returns Order with pending tombstones. Exact exported type contracts sent root/UI early. beginCleanup owns tx and calls root-provided orders.beginCollectionDeleteInTransaction(actor,orderId); no nested transaction. Add optional recordAccess(claim,index,operation) audit with nonsecret claim.id/orderId only. Transactions couple mutation/audit.

- [ ] Write focused red tests for claim expiry/revocation/digest-only/single-order/permission/source/history, policy ranges/conflicts, retained/excluded deadline, pending cleanup retries and audit rollback.
- [ ] Implement and run focused tests/typecheck. No commit before root integration/review.

## Task2 admin UI

Own src/photo-delivery-admin-routes.ts, views/photo-delivery/admin.ejs, test/photo-delivery-http.test.ts. Export installPhotoDeliveryAdminRoutes(app,store,cleanup: async(actor,orderId,revision)=>Order|void). GET /photo-delivery and /bookings/:orderId/delivery; mutations policy/claims/revoke/hold/cleanup all native modals. Secret link displayed once in immediate response dialog, copied manually (no external message). Relative claim links rendered against configured trusted origin or location.origin client-side, never request Host. New token uses POST response no-store. Claim creation form view/download choice explicit. Listing no rawtoken. Policy scopes, deadline/hold/retry preview. Preserve collection card/viewer navigation; root adds links.

- [ ] Tests GET/POST scopes, CSRF, duplicate/structured fields, escaped labels, token not listed, stale policy cleanup, hold errors, modal output and no auto cleanup.
- [ ] Implement typed forms, readable grouping, run focused tests/typecheck.

## Task3 public/storage integration (root)

Create src/photo-claim-routes.ts, views/photo-delivery/claim.ejs, public claim client if needed. Modify src/app.ts before installAuth and store wiring, orders.ts nonnested tombstone helper, thumbnails.ts invalidation with generation guard, order-routes.ts shared thumbnail cache and access audit+policyTTL, order-photos.ts optional signing TTL and configurable bounded timeout. Install public handlers before auth; never exempt arbitrary /bookings routes. Public rate limit before token lookup. Generic fail responses and no raw payload logging.

- [ ] Red tests real HTTP anonymous collection/download/thumbnail, wrong index, guessed tokens rate limited, revoke/delete/permission change during paused async read or signing, no signed URL in audit, independent TTL/timeout settings.
- [ ] Implement integration; run full test/build, focused simulator/HTTP unaffected.

## Task4 delivery

- [ ] Independent review, fix findings, full verification. Backupv20/rehearsev21 preserving original columns and integrity/FK, update local only after verified build.
- [ ] Inspect actual existing S3 capabilities with read-only metadata if permitted creds available; use only existing isolated demo collection for requested demo. No destruction of user photos. Actual physical/backend/browser gates remain separately open.
- [ ] Document expiry/deletion boundaries and recovery, staged secret scan, commit/push/draft PR based on PR57, update #46/#38. No merge; full goal remains active.
