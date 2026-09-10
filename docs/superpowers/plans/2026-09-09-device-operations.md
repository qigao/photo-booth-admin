# Device operations implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development for independent implementation and review.

**Goal:** Implement #43: trustworthy device readiness, deduplicated alerts and scoped repair workflows.

**Architecture:** Persist component observations separately from connectivity and operator work orders. Evaluate alerts only during a healthy observation window, and retain work-order history independently of device recovery. Use private, bounded attachments and durable in-app notifications.

**Tech Stack:** TypeScript, SQLite, Express/EJS, Alpine, MQTT over WebSocket.

**Spec:** [Dealer roadmap](../../dealer-roadmap.md), [Issue #43](https://github.com/qigao/photo-booth-admin/issues/43).

## Constraints

- Actions use native modal dialogs; pages list evidence and status.
- Authorize each action and historical location scope together; scope before counts, notifications and attachments.
- Broker/data interruption means unknown, not a hardware fault. Human ticket closure cannot modify telemetry.
- Simulated observations and tickets are visibly separate from physical evidence.
- No external notification sends without configuration and explicit authorization.

## Task 1: Operational store

Files: `src/operations.ts`, migration 16 in `src/database.ts`, `test/operations.test.ts`.

- [x] Persist runtime observation health and fresh component snapshots.
- [x] Compute connectivity, component health and readiness independently.
- [x] Add offline, printer, camera, paper and upload alerts with threshold, recovery, dedupe, silence and escalation.
- [x] Add scoped work orders, assignment eligibility, processing notes, resolution, closure and reopening.
- [x] Add bounded private attachments and audited access; durable in-app notification/read state.
- [x] Test persistent faults, flapping, interruption, recovery, duplicate evaluation and cross-location access.

## Task 2: MQTT and runtime integration

Files: `src/devices/telemetry.ts`, `src/devices/types.ts`, `src/devices/store.ts`, `src/devices/runtime.ts`, `src/simulator.ts`, `test/operations-mqtt.test.ts`.

- [x] Parse optional strict `components` heartbeat payload; missing values remain unknown.
- [x] Persist per-component observation time; stale data cannot claim readiness.
- [x] Observe broker lifecycle and evaluate alerts after successful telemetry commit and during healthy ticks.
- [x] Simulate healthy/fault component states without claiming physical verification.
- [x] Test real MQTT receipt, source separation and broker interruption behavior.

## Task 3: Operations UI and delivery

Files: `src/operations-routes.ts`, `views/operations/page.ejs`, store/app/sidebar integration, HTTP tests and documentation.

- [x] List alerts, work orders and notifications with scoped filters.
- [x] Use modals for report, assignment, notes, attachments, transitions and silence settings.
- [x] Enforce HTTP/CSRF and private attachment permission checks.
- [x] Build, run full tests, review, back up and rehearse migration before local update.
- [x] Create draft PR based on #53; update #43/#38 without merging or closing incomplete acceptance gates.
- [x] Record real browser and hardware acceptance separately from automated tests.

Actual browser/hardware acceptance remains open; automated evidence is documented in `docs/dealer-operations.md`.

Delivery: draft PR #54 (`feat/dealer-operations`, base `feat/dealer-settlements`), 135 tests/build pass, schema v17 local smoke pass. User creation revised to direct independent accounts under #39.
