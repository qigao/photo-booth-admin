# Role-aware UI Refactor Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Refactor the web admin and customer miniapp so each role has a useful default workflow, the layout adapts cleanly, and modal/keyboard behavior is accessible.

**Architecture:** Keep the existing React/Vite and Taro component systems. Add pure role-routing and presentation helpers for deterministic tests, a small reusable modal hook for focus ownership, and isolate each GORM model read in the configuration handler. The UI continues using the existing CSS tokens and backend APIs.

**Tech Stack:** React 18, TypeScript 5.9, Vite 7, Node test runner, Go/Gin/GORM, Taro, Playwright Core.

**Spec:** `docs/superpowers/specs/2026-09-14-role-aware-ui-refactor.md`

## Global Constraints

- Preserve the current component library and CSS token system; add no UI dependency.
- Preserve server-owned authorization and HttpOnly-cookie authentication.
- Do not create or mutate production review data.
- Every behavior change follows red-green-refactor.
- Support 320px reflow, 200% zoom, keyboard operation, and RTL without horizontal overflow.

---

### Task 1: Configuration query isolation

**Files:**
- Modify: `web-backend/internal/api/configuration.go:225-265`
- Test: `web-backend/internal/api/configuration_test.go`

**Interfaces:**
- Consumes: `configurationTenantQuery`, GORM `*gorm.DB`
- Produces: `ListConfiguration` response containing drafts, versions, bindings, deployments, and stations

- [ ] **Step 1: Write the failing test**

```go
func TestListConfigurationKeepsModelQueriesIsolated(t *testing.T) {
    r, station := setupConfigurationTestDB(t)
    r.GET("/api/v1/operator/configuration", func(c *gin.Context) {
        configurationContext(c)
        ListConfiguration(c)
    })
    w := httptest.NewRecorder()
    req := httptest.NewRequest(http.MethodGet, "/api/v1/operator/configuration?source=device", nil)
    r.ServeHTTP(w, req)
    require.Equal(t, http.StatusOK, w.Code, w.Body.String())
    var body struct { Stations []models.Station `json:"devices"` }
    require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
    require.Equal(t, station.ID, body.Stations[0].ID)
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `go test ./internal/api -run TestListConfigurationKeepsModelQueriesIsolated -count=1`
Expected: FAIL with status 500 caused by accumulated model/table state.

- [ ] **Step 3: Write minimal implementation**

Use a fresh `Session(&gorm.Session{})`/model query per record type and reapply the tenant/source predicates so one `Find` cannot mutate the next query.

- [ ] **Step 4: Run test to verify it passes**

Run: `go test ./internal/api -run 'TestListConfiguration|TestSaveConfiguration|TestPublishConfiguration' -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web-backend/internal/api/configuration.go web-backend/internal/api/configuration_test.go
git commit -m "fix: isolate configuration list queries"
```

### Task 2: Role-aware routing and session lifecycle

**Files:**
- Modify: `web-frontend/src/legacyRoutes.ts`
- Modify: `web-frontend/src/App.tsx`
- Test: `web-frontend/test/routes.test.ts`
- Test: `web-frontend/test/app.test.ts`

**Interfaces:**
- Produces: `homePathForRole(role): '/' | '/bookings'`, `pathAllowedForRole(path, role): boolean`
- Consumes: `legacyNavigationForRole`, `routeForPath`

- [ ] **Step 1: Write failing role-routing tests**

```ts
assert.equal(homePathForRole('user'), '/bookings')
assert.equal(homePathForRole('printer_store'), '/bookings')
assert.equal(pathAllowedForRole('/configuration', 'accountant'), false)
assert.equal(pathAllowedForRole('/settlements', 'accountant'), true)
```

- [ ] **Step 2: Run tests and confirm missing exports fail**

Run: `npm test -- --test-name-pattern "role home|role route"`
Expected: FAIL because the helpers are not implemented.

- [ ] **Step 3: Implement route helpers and apply them after session load**

Redirect disallowed paths with `history.replaceState`; use the role home after login; connect WebSocket only when `user?.id` exists.

- [ ] **Step 4: Run focused frontend tests**

Run: `npm test -- --test-name-pattern "role home|role route|browser session"`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web-frontend/src/App.tsx web-frontend/src/legacyRoutes.ts web-frontend/test/app.test.ts web-frontend/test/routes.test.ts
git commit -m "feat: route each admin role to useful work"
```

### Task 3: Responsive task shell and empty states

**Files:**
- Modify: `web-frontend/src/App.tsx`
- Modify: `web-frontend/src/DealerOverviewPage.tsx`
- Modify: `web-frontend/src/styles.css`
- Test: `web-frontend/test/app.test.ts`
- Test: `web-frontend/test/dealerOverview.test.ts`

**Interfaces:**
- Produces: `hasTrendActivity(overview): boolean`
- Produces: labelled mobile navigation toggle and page-level `h1`

- [ ] **Step 1: Write failing tests for empty trend and task shell copy**

```ts
assert.equal(hasTrendActivity(normalizeDealerOverview(null)), false)
assert.equal(hasTrendActivity(normalizeDealerOverview({ trend: [{ gross_minor: 1 }] })), true)
```

- [ ] **Step 2: Run focused tests and verify failure**

Run: `npm test -- --test-name-pattern "trend activity|task shell"`
Expected: FAIL because the helper and new shell contract do not exist.

