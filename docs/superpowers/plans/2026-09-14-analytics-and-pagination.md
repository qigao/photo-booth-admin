# Analytics Hierarchy and Pagination Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace store-oriented analytics with operator/device bar comparisons and ensure every growing production list, including collections embedded in detail views, uses bounded backend pagination with visible controls.

**Architecture:** Keep scalar detail endpoints scalar. Add one consistent `page`, `page_size`, `total`, and `pages` contract to every growing collection, then use a shared React pagination control. Add backend-owned analytics comparison rows whose grouping is operator for an unscoped super administrator and device for a selected/operator workspace; render both time buckets and comparison rows with an accessible horizontally scrollable bar chart and zoom range.

**Tech Stack:** Go 1.25, Gin, GORM, React 18, TypeScript, Vite, native CSS/SVG-free semantic bar charts, Node test runner, Playwright.

**Spec:** User requirements in the 2026-09-14 conversation: no store concept in operator analytics; platform compares operators, operator compares devices; bar charts support long-period scrolling/zoom; every growing list/detail collection uses pagination.

## Global Constraints

- The only analytics hierarchy is platform → operator and operator → device.
- Do not label analytics groups as stores or locations.
- Month/day buckets remain backend-owned and bounded; the client controls only their viewport/scale.
- Every growing list response returns `page`, `page_size`, `total`, and `pages`; maximum `page_size` is 100 unless an existing stricter limit applies.
- A scalar detail record does not need pagination, but every growing collection embedded in it does.
- Pagination filters must execute before count, offset, and limit.
- Existing tenant/role boundaries must be applied before pagination.
- Use the existing plain CSS system and native controls; add no chart dependency.

---

### Task 1: Shared pagination contract and control

**Files:**
- Create: `web-frontend/src/Pagination.tsx`
- Create: `web-frontend/src/pagination.ts`
- Test: `web-frontend/test/pagination.test.ts`
- Create: `web-backend/internal/api/pagination.go`
- Test: `web-backend/internal/api/pagination_test.go`

**Interfaces:**
- Produces: `parsePageQuery(c, defaultSize) (page, pageSize int)` and `pageCount(total int64, pageSize int) int`.
- Produces: `Pagination({ label, page, pageSize, total, loading, onPageChange, onPageSizeChange })`.

- [ ] Write frontend tests asserting page count, clamping and query serialization for `page=2&page_size=20`.
- [ ] Run `npm test -- pagination.test.ts` and confirm failure because the module does not exist.
- [ ] Implement bounded helpers and the semantic `<nav>` with previous/next buttons, total text and 10/20/50 page-size options.
- [ ] Run the frontend test and confirm pass.
- [ ] Write Go tests asserting invalid/oversized values fall back to the endpoint default and pages use ceiling division.
- [ ] Run `go test ./internal/api -run Pagination -count=1` and confirm failure because helpers do not exist.
- [ ] Implement the Go helpers without changing authorization or query filters.
- [ ] Run the Go pagination tests and confirm pass.

### Task 2: Operator/device analytics bar charts

**Files:**
- Modify: `web-backend/internal/api/dealer_overview.go`
- Modify: `web-backend/internal/api/dealer_overview_test.go`
- Modify: `web-frontend/src/dealerOverview.ts`
- Create: `web-frontend/src/RevenueBarChart.tsx`
- Modify: `web-frontend/src/DealerOverviewPage.tsx`
- Modify: `web-frontend/src/AnalyticsPage.tsx`
- Modify: `web-frontend/src/styles.css`
- Modify: `web-frontend/test/dealerOverview.test.ts`
- Modify: `web-frontend/test/workspace-structure.test.ts`

**Interfaces:**
- Backend response adds `comparison_level: "operator" | "device"` and `comparisons: [{ id, name, gross_minor, refund_minor, net_minor, paid_orders, earning_devices, ...device counters }]`.
- `RevenueBarChart` consumes labelled gross/refund values and exposes a native zoom range plus a horizontally scrollable plot.

- [ ] Add backend tests: unscoped super administrator returns one comparison per tenant named from `Tenant.Name`; selected/admin scope returns one comparison per station named from `Station.Name`.
- [ ] Run targeted Go tests and confirm they fail because comparison fields are absent.
- [ ] Implement comparison grouping after tenant/source/time authorization and remove location aggregation from the response contract.
- [ ] Run targeted Go tests and confirm pass.
- [ ] Add frontend normalizer tests for both levels and structure tests that reject `收入与退款趋势`, `门店比较`, and `门店收入`.
- [ ] Run targeted frontend tests and confirm failure.
- [ ] Implement the reusable grouped bar chart, zoom range, scroll affordance, responsive minimum column width, and operator/device copy.
- [ ] Run targeted tests and confirm pass.

### Task 3: Orders, images and photo-delivery pagination

**Files:**
- Modify: `web-backend/internal/api/images.go`
- Modify: `web-backend/internal/api/images_test.go`
- Modify: `web-frontend/src/gallery.ts`
- Modify: `web-frontend/src/GalleryPage.tsx`
- Modify: `web-frontend/test/gallery.test.ts`
- Modify: `web-frontend/src/PhotoDeliveryPage.tsx`
- Modify: `web-frontend/test/photoDelivery.test.ts`
- Modify: `web-frontend/src/OrdersPage.tsx`

**Interfaces:**
- `/api/v1/images` and `/api/v1/albums` return bounded rows plus pagination metadata.
- Existing `/api/v1/orders` and `/api/v1/operator/photo-delivery` pagination becomes visible and page-size-selectable in the UI.

