# MQTT Message Lifecycle Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan.

**Goal:** Make the existing single-backend MQTT pipeline bounded and recoverable while delivering operations notifications immediately through WebSocket with HTTP reconciliation.

**Architecture:** Keep MQTT as the device transport, PostgreSQL as the durable truth, and the in-process tenant-aware WebSocket hub as a best-effort notification channel. Add a bounded retention worker, server-enforced ACK classification for critical events, and client refresh triggers on notification events and reconnects.

**Tech Stack:** Go 1.25, GORM, PostgreSQL/SQLite tests, Gin, Paho MQTT, React 18, TypeScript, Node test runner.

**Spec:** `docs/mqtt-message-lifecycle.md`

**Global Constraints:** No Redis/Kafka/NATS, no multi-backend coordination, no deletion of business facts, no per-message production logs, and no unbounded delete loop.

---

### Task 1: Add bounded retention policy and pruning service

**Files:**
- Create: `web-backend/internal/services/messageretention/service.go`
- Test: `web-backend/internal/services/messageretention/service_test.go`

1. Write failing SQLite tests for parsing positive retention durations and batch sizes, retaining rows at/after the cutoff, deleting old trace/record/notification rows, and removing notification-read rows with deleted notifications.
2. Run `go test ./internal/services/messageretention -count=1` and verify RED.
3. Implement immutable `Options`, safe defaults (7d/90d/180d, hourly sweep, bounded batch), environment parsing, and `PruneOnce` using ID subqueries with `LIMIT`.
4. Limit each sweep to one configured batch per table so a sweep cannot monopolize the database.
5. Re-run the package tests and commit.

### Task 2: Start retention safely and reject expired MQTT traces

**Files:**
- Modify: `web-backend/cmd/server/main.go`
- Modify: `web-backend/internal/services/messaging/mqtt.go`
- Test: `web-backend/internal/services/messaging/mqtt_test.go`
- Modify: `deploy/eu/.env.example`

1. Add a failing messaging test proving an expired inbound envelope neither reaches the handler nor creates a raw topic trace.
2. Move accepted-message tracing after expiry validation and make any trace failure non-fatal, as it is diagnostic data.
3. Parse retention environment configuration during startup, fail closed on invalid values, run one asynchronous initial sweep, then use the configured ticker. Log only deleted-row summaries and sweep errors.
4. Document production defaults in the EU environment example.
5. Run messaging/service/server tests and commit.

### Task 3: Enforce ACKs for critical device events

**Files:**
- Modify: `web-backend/internal/api/device_record_ack.go`
- Test: `web-backend/internal/api/station_runtime_test.go`

1. Add failing tests showing an order/payment/print/command-result or fault event is persisted with `AckRequired=true` and ACKed when the producer omits the flag; ordinary heartbeat remains unchanged.
2. Implement a small explicit critical-event classifier and combine it with the producer flag.
3. Preserve duplicate-event semantics: identical replay ACKs; conflicting replay fails.
4. Run the focused API tests and commit.

### Task 4: Broadcast durable operations notifications

**Files:**
- Modify: `web-backend/internal/api/operations.go`
- Modify: `web-backend/internal/api/realtime_ws.go`
- Test: `web-backend/internal/api/operations_lifecycle_test.go`

1. Add a failing test registering a tenant-scoped realtime client, creating a notification, and expecting exactly one `operation.notification` event; a deduplicated insert must emit none.
2. Return insert `RowsAffected` from the `ON CONFLICT DO NOTHING` operation and broadcast only after a successful new commit.
3. Emit a stable event ID, tenant/operator ID, alert/device/location metadata, readable message, status, and millisecond timestamp without embedding raw MQTT payloads.
4. Run focused API tests and commit.

### Task 5: Refresh notification truth on WS events and reconnect

**Files:**
- Modify: `web-frontend/src/realtime.ts`
- Modify: `web-frontend/src/App.tsx`
- Modify: `web-frontend/src/AlertBar.tsx`
- Test: `web-frontend/test/realtime.test.ts`

1. Add a failing reducer test for a normalized `operation.notification` message and operator filtering.
2. Accept that event in the bounded status stream.
3. Add an incrementing notification refresh version in `App`: increment on matching notification messages and every socket open.
4. Pass the version to `AlertBar` and include it in the HTTP load effect dependencies. HTTP remains authoritative for unread counts and paginated contents.
5. Run frontend tests and typecheck, then commit.

### Task 6: Full verification and handoff

**Files:**
- Verify: all changed files

1. Run `gofmt` over changed Go files.
2. Run `go test ./...` in `web-backend`.
3. Run `npm test` and `npm run build` in `web-frontend`.
4. Run repository `npm test` to protect the EU compose and legacy contract checks.
5. Review `git diff --check`, `git status --short`, and the final diff for secrets or unrelated changes.
6. Use `superpowers:verification-before-completion`, then commit any final documentation/config updates and present merge/deploy options.
