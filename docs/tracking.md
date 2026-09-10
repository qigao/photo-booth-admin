# GitHub delivery tracking

Repository: https://github.com/qigao/photo-booth-admin (private).

Dealer operating model: [design and acceptance criteria](dealer-roadmap.md), tracked by [#38](https://github.com/qigao/photo-booth-admin/issues/38). Eleven planned work items (#39–#49) cover scoped roles, device ownership, order exceptions, reconciliation/settlement, alerts/work orders, consumables, configuration, customer photo delivery, dealer overview, service and pilot readiness. These extend the existing foundation; the design does not close implementation issues.

Dealer access increment [#39](https://github.com/qigao/photo-booth-admin/issues/39): fixed role/action scopes, memberships and direct independent account creation, platform-role separation, permission-aware modals and navigation, scoped data/exports/photos, live/MQTT revocation and historical location snapshots. [Implementation and migration/recovery guide](dealer-access.md). Remaining #38 business increments are still pending; browser interaction verification remains outstanding.

- [Roadmap: photo booth administration platform](https://github.com/qigao/photo-booth-admin/issues/1)
- [P0: Deliver TypeScript admin dashboard baseline](https://github.com/qigao/photo-booth-admin/issues/2)
- [P0: Database, authentication, authorization and audit foundation](https://github.com/qigao/photo-booth-admin/issues/3)
- [P0: Device registry and device management UI](https://github.com/qigao/photo-booth-admin/issues/4)
- [P0: MQTT device loop, simulator and live admin updates](https://github.com/qigao/photo-booth-admin/issues/5)
- [P0/P1: Orders, payments, refunds, capture sessions and print jobs](https://github.com/qigao/photo-booth-admin/issues/6)
- [P1: Payment ledger and revenue analysis](https://github.com/qigao/photo-booth-admin/issues/7)
- [P1/P2: Device alerts, configuration rollout and maintenance](https://github.com/qigao/photo-booth-admin/issues/8)

The foundation PR delivers the initial dashboard and design. Later stacked increments add identity, device registry and MQTT below; payments and physical hardware integration remain open work.

Database/authentication increment: SQLite migrations, workspace-scoped HTTP access, admin/viewer accounts, CSRF-protected sessions, audit history and explicit legacy import. The MQTT increment below extends this to live-connection scoping and device-command auditing.

Device registry increment (#4): physical locations/devices, globally unique serials, detail/edit/filter UI, and hashed provisioning credential lifecycle are implemented. Broker enrollment, heartbeat and live status follow in #5 below; no real hardware connectivity is claimed.

MQTT increment (#5): embedded Aedes over WS, credential topic ACLs, persisted telemetry/dedupe and diagnostic commands, simulator and authenticated live device snapshots. Includes shared sidebar/topbar/icons across all authenticated pages per UI feedback. Protocol, limits and deployment boundaries: [docs/mqtt.md](mqtt.md). Hardware and production TLS verification remain follow-up work.

- [Shared admin navigation regression](https://github.com/qigao/photo-booth-admin/issues/12)

Location maps increment: [#14](https://github.com/qigao/photo-booth-admin/issues/14), stacked on MQTT #13. Leaflet maps on Locations/Overview, editable address/WGS84 position/operating state, explicit Photon search, actual fleet counts and migration/authorization coverage. [Provider and usage details](location-maps.md).

Map actions and modal editors: [#16](https://github.com/qigao/photo-booth-admin/issues/16), stacked on #15. Left-click CRUD for locations/devices, Register Device/Add Location modal windows, in-dialog position picker, guarded save/delete and history-preserving archive deletion.

Modal management: [#18](https://github.com/qigao/photo-booth-admin/issues/18), stacked on #17. Device detail and all device actions use a shared dialog from fleet and map links; direct URLs open the dialog above the fleet list.

Device workspace redesign and backend simulation: [#20](https://github.com/qigao/photo-booth-admin/issues/20), stacked on #19. Detail subpage with individual action modals; real MQTT simulation uses temporary backend-only credentials and is visible in device/map status. Supersedes the all-detail-in-one-modal design of #18.

Overview monitoring: [#22](https://github.com/qigao/photo-booth-admin/issues/22), stacked on #21. Read-only Overview map with MQTT RX/TX activity on the right, workspace-scoped bounded records and pause/resume. Locations keeps CRUD controls.

Uplink analytics: [#24](https://github.com/qigao/photo-booth-admin/issues/24), stacked on #23. ECharts revenue and reliability analysis, separate 45-day simulated dataset, persisted payment/observation protocol and daily/weekly/monthly aggregation. Gross reported revenue only; refund/settlement reconciliation remains in the ledger roadmap. [Details](analytics.md).

Payment/refund comparison: [#26](https://github.com/qigao/photo-booth-admin/issues/26), stacked on #25. Grouped payment/refund bars, net income, immediate 日/周/月 buttons, validated refund uplinks and idempotent simulated refunds.

Device data pages: [#28](https://github.com/qigao/photo-booth-admin/issues/28), stacked on #27. Device history moves out of Analytics into a dedicated page with scoped transaction pagination, period summaries and navigation from device management.

MQTT orders and S3 photos: [#30](https://github.com/qigao/photo-booth-admin/issues/30), stacked on #29. Replaces Bookings/Booth models UI with reported machine orders and per-order photo modals. Private RustFS signing with restricted backend credentials. [Protocol and configuration](orders.md).

Photo gallery management: [#32](https://github.com/qigao/photo-booth-admin/issues/32), stacked on #31. Booth-style photo cards, authenticated image previews, administrator-confirmed S3 deletion and durable audited tombstones with retry.

Demo photo collections: [#34](https://github.com/qigao/photo-booth-admin/issues/34), stacked on #33. Three generated photographic demo collections in S3 and administrator-confirmed whole-collection deletion with resumable tombstones.

Collection viewer: [#36](https://github.com/qigao/photo-booth-admin/issues/36), stacked on #35. Independent authenticated WebP thumbnails, single-current-photo modal with previous/next/thumbnail selection/zoom, and a three-photo MQTT demo collection.


Order operations: [#41](https://github.com/qigao/photo-booth-admin/issues/41), stacked on permission PR #51. Scoped exception queue and modal order review, fulfillment receipts and capability-gated retries, separate simulated payment evidence, refund request/approval with reservation limits. [Design and protocol](order-workflows.md). Real payment, physical hardware and browser acceptance remain open.


Dealer settlements: [#42](https://github.com/qigao/photo-booth-admin/issues/42), stacked on order operations PR #52. Confirmed immutable ledger, effective rules, cumulative partial-refund rounding, reviewed bill snapshots, audited adjustments and verified/simulated settlement records. [Accounting and operations](settlements.md). Actual payment integration and browser acceptance remain open.

Customer photo delivery and retention increment #46: [behavior, expiry, storage boundaries and recovery](photo-delivery.md). Public claim links use digest-only bearer tokens and current issuer authorization; cleanup is explicitly confirmed and reuses collection tombstones. Production/browser acceptance remains open.
