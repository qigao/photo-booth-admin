# UI/UX Design Review — Frame Admin





## 9. Prioritized Recommendations

### P0 (immediate — design principle violations)

1. **Remove all `.eyebrow` elements** (~30 occurrences across 15+ pages).
2. **Align `station-history.css` with design-system tokens.** Replace hardcoded colors/radii with `var(--accent)`, `var(--danger)`, `var(--border-color)`, etc. Define `.muted` in `styles.css`.

### P1 (component consistency)

3. **Fix `status-badge` tone mapping in `SettlementsPage.tsx`** — map bill/case statuses to correct tones.
4. **Unify pagination** — replace hand-rolled `<nav className="pagination">` in `MQTTActivityPage.tsx`, `AuditPage.tsx`, `DeviceDataPage.tsx` with `PaginationControl`.
5. **Standardize dialog classes** — consolidate on `inline-dialog`; remove or unify `modal-panel`/`modal-backdrop`.
6. **Add `type="button"`** to all non-submit native `<button>` elements (e.g., `StationMaintenance.tsx:185`).

### P2 (polish)

7. **Standardize empty-state markup** — use `<p className="empty-state">` consistently; define or remove `empty-state compact` in `RevenueBarChart.tsx`.
8. **Verify color contrast** for key pairs against WCAG AA.
9. **Audit heading hierarchy** — ensure exactly one visible heading per route.

## 10. HANDOFF.MD Principles Compliance

| Principle (line 18) | Status | Evidence |
|---------------------|--------|----------|
| Warm green identity | ✅ | Accent `#245b4d`, canvas `#f4f3ee`, focus `#c4883f` throughout |
| Fixed UI type sizes | ✅ | `--control-font-size: .875rem`, h1/h2/h3 sizes in `styles.css` |
| Avoid card-on-card depth | ✅ | `.page-panel` uses `background: transparent`, no card depth |
| Reserve shadows for floating layers | ✅ | Shadows only on `.status-dock`, `.inline-dialog`, `.modal-panel`, `.login-card`, `.login-panel` |
| Single h1; shell title hidden outside overview | ✅ | `AdminPageHeader titleHidden` on non-dashboard/dealer routes |
| Avoid eyebrow labels | ❌ | Still rendered on 15+ pages (see P0.1) |

## 7. Mobile / Responsive Review (390×844 viewport)

The Playwright test `test/ui-refactor.playwright.mjs` validates mobile behavior at 390×844 for station-history, software-upload, and admin-settings scopes:
- Dialogs centered in workspace (`assertWorkspaceModal`)
- No horizontal overflow on modals (`assertMobileModal`)
- Focus returns to trigger after dialog close
- Content fits within viewport at 320px width

**Pages not yet verified in Playwright:** Login, Orders, Device Detail, Settings, Configuration, Analytics, Supplies, Settlements, Operators, Users, Locations, MQTT Activity, Alert Rules, Payment Configs, Release Packages, Service, Operations, Audit, Permissions, Field WeChat Bindings, Device Data, Device Lifecycle, Station Map.

## 8. Page-by-Page Summary