- [ ] Add backend image tests creating 23 authorized rows and asserting page 2, size 10 returns 10 rows with `total=23` and `pages=3`.
- [ ] Run targeted Go tests and confirm current unbounded endpoints fail.
- [ ] Add count/offset/limit after tenant and album filters.
- [ ] Run targeted Go tests and confirm pass.
- [ ] Add frontend tests for image metadata and URL queries containing page/page_size; confirm failure.
- [ ] Update normalizers and pages to reset page on album/status filters and render the shared Pagination control.
- [ ] Run gallery/photo/order tests and confirm pass.

### Task 4: Platform directory and fleet pagination

**Files:**
- Modify: `web-backend/internal/api/auth.go`
- Modify: `web-backend/internal/api/auth_test.go`
- Modify: `web-backend/internal/api/tenant.go`
- Modify: `web-backend/internal/api/tenant_test.go`
- Modify: `web-backend/internal/api/payment.go`
- Modify: `web-backend/internal/api/payment_test.go`
- Modify: `web-backend/internal/api/station.go`
- Modify: `web-backend/internal/api/station_test.go`
- Modify: `web-frontend/src/UsersPage.tsx`
- Modify: `web-frontend/src/OperatorsPage.tsx`
- Modify: `web-frontend/src/PaymentConfigsPage.tsx`
- Modify: `web-frontend/src/DevicesPage.tsx`
- Modify: `web-frontend/src/LocationsPage.tsx`

**Interfaces:**
- User, operator, payment-config and station list endpoints expose the common pagination metadata.
- Overview map explicitly requests a bounded map page size of 100; management pages expose Pagination.

- [ ] Add one authorization-first pagination test per endpoint, including a foreign tenant row that must not affect `total`.
- [ ] Run the targeted tests and confirm current response/count behavior fails.
- [ ] Apply common page parsing and filtered count/offset/limit to each endpoint.
- [ ] Run targeted backend tests and confirm pass.
- [ ] Add workspace structure assertions that each management page sends page/page_size and includes an accessible pagination nav; confirm failure.
- [ ] Implement shared controls and reset page when global operator scope changes.
- [ ] Run frontend tests and confirm pass.

### Task 5: Configuration, operations and service collection pagination

**Files:**
- Modify: `web-backend/internal/api/configuration.go`
- Modify: `web-backend/internal/api/configuration_test.go`
- Modify: `web-backend/internal/api/operations.go`
- Modify: `web-backend/internal/api/operations_test.go`
- Modify: `web-backend/internal/api/service.go`
- Modify: `web-backend/internal/api/service_test.go`
- Modify: `web-frontend/src/ConfigurationPage.tsx`
- Modify: `web-frontend/src/OperationsPage.tsx`
- Modify: `web-frontend/src/ServicePage.tsx`

**Interfaces:**
- Multi-tab endpoints accept `view` so only the active drafts/versions/deployments, alerts/tickets, devices/requests, or detail history collection is paged.
- Responses include a `workspace` pagination object keyed by collection name.

- [ ] Write backend tests proving inactive large collections are not returned and active collection totals/pages remain correct after scope filtering.
- [ ] Run targeted tests and confirm failure.
- [ ] Implement `view`-specific queries and workspace metadata without changing mutation endpoints.
- [ ] Run targeted backend tests and confirm pass.
- [ ] Add frontend tests asserting tab changes reset page and issue a new paged query; confirm failure.
- [ ] Wire each tab to the shared Pagination control and active collection metadata.
- [ ] Run frontend tests and confirm pass.

### Task 6: Detail-history and settlement pagination

**Files:**
- Modify: `web-backend/internal/api/device_lifecycle.go`
- Modify: `web-backend/internal/api/device_lifecycle_test.go`
- Modify: `web-backend/internal/api/order.go`
- Modify: `web-backend/internal/api/order_test.go`
- Modify: `web-backend/internal/api/settlement.go`
- Modify: `web-backend/internal/api/settlement_test.go`
- Modify: `web-frontend/src/DeviceLifecyclePage.tsx`
- Modify: `web-frontend/src/OrdersPage.tsx`
- Modify: `web-frontend/src/SettlementsPage.tsx`

**Interfaces:**
- Detail endpoints accept `collection` plus page parameters and return only the selected growing child collection with common metadata.
- Order child collections are `items`, `fulfillments`, `refunds`, and `compensations`; lifecycle collections are `events` and `ownership`; settlement collections are `entries`, `receipts`, `cases`, and `history` where present.

- [ ] Add backend tests with more than one page for each child collection and assert unrelated collections are omitted or bounded.
- [ ] Run targeted tests and confirm current unbounded detail payloads fail.
- [ ] Implement collection-specific bounded queries after parent authorization.
- [ ] Run targeted backend tests and confirm pass.
- [ ] Add UI tests for detail sub-tabs and pagination reset; confirm failure.
- [ ] Render child collections in labelled tabs with one shared Pagination control per active collection.
- [ ] Run frontend tests and confirm pass.

### Task 7: Full verification and browser acceptance

**Files:**
- Modify: `test/ui-refactor.playwright.mjs`
- Modify: `web-frontend/test/workspace-structure.test.ts`

**Interfaces:**
- Playwright verifies analytics hierarchy labels, bar-chart zoom/scroll, pagination navigation, mobile reachability and retained modal focus behavior.

- [ ] Add Playwright fixtures with more rows than one page and assertions that next-page requests include `page=2&page_size=10`.
- [ ] Run the browser test and confirm failure before final UI wiring.
- [ ] Complete fixture/selector integration and run `node test/ui-refactor.playwright.mjs` until pass.
- [ ] Run `npm test` in `web-frontend`, `npm run build` in `web-frontend`, `go test ./...` in `web-backend`, and root `npm test`.
- [ ] Run `git diff --check` and inspect responsive screenshots at 320px, 768px, and desktop widths.

