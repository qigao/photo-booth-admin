# MQTT runtime implementation

Issue #5; stacked on device registry PR #11.

1. Add persisted versioned heartbeat/result events and diagnostic commands with transactional audit, dedupe, expiry and role/workspace checks. Verify failures first.
2. Run an Aedes broker over `/mqtt` WebSocket on the existing loopback HTTP server. Require device credentials, clean sessions, exact device topics and no retained messages. Revalidate credential versions on every operation and disconnect revoked sessions. TLS terminates at the HTTPS reverse proxy in production.
3. Add authenticated same-origin `/live` snapshots and reconnect, with session revalidation, bounded payloads and slow-client disconnection. Keep command mutations behind existing HTTP CSRF controls.
4. Add device status/history UI and a credential-driven CLI simulator for success/failure/timeout/duplicate/reconnect. Protocol remains provisional until hardware is known.
5. Verify real MQTT/WS integration, negative authorization, persisted replay and timeout behavior, build, independent review and draft PR. Keep durable broker clustering and hardware validation out of this local single-process milestone.
