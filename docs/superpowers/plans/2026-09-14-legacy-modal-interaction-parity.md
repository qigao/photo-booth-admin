# Legacy Modal Interaction Parity Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restore the task-focused modal workflows from the legacy admin so secondary React pages remain scannable lists instead of permanent stacks of create, edit, detail, and confirmation forms.

**Architecture:** Keep overview, filters, summaries, and tables in normal page flow. Move transient create/edit/detail/review tasks into native `<dialog>` elements driven by the existing `useModalDialog` hook so focus trapping, Escape, and trigger restoration are consistent. Use one shared large-dialog modifier for JSON, evidence, and history content, and retain all existing Go API contracts.

**Tech Stack:** React 18, TypeScript 5.9, native HTML dialog, project CSS tokens, Node test runner, Playwright Core.

**Spec:** `docs/design.md`; interaction references are `legacy-node/views/operations/page.ejs`, `legacy-node/views/configuration/page.ejs`, `legacy-node/views/settlements/page.ejs`, `legacy-node/views/service/page.ejs`, and `legacy-node/views/supplies/*.ejs`.

## Global Constraints

- Preserve existing backend authorization, payloads, revisions, and HttpOnly-cookie authentication.
- Secondary pages keep browsing and filtering in flow; transient create, edit, detail, and confirmation tasks use modal dialogs.
- Every modal uses native `showModal()`, Escape close, focus containment, and trigger-focus restoration.
- Dialogs center within the desktop content workspace and within the full viewport below 900px.
- Long dialogs scroll internally and reflow without horizontal overflow at 320px.
- Every behavior change follows a failing Playwright test before production code.

---

### Task 1: Browser interaction contract

**Files:**
- Modify: `test/ui-refactor.playwright.mjs`

**Interfaces:**
- Consumes: mocked `/api/v1/operator/operations`, `/configuration`, and `/settlements` responses.
- Produces: regression coverage for modal presence, native modal state, workspace centering, Escape close, and focus restoration.

- [x] **Step 1: Add complete deterministic response fixtures**

Add one station, one work order, one configuration draft, and one settlement bill to `responseFor`. Fixtures must include every field consumed by the real normalizers.

- [x] **Step 2: Add failing task-flow assertions**

```js
await page.getByRole('button', { name: '创建工单' }).click()
await assertWorkspaceModal(page, '创建工单')
await page.keyboard.press('Escape')
assert.equal(await trigger.evaluate(node => node === document.activeElement), true)

await page.getByRole('button', { name: '新建草稿' }).click()
await assertWorkspaceModal(page, '新建配置草稿')

await page.getByRole('button', { name: '创建账单' }).click()
await assertWorkspaceModal(page, '创建结算账单')
```

- [x] **Step 3: Run the browser review and verify RED**

Run: `$env:UI_REVIEW_URL='http://127.0.0.1:4178'; node test/ui-refactor.playwright.mjs`
Expected: FAIL because operations and settlements have no task trigger and configuration has no dialog.

### Task 2: Operations task dialogs

**Files:**
- Modify: `web-frontend/src/OperationsPage.tsx`
- Modify: `web-frontend/src/styles.css`

**Interfaces:**
- Consumes: `useModalDialog(open, onClose)`.
- Produces: create-work-order dialog, work-order detail dialog, and alert-timing edit dialog.

- [x] **Step 1: Add explicit open state and trigger ownership**

Add `createOpen`; use the existing `ticketDetail` as detail-open state and `settingsLocation` as settings-open state. Bind one `useModalDialog` instance to each.

- [x] **Step 2: Replace permanent forms with task entry controls**

Move “创建工单” to the page heading, add “查看工单” to each work-order row, and render alert timing as readable summaries with an “编辑时序” action.

- [x] **Step 3: Render the moved forms in native dialogs**

Use labelled `<dialog ref={...} className="inline-dialog">` elements. Close the create dialog after a successful POST; keep it open and announce errors on failure.

- [x] **Step 4: Run the focused Playwright flow and verify GREEN**

Run the operations block at 1440×900 and 320×800; expect native modal state, no overflow, Escape close, and restored focus.

### Task 3: Configuration draft and publication dialogs

