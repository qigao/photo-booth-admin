# Responsive Admin Workspaces Implementation Plan

> Spec: the platform-admin, responsive-layout, modal-editing, configuration-tab, navigation-contrast, list/detail separation, audit-filter, and demo-data requirements in the 2026-09-14 user review.

**Goal:** Make the admin UI task-oriented and responsive while preserving platform/operator boundaries and provide repeatable demo data for realistic review.

**Architecture:** Keep list views as the stable page context, move editing and record details into accessible native dialogs, and use the existing APG-compatible `WorkspaceTabs` component for complex workspaces. Treat an operator choice made by a platform administrator as a data-scope filter, never as the signed-in identity. Add an explicit, guarded Go demo seeder that upserts deterministic records into the configured application database.

**Tech stack:** React 18, TypeScript, native `<dialog>`, CSS media queries, Playwright, Go/GORM, PostgreSQL/SQLite tests.

---

### Task 1: Lock the UX contract with failing tests

**Files:**
- Modify: `test/ui-refactor.playwright.mjs`
- Add: `web-backend/internal/database/demo_seed_test.go`

Cover platform identity vs operator scope, configuration content tabs, retention-policy modal, compact audit filters with record details, 320/768/1024/1440 widths, navigation contrast/state, and guarded idempotent demo seeding.

### Task 2: Separate platform identity from operator scope

**Files:**
- Modify: `web-frontend/src/App.tsx`
- Modify: affected platform-scoped pages

Render an explicit platform workspace identity and label operator selectors as scoped data filters. Do not silently make the first operator appear to be the platform administrator's identity.

### Task 3: Refactor page/list/detail/edit interactions

**Files:**
- Modify: `web-frontend/src/PhotoDeliveryPage.tsx`
- Modify: `web-frontend/src/AuditPage.tsx`
- Modify: `web-frontend/src/ConfigurationPage.tsx`

Replace the inline retention editor with a modal, make audit filters compact/collapsible and audit rows open record details, and divide configuration drafts/deployments/versions/payment settings into accessible tabs.

### Task 4: Improve responsive layout and navigation readability

**Files:**
- Modify: `web-frontend/src/styles.css`
- Modify: `web-frontend/src/App.tsx`

Create clear sidebar hierarchy and selected/hover/focus states, improve tablet/mobile navigation behavior, and ensure lists, toolbars, tabs, dialogs, and detail views fit without viewport overflow.

### Task 5: Add safe deterministic demo data

**Files:**
- Add: `web-backend/internal/database/demo_seed.go`
- Add: `web-backend/cmd/seed-demo/main.go`
- Modify: `package.json`
- Modify: `web-backend/README.md`

Require an explicit confirmation flag, use the configured `DATABASE_URL`, upsert deterministic operator/device/order/operation/service/supply/audit records, print a summary, and make repeated runs safe.

### Task 6: Verify the integrated result

Run frontend unit tests, backend seed tests, Playwright role/UI review at all target widths, frontend production build, and repository tests. Inspect generated screenshots before reporting completion.
