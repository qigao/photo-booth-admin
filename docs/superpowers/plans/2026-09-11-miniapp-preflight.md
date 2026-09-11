# Mini-program configuration preflight implementation plan

**Goal:** Provide a read-only, secret-safe command to identify configuration gaps before native device testing.
**Architecture:** A pure report builder validates explicit server/client/photo origins and existing login adapter configuration; a CLI prints JSON and exits1 for missing/invalid configuration. It does not connect to providers, migrate databases, upload packages or certify release readiness.
**Tech Stack:** Existing TypeScript, Node URL parser, configuredMiniappAuth, Node tests. No new dependencies.
**Spec:** docs/mini-programs.md native acceptance boundaries; Issue125.

## Constraints

Only public origins and fixed diagnostic text appear in reports. Never echo raw invalid values or caught errors. Credentials remain in local server environment files. Configuration validity cannot establish native login, platform registration or release acceptance.

## Task: configuration report and operator workflow

Files: src/miniapp-preflight.ts, src/miniapp-preflight-cli.ts, test/miniapp-preflight.test.ts, package.json, docs/mini-programs.md, miniapp/README.md.

Interface: miniappPreflight(env:NodeJS.ProcessEnv) returns {configurationValid:boolean,releaseVerified:false,checks:{id:string,ok:boolean,message:string}[],domains:{request:string[],photos:string[]},manualChecks:string[]}.

- [x] Write failing tests: empty config fails; canonical matching HTTPS origins plus both adapters succeeds; URL credentials/path/localhost and placeholder AppIDs fail without echoing values; mismatched client/server origins fail; CLI exits1 and never prints secrets.
- [x] Implement URL validation using new URL, disallow credentials/query/fragment/non-root path and local addresses; use existing configuredMiniappAuth({env}).configured for key parsing; report fixed messages only. FRAME_MINIAPP_PHOTO_ORIGIN explicitly names the actual signed-photo origin, which may differ from the S3 API endpoint.
- [x] Add npm miniapp:preflight and document env-file invocation with server variables confined to server process. Include native acceptance matrix with result/evidence fields and exact claim/payment/print/link scenarios.
- [x] Run focused tests, root typecheck/full backend; exercise unconfigured CLI against local environment with redacted output. Push same PR124 and update Issue125; verify CI before reporting completion.

Verification:371 backend tests passed; typecheck and server build passed. Existing local server environment produces the expected exit1 with no credential output. GitHub CI outcome is tracked in Issue125 and PR124. Native credentials/device acceptance remain pending.