**Files:**
- Modify: `web-frontend/src/ConfigurationPage.tsx`
- Modify: `web-frontend/src/styles.css`

**Interfaces:**
- Consumes: `useModalDialog`, existing draft payload and preview APIs.
- Produces: large create/edit draft dialog and large publication-review dialog.

- [x] **Step 1: Add draft-editor open state**

`openNew` and `openExisting` must populate form state and open the dialog. Saving closes the editor only after the backend accepts the draft.

- [x] **Step 2: Move the JSON editor out of page flow**

Render the existing fields in `<dialog className="inline-dialog dialog-wide">`; add close/cancel actions without changing payload construction.

- [x] **Step 3: Move publication preview into a review dialog**

`showPreview` opens a scrollable dialog containing before/after configuration and affected devices. Publishing closes it after success.

- [x] **Step 4: Verify create, edit, preview, Escape, and 320px reflow**

Run the configuration Playwright block and assert trigger restoration for both create and row-level edit buttons.

### Task 4: Settlement creation dialogs

**Files:**
- Modify: `web-frontend/src/SettlementsPage.tsx`
- Modify: `web-frontend/src/styles.css`

**Interfaces:**
- Consumes: existing sync, create-bill, create-rule, and create-case API calls.
- Produces: compact page action bar plus separate create-bill, rule, and reconciliation-case dialogs.

- [x] **Step 1: Add action-dialog state and modal ownership**

Use a discriminated state `'bill' | 'rule' | 'case' | null` and `useModalDialog` with `rememberTrigger` for all action buttons.

- [x] **Step 2: Replace three permanent create panels with buttons**

Keep settlement summaries, filters, tables, and case list in flow. Place “创建账单”, “结算规则”, and “新建差异案件” in the page heading/action bar.

- [x] **Step 3: Render each form in a labelled native dialog**

Keep location, currency, period, idempotency key, basis points, and case fields exactly as currently submitted. Close only after a successful mutation.

- [x] **Step 4: Verify each launcher and dialog geometry**

Run Playwright at desktop and mobile widths; assert only the chosen form is present and the underlying page does not gain horizontal overflow.

### Task 5: Existing legacy-modal conformance sweep

**Files:**
- Modify as findings require: `web-frontend/src/ServicePage.tsx`, `SuppliesPage.tsx`, `UsersPage.tsx`, `PaymentConfigsPage.tsx`, `OrdersPage.tsx`, `PhotoDeliveryPage.tsx`, `MQTTActivityPage.tsx`, `LocationsPage.tsx`, `DeviceDetailPage.tsx`
- Modify: `test/ui-refactor.playwright.mjs`

**Interfaces:**
- Consumes: legacy dialog references and `useModalDialog`.
- Produces: no faux modal (`div role=dialog`) for an interactive task and no native dialog opened only with an `open` attribute.

- [x] **Step 1: Inventory every rendered dialog against its legacy source**

Classify each as create, edit, detail, or confirmation; do not move durable settings pages into modals.

- [x] **Step 2: Add one representative failing browser assertion per page family**

Tests must exercise real launch/close behavior, not source-text matching.

- [x] **Step 3: Convert confirmed gaps to `useModalDialog`**

Preserve copy and API calls. Add backdrop and wide modifiers only where content requires them.

- [x] **Step 4: Run all role/UI browser checks**

Expected: all tested dialogs are `:modal`, named, centered, keyboard closable, and restore focus.

### Task 6: Completion verification

**Files:**
- Modify only when a fresh verification exposes a regression.

**Interfaces:**
- Produces: fresh unit, build, browser, diff, and responsive evidence.

- [x] **Step 1: Run frontend unit tests**

Run: `npm test` in `web-frontend`; expected: 0 failures.

- [x] **Step 2: Run the production build**

Run: `npm run build` in `web-frontend`; expected: TypeScript and Vite exit 0.

- [x] **Step 3: Run Playwright role/UI review**

Run against the local Vite server; expected: all role, modal, geometry, keyboard, RTL, and mobile assertions pass.

- [x] **Step 4: Inspect screenshots and repository state**

Check desktop and 320px screenshots, run `git diff --check`, and confirm only planned files plus the pre-existing message-bar/modal-centering changes are modified.
