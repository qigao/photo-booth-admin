# Dual mini-program implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task.

**Goal:** Build WeChat and Alipay customer mini-programs sharing TypeScript pages and the existing order/album/payment/print backend, with persistent verified customer identity.

**Architecture:** Keep admin HTMX/Alpine and existing MQTT workflows. A Taro React TypeScript client builds separately for weapp/alipay. Server verifies platform login codes, maps (provider, appId, subject) to permanent customer accounts and issues independent opaque sessions. Mini-program JSON APIs use Bearer sessions; cookies never authenticate these APIs.

**Tech Stack:** Existing Node/Express/SQLite TypeScript; Taro + React + TypeScript client; official platform login adapters; simulated dealer-owned payment only.

**Spec:** This document extends docs/customer-printing.md and the user's accepted Taro/dual-platform design.

## Global constraints

- Never ship platform secrets, session keys, private signing keys or MQTT credentials in client builds or API errors/logs. Missing configured login adapters return503, no implicit mocked production identity.
- WeChat and Alipay identities are independent, names/phones are not automatic merge keys. Identity mapping includes provider and server-configured appId.
- Existing browser customers/albums survive migration; new sessions can expire/revoke without deleting permanent album ownership. Preserve original immutable orders and print entitlement.
- Platform payments remain simulated, backend confirms via existing internal MQTT queue. WeChat client selects wechat, Alipay selects alipay; no frontend simulation toggles or claims of real payment.
- Bearer JSON APIs reauthorize every request and after awaited provider/S3 work. No cookie fallback. Private photo endpoint proxy or signed URL must not leak to unauthorized sessions. HTTPS release API origin; no secrets in query paths.
- Account linking requires proof of both accounts and explicit confirmation by initiating account after the other logged-in account joins a short-lived, single-use linking ticket. Do not silently merge on QR scan/login. Merge transaction preserves album/claim/payment request ownership and revokes source sessions; conflicts fail closed.
- Platform apps must be independently built and documented for appId/domain configuration and development-tool preview/review. No actual upload/release without configured accounts and final reviewed package.
- Ruling: extend PR124 with a new tracked issue, avoiding a stacked PR; original admin worktree user's four modified source files stay untouched.

## Ownership and task interfaces

### Task 1: persistent identity domain / migration30
Owner: identity domain worker. Files src/customer-identity.ts, src/database.ts, necessary src/customer-print.ts session integration; test/customer-identity.test.ts. Root owns store/app wiring and migration fixtures.

Export CustomerIdentityStore(db). Methods:
- login(identity:{provider:'wechat'|'alipay',appId:string,subject:string}): {token,id,csrf,expiresAt,provider}; id is permanent customerId.
- session(token): {id,csrf,expiresAt,provider:'wechat'|'alipay'|null}|null; revoke(token).
- createLink(customerId): {id,token,expiresAt}; joinLink(customerId,token): {id,status}; link(customerId,id): {id,status,expiresAt,otherProviders:string[]}; confirmLink(customerId,id): {id,status}.
- Integration helper for CustomerPrintStore.createCustomer/customer/revoke/assertCustomer preserves legacy cookie contract and returns stable customerId; coordinate exact signature with root. Only authenticated active account IDs accepted for link mutations; JSON route session validates Bearer additionally.

- [x] Write regression for expired oldsession -> platformlogin sameaccount retainsalbums; crossprovider identity does not autojoin; token revoke; dualproof link confirm/replay/conflict/expiry preserve orders.
- [x] Run red tests, implement schema30/backfill/domain, run tests.

### Task 2: real platform login adapters
Owner: auth adapter worker. Files src/miniapp-auth.ts, test/miniapp-auth.test.ts; root owns package.json (send dependency request if needed).
Export type MiniappProvider='wechat'|'alipay'; type VerifiedMiniappIdentity={provider,appId,subject}; interface MiniappAuth {configured(provider):boolean; exchange(provider,code):Promise<VerifiedMiniappIdentity>}; function configuredMiniappAuth():MiniappAuth.
Env FRAME_WECHAT_APP_ID/FRAME_WECHAT_APP_SECRET; FRAME_ALIPAY_APP_ID/FRAME_ALIPAY_PRIVATE_KEY/FRAME_ALIPAY_PUBLIC_KEY (server only). Official fixed HTTPS endpoints, bounded response/timeouts, validate upstream status/error, code once/replay protection belongs root API. Alipay signed request and verified response via official SDK preferred. No mocked fallback; inject transport/adapters in tests. Validate codes not identity supplied by browser.
- [x] Read official primary docs/package source; add failing tests for error/malformed/timeout/no secret leakage; implement exchange and verify signed Alipay responses; run tests.