- [ ] **Step 3: Implement minimal responsive shell**

Replace the migration hero with a compact page heading, add the nav toggle with `aria-expanded`/`aria-controls`, collapse navigation below 900px, and render a concise zero-data onboarding block instead of the 24 rows.

- [ ] **Step 4: Run focused tests and build**

Run: `npm test && npm run build`
Expected: 0 failures and successful Vite build.

- [ ] **Step 5: Commit**

```bash
git add web-frontend/src/App.tsx web-frontend/src/DealerOverviewPage.tsx web-frontend/src/styles.css web-frontend/test/app.test.ts web-frontend/test/dealerOverview.test.ts
git commit -m "refactor: make the admin shell task focused"
```

### Task 4: Accessible modal and consistent copy

**Files:**
- Create: `web-frontend/src/useModalDialog.ts`
- Modify: `web-frontend/src/OperatorsPage.tsx`
- Modify: `web-frontend/src/DevicesPage.tsx`
- Modify: `web-frontend/src/AuditPage.tsx`
- Modify: `web-frontend/src/LoginPage.tsx`
- Modify: `web-frontend/src/BrowserAuthForms.tsx`
- Test: `web-frontend/test/app.test.ts`
- Test: `web-frontend/test/devices.test.ts`
- Test: `web-frontend/test/audit.test.ts`

**Interfaces:**
- Produces: `useModalDialog(open, onClose)` returning dialog and trigger refs
- Consumes: native `<dialog>` and React effects

- [ ] **Step 1: Write failing render/copy tests**

```ts
const login = renderToStaticMarkup(createElement(LoginPage, props))
assert.match(login, /运营商账号必填/)
const devices = renderToStaticMarkup(createElement(DevicesPage, deviceProps))
assert.match(devices, />设备</)
assert.doesNotMatch(devices, /Register device|Refresh|No devices/)
const audit = renderToStaticMarkup(createElement(AuditPage, auditProps))
assert.match(audit, />审计记录</)
assert.doesNotMatch(audit, /Audit history|Previous events|Next events|Reset/)
```

- [ ] **Step 2: Run focused tests and verify expected failures**

Run: `npm test -- --test-name-pattern "modal|Chinese|operator identifier"`
Expected: FAIL on current markup/copy.

- [ ] **Step 3: Implement dialog focus ownership and copy changes**

Create `useModalDialog(open, onClose)` with `dialogRef` and `triggerRef`. On open call `showModal()` and focus the first field; handle `cancel` and Tab at the dialog; call `close()` during cleanup and restore `triggerRef.current.focus()`. Translate device and audit user-facing strings and clarify login context.

- [ ] **Step 4: Run frontend tests and build**

Run: `npm test && npm run build`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web-frontend/src web-frontend/test
git commit -m "fix: make admin dialogs and copy accessible"
```

### Task 5: Customer miniapp flow polish

**Files:**
- Modify: `miniapp/src/ui.tsx`
- Modify: `miniapp/src/pages/home/index.tsx`
- Modify: `miniapp/src/pages/album/index.tsx`
- Test: `miniapp/test/core.test.ts`

**Interfaces:**
- Produces: `previewBatch(indices, loaded, size): number[]`
- Produces: `Shell` prop `showHomeAction?: boolean`

- [ ] **Step 1: Write failing preview batching tests**

```ts
assert.deepEqual(previewBatch([0,1,2,3], {}, 2), [0,1])
assert.deepEqual(previewBatch([0,1,2,3], {0:'url',1:'url'}, 2), [2,3])
```

- [ ] **Step 2: Run miniapp test and verify missing helper failure**

Run: `npm test -- --test-name-pattern "preview batch"`
Expected: FAIL.

- [ ] **Step 3: Implement progressive thumbnails and optional home action**

Hide the home action on the home page, load the next bounded thumbnail batch automatically, and keep a visible “load more” control only while unloaded photos remain.

- [ ] **Step 4: Verify both miniapp targets**

Run: `npm test && npm run typecheck && npm run build:weapp && npm run build:alipay`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add miniapp/src miniapp/test
git commit -m "refactor: streamline customer album navigation"
```

### Task 6: End-to-end visual verification

**Files:**
- Modify only if Playwright exposes a regression in files already listed above.

**Interfaces:**
- Consumes: production Vite preview and Playwright Core
- Produces: role/navigation/modal/mobile verification evidence

- [ ] **Step 1: Run all automated suites**

Run: root `npm test`; frontend `npm test && npm run build`; backend `go test ./...`; miniapp `npm test && npm run typecheck`.

- [ ] **Step 2: Run Playwright at 1440px, 390px, and 320px**

Verify role homes, hidden direct-route redirect, no horizontal overflow, collapsed mobile navigation, single `h1`, and concise zero-data trend.

- [ ] **Step 3: Run keyboard/modal checks**

Verify visible focus, Escape close, focus trap, focus restoration, and no unnamed controls.

- [ ] **Step 4: Inspect screenshots and fix only confirmed regressions through a new red-green cycle**

Expected: no blocked core flow and no accessibility regression.

- [ ] **Step 5: Commit final verification fixes**

```bash
git add web-frontend miniapp web-backend docs/superpowers
git commit -m "test: verify role-aware UI refactor"
```