| Page | File | Pattern | Status |
|------|------|---------|--------|
| Login | `LoginPage.tsx` | Split layout (intro + panel), `BrowserLoginForm` | ⚠️ Eyebrow labels (P0.1) |
| Dashboard/Dealer Overview | `App.tsx` + `DealerOverviewPage.tsx` | WorkspaceTabs (live/business), metric cards, charts | ✅ Overview routes, h1 visible |
| Analytics | `AnalyticsPage.tsx` | Metric links, RevenueBarChart, comparison table | ✅ |
| Orders | `OrdersPage.tsx` | List + detail view, photo preview dialog, refund dialogs | ⚠️ Eyebrow labels (P0.1) |
| Devices | `DevicesPage.tsx` | Table + row commands, registration dialog | ✅ |
| Device Detail | `DeviceDetailPage.tsx` | Tab navigation (info/MQTT), credential dialog, edit/delete | ⚠️ Eyebrow (P0.1) |
| Device Data | `DeviceDataPage.tsx` | WorkspaceTabs (operations/MQTT), table | ✅ |
| Device Lifecycle | `DeviceLifecyclePage.tsx` | Status badge, action buttons | ⚠️ Eyebrow (P0.1) |
| Station History | `StationHistory.tsx` + `station-history.css` | Canvas charts, timeline, metrics | ⚠️ Hardcoded CSS (P0.2), undefined `.muted` |
| Station Maintenance | `StationMaintenance.tsx` | WorkspaceTabs per command group, command form | ⚠️ Missing `type="button"` (P1.4) |
| Locations | `LocationsPage.tsx` | Map + table, add/edit dialogs | ⚠️ Eyebrow (P0.1) |
| MQTT Activity | `MQTTActivityPage.tsx` | Query form, distribution charts, trace table | ⚠️ Hand-rolled pagination (P1.2) |
| Service | `ServicePage.tsx` | WorkspaceTabs (requests/devices), multiple dialogs | ⚠️ Eyebrow (P0.1) |
| Operations | `OperationsPage.tsx` | WorkspaceTabs (tickets/alerts/settings), ticket detail dialog | ⚠️ Eyebrow (P0.1) |
| Supplies | `SuppliesPage.tsx` | WorkspaceTabs, grid + table, multiple modals | ⚠️ Eyebrow (P0.1) |
| Settlements | `SettlementsPage.tsx` | Tabs, table, bill detail dialog, task dialogs | ⚠️ Eyebrow (P0.1), status-badge misuse (P1.1) |
| Configuration/Pricing | `ConfigurationPage.tsx` + `PricingPlansSection.tsx` | Plan table, editor dialog | ✅ |
| Payment Configs | `PaymentConfigsPage.tsx` | Table, editor dialog | ⚠️ Eyebrow (P0.1) |
| Release Packages | `ReleasePackagesPage.tsx` | Delegates to `SoftwareUploads` | ✅ |
| Software Uploads | `SoftwareUploads.tsx` | Table, upload dialog with progress | ✅ |
| Audit | `AuditPage.tsx` | Filter disclosure, table, detail dialog | ⚠️ Eyebrow (P0.1), hand-rolled pagination (P1.2) |
| Operators | `OperatorsPage.tsx` | Table, create/edit/delete dialogs | ⚠️ Eyebrow (P0.1) |
| Users | `UsersPage.tsx` | Table, role/password/wechat dialogs | ⚠️ Eyebrow (P0.1) |
| Permissions | `PermissionsPage.tsx` | Permission matrix table | ✅ (no eyebrow) |
| Field WeChat Bindings | `FieldWechatBindingsPage.tsx` | Tabs, table, approval dialog | ⚠️ Eyebrow (P0.1) |
| Alert Rules | `AlertRulesPage.tsx` | Table, editor dialog with CodeMirror | ✅ (no eyebrow) |
| Members | `UsersPage.tsx` (route alias) | Same as Users | ⚠️ Eyebrow (P0.1) |

## 5. Layout, Navigation & Heading Audit

**Shell structure** (`App.tsx`):
- Fixed 240px sidebar: brand, workspace switcher (non-platform-admin), grouped navigation, `SidebarAccountPanel`
- Content frame: `max-width: 1180px`, centered, `padding: 32px 32px 104px` (bottom padding for StatusDock)
- `AdminPageHeader`: renders h1 with `titleHidden` prop; hidden on non-overview routes (HANDOFF.MD line 17 compliance)
- `StatusDock`: fixed bottom, real-time connection + messages + exceptions
- `AlertBar`: notification trigger