### Task 3: Taro client
Owner: miniapp worker. Own entire miniapp/ nested package (separate package-lock), root does not touch nested package. Taro React TS, pinned mutually compatible versions, separate dist/weapp and dist/alipay; typecheck plus both real builds.
Pages: home/login+myalbums, album detail/photos/payment, scan/claim confirmation, printer selection/print confirmation, account linking. Platform API adapter obtains login code (wx.login or my.getAuthCode); API URL build config. Logout removes only local token and revokes session; login restores permanent albums. Native previewImage, scanCode platform wrapper; no WebView wrapper around admin.
JSON API contract root implements under /api/customer:
- GET /config -> {providers:{wechat:boolean,alipay:boolean},paymentMode:'simulation'} (no secrets)
- POST /login {provider,code} -> {token,customerId,expiresAt,provider}
- GET /me -> {customerId,provider}; POST /logout ->204
- GET /albums?printerToken= -> {albums:[existing customerPrint album shape]}
- GET /albums/:id -> {album}; GET /albums/:id/photos/:index -> {url,expiresInSeconds:60} signedHTTPS URL scoped+rechecked
- POST /claims {token} -> {orderId}; GET /printers/:token -> {printer}; POST /printers/:token/print {orderId,requestKey} -> {attemptId,state}
- POST /albums/:id/payment {requestKey} -> {id,status}; provider from authenticated session (wechat/alipay)
- POST /links -> {id,token,expiresAt}; GET /links/:id -> {id,status,expiresAt,otherProviders:string[]}; POST /links/join {token} -> {id,status}; POST /links/:id/confirm -> {id,status}.
Error {error:{code:string,message:string}}, HTTP status meaningful. Authorization Bearer token header. No automatic retries of mutation with new requestKey. Handle401 by discarding token then askinglogin. GET refresh manual/poll bounded; never clear validbusinessstatus silently.
- [x] Implement platform/API helpers and meaningful TS unit tests for scan parsing, platformpayment, auth state; build pages and typecheck bothbuilds.

### Task 4: API integration/root verification
Root owns src/miniapp-routes.ts, src/store.ts, src/app.ts, test/miniapp-routes.test.ts, migration fixtures/recovery expected30, .github/workflows/ci.yml, root scripts/docs.
- [x] Write Bearer-only auth + login replay + async recheck + linking CSRF-less noncookie tests. Wire injectible MiniappAuth; JSON parsing sizebounded onprefix before adminauth.
- [x] Add migration29->30 preservation rehearsal and oldschema helpers. Run backend/build/browser and bothminiapp builds; separate independentreviews.
- [x] Update local service after verified backup; document native device validation and publishing as pending credentials.
- [x] Update Issue125 and PR124 with final scope; record CI acceptance in the live issue/PR checks.

## Execution ledger

- Baseline79ce3a1: prior customer web/MQTT implementation,349backend/35browser,CIgreen.
- Existing isolatedworktree admin-dealer clean onfeat/customer-print-modes. Originaladmin worktree staysuntouched.

- Ruling: add cookie+CSRF browser linking controls so existing guest albums can be explicitly bound to a verified platform account before losing the old cookie. Bearer API remains strictly platform-only.
- Identity review found cross-workspace identical order-ID merge ambiguity; now rejected before mutation with regression coverage.
- Login SDK audited: patched urllib4.9.1 override installed; server npm audit zero.
- Migration29→30 rehearsal preserved all77 existing business tables; schema/FK/integrity checks passed.

- Final independent review found no remaining blocking defects; focused backend19/client13 tests passed. Full backend368 and Chrome browser36 passed; migration30 and root build verified. Native provider/device acceptance and platform publishing remain pending credentials.

- Root independently reran miniapp:verify:13 tests, typecheck and both native builds passed. Local service now uses schema30; integrity/FK checks and login/customer/config HTTP smoke checks passed. Missing provider credentials correctly report both providers unavailable.

- CI npm10 reproduced an incomplete lockfile: ten optional peer dependency entries were missing. Regenerated the lock with npm10.9.8; a clean npm ci now succeeds. No direct dependency or application code changed.
