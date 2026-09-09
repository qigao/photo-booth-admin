# GitHub delivery tracking

Repository: https://github.com/qigao/photo-booth-admin (private).

- [Roadmap: photo booth administration platform](https://github.com/qigao/photo-booth-admin/issues/1)
- [P0: Deliver TypeScript admin dashboard baseline](https://github.com/qigao/photo-booth-admin/issues/2)
- [P0: Database, authentication, authorization and audit foundation](https://github.com/qigao/photo-booth-admin/issues/3)
- [P0: Device registry and device management UI](https://github.com/qigao/photo-booth-admin/issues/4)
- [P0: MQTT device loop, simulator and live admin updates](https://github.com/qigao/photo-booth-admin/issues/5)
- [P0/P1: Orders, payments, refunds, capture sessions and print jobs](https://github.com/qigao/photo-booth-admin/issues/6)
- [P1: Payment ledger and revenue analysis](https://github.com/qigao/photo-booth-admin/issues/7)
- [P1/P2: Device alerts, configuration rollout and maintenance](https://github.com/qigao/photo-booth-admin/issues/8)

The foundation PR delivers the current dashboard and design only. Device connectivity, production identity, payments and operations remain open work.

Database/authentication increment: SQLite migrations, workspace-scoped HTTP access, admin/viewer accounts, CSRF-protected sessions, audit history and explicit legacy import. Issue #3 remains open for live-connection scoping and device-command auditing, delivered with #4/#5.

Device registry increment (#4): physical locations/devices, globally unique serials, detail/edit/filter UI, and hashed provisioning credential lifecycle are implemented. Actual broker enrollment, heartbeat and live status remain #5; no real hardware connectivity is claimed.