**Heading hierarchy per route:**
- Dashboard/Dealer (overview): h1 from `AdminPageHeader`, h2 section titles inside `WorkspaceTabPanel`
- All other routes: h1 visually hidden (`titleHidden`), page-level h2 serves as visible heading

Each route should be verified to have exactly one visible heading level.

## 6. Accessibility Audit

| Check | Status | Details |
|-------|--------|---------|
| Skip link | ✅ | `.skip-link` to `#main-content` and `#login-content` |
| Focus-visible outlines | ✅ | 3px `#d59f5d` on buttons, selects, tabs |
| `sr-only` labels | ✅ | Used for icon-only controls, table captions, visually-hidden labels |
| Dialog focus trap | ✅ | `useModalDialog` auto-focuses first focusable element, restores trigger on close |
| `aria-busy` | ✅ | On loading panels, dialogs, buttons |
| `tabindex={-1}` + focus | ✅ | Headings focused after navigation |
| Color contrast | ⚠️ | Spot-check needed |
| Touch targets | ✅ | `--control-height: 44px` for coarse pointers at ≤640px |
| Keyboard nav in tabs | ✅ | `WorkspaceTabs` arrow keys, Home, End |
| Screen-reader labels | ⚠️ | Visually-hidden `.eyebrow` text still announced (see P0.1) |

## 4. Issues Found

### P0 — HANDOFF.MD principle violations

#### P0.1: Eyebrow labels still rendered (15+ pages, ~30 occurrences)

`styles.css:76` sets `.eyebrow { display: none; }`, yet pages continue to emit `<p className="eyebrow">`. Though visually hidden, they are still announced to screen readers — redundant announcements that contradict HANDOFF.MD line 18 ("avoid eyebrow labels").

**Files affected:**
| File | Line(s) | Eyebrow text |
|------|---------|-------------|
| `LoginPage.tsx` | 18, 26 | `FRAME ADMIN`, `WELCOME BACK` |
| `SettingsPage.tsx` | 27 | `OPERATOR` |
| `OrdersPage.tsx` | 206, 209, 226 | `ORDERS`, `ORDER DETAIL` |
| `SuppliesPage.tsx` | 107, 109 | `DEALER OPERATIONS` |
| `DeviceDetailPage.tsx` | 146 | `DEVICE` |
| `DeviceLifecyclePage.tsx` | 27, 32 | `DELIVERY & OWNERSHIP` |
| `LocationsPage.tsx` | 127 | `A PLACE FOR EVERY BOOTH` |
| `MQTTActivityPage.tsx` | 53 | `DEVICE ↔ SERVER` |
| `ServicePage.tsx` | 133 | `SERVICE CENTER` |
| `OperationsPage.tsx` | 207, 210 | `DEALER OPERATIONS` |
| `UsersPage.tsx` | 137, 140 | `TEAM`, `TEAM & ACCESS` |
| `OperatorsPage.tsx` | 101, 104 | `OPERATOR ADMINISTRATION` |
| `SettlementsPage.tsx` | 140, 144 | `DEALER FINANCE` |
| `AuditPage.tsx` | 37, 42, 47 | `平台记录`, `AUDIT EVENT` |
| `FieldWechatBindingsPage.tsx` | 86, 92 | `FIELD ACCESS` |
| `DealerOverviewPage.tsx` | 53, 56 | `DEALER OVERVIEW` |

**Remediation:** Remove all `<p className="eyebrow">` elements. Page titles are already conveyed by `AdminPageHeader` h1 (overview routes) or page-level h2 (other routes).

#### P0.2: `station-history.css` diverges from design-system tokens

Uses hardcoded colors and radii instead of CSS custom properties:

| Line | Hardcoded value | Design-system equivalent |
|------|----------------|------------------------|
| 11 | `#267762` (online) | `var(--accent)` / status-badge online |
| 12 | `#ae573f` (offline) | `var(--danger)` / status-badge offline |
| 13 | `#d5ddd9` / `#ebefed` (unknown) | `var(--border-color)` / `var(--surface-subtle)` |
| 14 | `#edf2ef` (timeline bg) | `var(--surface-subtle)` |
| 18 | `#d8e2dd` (border) | `var(--border-color)` |
| 20 | `#267762` (accent-color) | `var(--accent)` |
| 20–26 | `.3rem` / `.4rem` radii | `var(--panel-radius)` / `var(--control-radius)` |
| 23 | `padding: .65rem` | Ad hoc padding, no token |

**Undefined class:** `.muted` is referenced in `StationHistory.tsx:157, 170, 177` but **not defined anywhere in `styles.css`**.

**Remediation:** Rewrite `station-history.css` to use CSS custom properties; define `.muted` in `styles.css`.

### P1 — Component & pattern inconsistencies

#### P1.1: `status-badge` tone misused in `SettlementsPage.tsx`

- `SettlementsPage.tsx:150`: `<span className="status-badge online">` renders `online` tone (green) for **every** bill status (draft/reviewed/payable/paid/settled_zero), regardless of actual meaning.
- `SettlementsPage.tsx:166` (`CaseRow`): `status-badge online` used for all case statuses.

**Remediation:** Map statuses to correct tones: `paid`/`reviewed` → `online`, `draft` → `unknown`, `payable` → `attention`, etc.

#### P1.2: Two pagination UI patterns

| Pattern | File | Rendering |
|---------|------|-----------|
| `PaginationControl` | `PaginationControl.tsx` | `workspace-pagination`: 上一页 / 第 X / Y 页，共 Z 条 / 下一页 + page-size select |
| Hand-rolled `<nav className="pagination">` | `MQTTActivityPage.tsx:73`, `AuditPage.tsx:46`, `DeviceDataPage.tsx:62` | 上一页 / 第 X / Y 页 (no total count), different styling |

**Remediation:** Replace hand-rolled pagination with `PaginationControl` in `MQTTActivityPage`, `AuditPage`, and `DeviceDataPage`.

#### P1.3: Dialog class variants applied inconsistently

| Pattern | Class | Notes |
|---------|-------|-------|
| `inline-dialog` | `.dialog-backdrop` + `.inline-dialog` | z-index 3, `var(--panel-padding)` padding — dominant pattern |
| `modal-panel` | `.modal-backdrop` + `.modal-panel` | z-index 4, 24px padding — appears unused/inconsistent |

**Remediation:** Standardize on `inline-dialog`; remove or unify `modal-panel`/`modal-backdrop`.

#### P1.4: Missing `type="button"` on native buttons

- `StationMaintenance.tsx:185`: `<button type="button" onClick>` inside inline error paragraph — mixed with `ActionButton` elsewhere. Most native buttons in forms lack explicit `type="button"`, defaulting to `submit` and risking accidental form submission.

**Remediation:** Add `type="button"` to all non-submit native `<button>` elements.

### P2 — Polish

#### P2.1: Empty-state inconsistency

- `.empty-state` exists in `styles.css:299` but used as `<p>` in some pages, `<div>`/`<article>` in others.
- `RevenueBarChart.tsx:24` uses `empty-state compact` — `compact` variant **not defined** in `styles.css`.

**Remediation:** Standardize empty-state markup to `<p className="empty-state">`; define or remove `compact` variant.

#### P2.2: Color contrast

Spot-check needed for key pairs (accent `#245b4d` on white; ink-muted `#66716c` on surface) against WCAG AA.

## 2. Design System (`styles.css`) — Strengths

