# Delivery and settlements business workflow refactor

> **For agentic workers:** Use superpowers:subagent-driven-development to implement and review these independently testable tasks.

**Goal:** Make photo delivery and settlements usable operational workspaces with focused views, filters and bounded pagination.
**Architecture:** Keep Express/EJS/Alpine and existing domain operations. Add read projections and query-state handling; preserve authoritative cleanup and accounting checks.
**Tech Stack:** TypeScript, Express, SQLite, EJS, Alpine.js, existing CSS/daisyUI.
**Spec:** Latest user request in this conversation: refactor photo-delivery and settlements according to business needs including pagination. This plan records the resulting design.

## Global constraints
- All mutations require modal confirmation/forms, existing CSRF, role and historical location authorization.
- No real payments, settlement execution, publishing, schema reset, or destructive cleanup of existing data.
- Full-period finance totals and bill eligibility never depend on UI pagination.
- Sources and currencies remain isolated; financial evidence and independent receipt verification remain unchanged.
- Preserve the existing feature worktree and PR; never touch the user's modified original admin worktree.
- Existing style, compact headers, responsive tables/cards and accessible modal focus behavior; no new dependencies.
- Query parameters must be validated; navigation, detail links and successful mutations preserve relevant filters and page. Changing filters resets page.

## Task 1: Photo delivery operational list
Files: src/photo-delivery.ts, src/photo-delivery-admin-routes.ts, views/photo-delivery/*, delivery-specific tests.
- [x] Add meaningful tests for scoped search/status filtering, pagination boundaries, stable ordering and context-preserving detail/actions.
- [x] Replace retention-only card wall with a compact searchable collection table/list. Search order/device identity; filter retention state (all, eligible, held, pending cleanup, retained/deleted as supported by actual domain). Clearly show collection state, retained photo count and due/hold reason.
- [x] Support authorized share-only users without granting delete capability; per-row operations remain permission scoped. Use a separate read projection if required, never loosen cleanup authorization.
- [x] Server-render bounded pages with total, current page, previous/next and page sizes 10/25/50 (default 25). Reject invalid input deterministically.
- [x] Move policy and collection management details/claims into modal or focused detail workflow; claims require bounded pagination too, preserving revoke authorization independently of paginated results. Secrets remain one-time only.
- [x] Preserve existing cleanup revision/hold/legal exclusion behavior and image deletion semantics.
- [x] Run delivery domain/HTTP and relevant browser tests; report commands/results and files, no commit.

## Task 2: Settlements focused workspaces
Files: src/settlement-routes.ts, src/settlements.ts (read model only), views/settlements/*, settlement-specific tests. Cases read model only if necessary.
- [x] Add tests for filtered paginated bills/differences/cases, context-preserving modal actions and full-range totals unchanged by page.
- [x] Replace vertically stacked business sections with navigation for Bills (default), Reconciliation and Cases; compact full-range financial summary and focused primary action per view.
- [x] Add bill status and case status filters, independent deterministic pagination, total/current page and page sizes 10/25/50 (default 25). Bound rendered differences/report locations too, or put location report into its own paginated view.
- [x] Existing rule, bill, case, payment/receipt/adjustment modals remain. Opening a reconciliation case must use a modal rather than inline mutation.
- [x] Preserve all validated query context on view switches, modal links/back and POST redirects; reset relevant pages when filters change. No open redirects; use explicit known query keys.
- [x] Do not change domain reconciliation/rules/case list defaults used for financial gating; separate UI projection pagination where needed.
- [x] Run settlement domain/HTTP and relevant browser tests; report commands/results and files, no commit.

## Task 3: Integration, review and tracking
Files: src/styles.css if shared style needed, docs, GitHub issue and existing PR #124.
- [x] Review both tasks against spec and code quality, resolve defects.
- [x] Verify build, backend suite and relevant/full browser suite; inspect desktop/mobile rendering using local Chrome.
- [x] Update docs and GitHub issue/PR with real validation evidence; commit/push authorized changes and inspect CI.

## Verification record

Build/typecheck,381 backend tests and38 Chrome browser tests passed. Full task and integration reviews found no remaining Critical/Important issues. Initial pilot test assumptions were updated for the reconciliation tab and query-bearing bill redirects; financial assertions remain intact. Mobile dock overlap fixed with safe-area bottom spacing. GitHub issue126 and existing draft PR124 track this change; final CI results are recorded on the PR.

Live verification discovered an unhandled ECONNRESET after rejected WebSocket upgrades. A minimal reject-path socket error handler preserves authentication/origin/limits; a subprocess real-socket regression failed before and passed after the fix. Focused runtime8/8 and full backend381/381 plus rebuild passed; focused review approved.
