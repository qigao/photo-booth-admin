# Isolated MQTT load rehearsal

The fixtures and commands below apply to the historical Node checkout at `1092089b97ef`. Current MQTT tests live in [the Go backend](../web-backend/README.md).

> Simulation runtime retired: device simulator services, manual payment/refund simulation endpoints and demo CLIs have been removed. The descriptions below of those paths are historical. Go dummy automatic payment remains supported; test-only fixtures and historical records are retained.

Run from the repository with Node and installed dependencies:

```
npm run pilot:load -- data/pilot-example 20 200 50
```

Arguments are a new output directory, concurrently connected synthetic devices, total scheduled orders, and aggregate requested orders/second. All arguments are required. The example is an illustrative workload, not a confirmed capacity target. Device count is bounded to 4..100, orders to device count..100000, requested rate to 1..10000 and scheduled duration to one hour. Existing output directories are refused. Parent directories must already exist.

The command creates its own database, two dealers, two locations per dealer and disabled-login fixture owners. It starts the real application MQTT broker on an ephemeral loopback port, issues fresh synthetic credentials, and sends simulation-labelled heartbeat/order messages via MQTT over WebSocket with QoS1. It accepts no external endpoint, existing database or credential arguments and does not read S3 configuration. It opens no browser and creates no external photo objects.

After the scheduled load, one device disconnects, reconnects, replays its first event and submits one offline-buffered order. Success requires exactly `orders + 1` persisted orders, exact per-dealer revenue at 2500 minor currency units/order, and denial of a cross-dealer order read. A consistent backup and independently restored database must pass file/table/integrity checks. This models an in-memory client buffer and a clean reconnect; it is not a physical device power-loss or persistent queue test.

## Outputs and interpretation

`report.json` is created only after workload, recovery and runtime teardown succeed. Database shutdown persistence failure is covered by a subprocess regression; sockets and the database still close and no success report is published. It contains simulation provenance, requested workload, observed throughput, load duration, acknowledgement P95 and scheduling-lag P95, accepted order/revenue totals and backup/restore timings. The report contains no credentials. The new directory also retains the generated database, backup bundle and restored copy for inspection. Failed runs exit nonzero and retain incomplete artifacts without a success report. Use another new directory for a retry; the command never cleans up an existing directory.

Throughput covers the scheduled load interval, excluding fixture setup, connection ramp, reconnect/replay and backup/restore. ACK latency measures local MQTT publish-to-PUBACK time; persisted totals are checked separately. Scheduling lag reveals when requested send slots cannot be met. Each client waits for its previous ACK, so the offered load can fall behind under saturation; inspect both achieved throughput and lag instead of interpreting the requested rate as delivered load. The client driver and broker share a process/event loop, so this is a reproducible application rehearsal rather than an independent network load generator. Snapshot/restore timing is not service RTO, and this short generated dataset is not representative of a long-running production database.

The normal broker policies stay enabled: 120 events per device per minute and 120 MQTT upgrades per source address per minute. Heartbeats, replay and buffered orders consume the event quota too. Workloads exceeding policy can fail; no limiter bypass is supplied. The initial connection ramp is sequential, followed by concurrent traffic. TLS, proxies and external network latency are outside this loopback run.

## Evidence recorded locally

A 20-device / 200-order / 50 requested orders-per-second run on 2026-09-13 (main `d2399c2`) accepted 201 orders including the offline-buffered order, with 502500 minor units and no duplicate revenue. Observed throughput was 50.10 orders/second, ACK P95 14.3 ms and scheduling-lag P95 15.3 ms; backup and isolated restore verified schema 31. The retained artifacts are under `data/pilot-current-20260913/` and contain no credentials. These values describe that single local run only. A 4-device / 500-order burst exceeded normal event limits, exited nonzero and produced no success report.

All-role HTTP/browser access, refund approval and channel reconciliation remain separate pilot checks. Confirm device/concurrency/peak-order and RPO/RTO targets before treating any workload as acceptance. Actual hardware, provider, TLS/WSS deployment and browser interaction evidence remain open in #49.