| Token | Value | Usage |
|-------|-------|-------|
| `--accent` | `#245b4d` | Primary buttons, links, active states |
| `--accent-hover` | `#19483d` | Hover states |
| `--canvas` | `#f4f3ee` | Page background |
| `--surface` | `#fffefa` | Cards, dialogs |
| `--surface-subtle` | `#eceee9` | Subtle containers |
| `--ink` | `#20302c` | Body text |
| `--ink-muted` | `#66716c` | Secondary text |
| `--focus` | `#c4883f` | Focus outlines |
| `--danger` | `#963f32` | Destructive actions |
| `--control-height` | `38px` | Form control height |
| `--control-font-size` | `.875rem` | Control text size |
| `--panel-radius` | `14px` | Dialog/border radius |
| `--workspace-gutter` | dynamic | Content shell margins |

**Responsive behavior:** breakpoints at 900px, 760px, 640px, 430px, 390px; grids collapse 3→2→1 columns; mobile sidebar collapses with hamburger toggle; touch targets bump to 44px for coarse pointers; `prefers-reduced-motion` disables transitions.

**Accessibility baseline:** skip link to `#main-content`; `focus-visible` 3px `#d59f5d` outline on all interactive elements; `sr-only` utility; `aria-busy` on loading panels; `tabindex={-1}` + programmatic focus for headings; `aria-label`/`aria-labelledby`/`aria-describedby` throughout.

## 3. Shared Component Library — Strengths

| Component | File | Assessment |
|-----------|------|------------|
| `ActionButton` | `ActionButton.tsx` | Unified icon+label mapping (60+ registered actions), auto `aria-label` like `Windows：重启 Windows`, pending-state detection via `中…` suffix, `×` close variant |
| `WorkspaceTabs` | `WorkspaceTabs.tsx` | Accessible tablist (`role="tablist"`, arrow-key navigation, Home/End, `aria-selected`, `tabIndex` management) |
| `useModalDialog` | `useModalDialog.ts` | Dialog focus trap, auto-focus first focusable element, trigger restoration on close, `Escape` dismiss |
| `PaginationControl` | `PaginationControl.tsx` | Consistent "上一页 / 第 X / Y 页，共 Z 条 / 下一页" pattern with page-size select |
| `StatusDock` | `StatusDock.tsx` | Fixed bottom dock: real-time connection status, message/exception counts, notification badge |
| `AlertBar` | `AlertBar.tsx` | Trigger button + dialog with alert/event tabs, unread count, pagination, mark-as-read |
| `device-state-icon` | `styles.css:449` | Online/offline/attention/pending/unknown state glyphs |
| `status-badge` | `styles.css:140` | Tone-mapped pills (online/offline/fault/unknown) |


**Repository:** `c:\projects\photo-booth\admin`  
**Scope:** `web-frontend/src/` (React/Vite SPA), design system (`styles.css`, `station-history.css`, `software-uploads.css`), UI review tests (`test/ui-refactor.playwright.mjs`)  
**Status:** Complete — full inventory of all ~30 page components, shared components, and design tokens

---

## 1. Executive Summary

The Frame Admin is the "Operate" surface for a photo-booth fleet — a React/Vite single-page application built on a coherent, warm-green design system with strong accessibility foundations (skip link, `focus-visible` outlines, `sr-only` labels, dialog focus restoration, responsive breakpoints at 390/640/760/900px, fixed type sizes).

**Key strengths:** unified `ActionButton` component with auto-generated accessible names; `WorkspaceTabs` with full keyboard navigation; `useModalDialog` for consistent dialog focus management; shell (fixed sidebar + `AdminPageHeader` + `StatusDock` + `AlertBar`) applied consistently across routes.

**Primary concerns:**
1. **Eyebrow labels** still rendered on 15+ pages despite `display: none` and the HANDOFF.MD rule to avoid them (P0).
2. **`station-history.css`** diverges from the design system with hardcoded colors and an undefined `.muted` class (P0).
3. **`status-badge`** tone misused in `SettlementsPage.tsx` (P1).
4. **Two pagination patterns** compete (`PaginationControl` vs hand-rolled) (P1).
5. **Dialog class variants** (`inline-dialog` vs `modal-panel`) applied inconsistently (P1).
