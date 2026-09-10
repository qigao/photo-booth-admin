# Deployment acceptance

## Application configuration

Set `NODE_ENV=production` and `FRAME_PUBLIC_ORIGIN=https://admin.example.com` (replace with the actual public host). The value must be the exact browser origin: no trailing slash, credentials, path, query or fragment; use lowercase hostname and omit default port 443. A non-default HTTPS port is supported. Invalid configuration fails before opening the server database. Development without an explicit origin retains local HTTP behavior.

Production session cookies have Secure, HttpOnly, SameSite=Strict and Path=/ attributes. TLS terminates at an operator-managed reverse proxy; the Node server listens on 127.0.0.1. Keep the backend port private. Proxy the original browser Origin unchanged, and support WebSocket upgrades for `/live` and `/mqtt`. Browser `/live` access requires the configured origin and a currently authorized session; MQTT clients authenticate separately using device credentials. Device credentials must remain outside browser responses.

The application does not trust forwarded client addresses. Consequently, requests behind the local reverse proxy share its IP-based login rate limits. MQTT upgrade attempts also share the socket-address limit (120 per minute), including clients behind that proxy. Do not enable blanket `trust proxy` to bypass this limitation: selecting a trusted proxy topology and testing spoofed forwarding headers remains a deployment gate. Use the confirmed pilot concurrency to determine whether an explicit trusted-proxy configuration is necessary.

## Evidence required on the actual endpoint

Record the deployed commit, hostname, TLS termination topology and operator/date, without copying secrets or signed photo links into GitHub. Verify HTTP redirects at the proxy, valid HTTPS certificates, Secure cookie issuance and login/logout, valid-origin browser WSS connection/reconnection, foreign-origin rejection and device MQTT reconnect/replay. Verify the backend cannot be reached publicly. Confirm proxy idle timeouts against device heartbeats and representative long-lived connections. Test login limits for independent users behind the chosen proxy topology.

Use `/health/live` for process liveness and `/health/ready` for database/broker readiness; neither proves payment or storage readiness. Platform diagnostics are described in [health.md](health.md). The server retains a bounded local health journal beside the database, in addition to its in-memory transition buffer. Check `history.persistence` before treating transitions as saved. This local file cannot detect its own process/host failure, and this repository does not send external alerts. Verify an external monitor can consume transitions and notify the configured operator.

## Storage and recovery

Use separately scoped S3 application credentials for the configured photo prefix. Record actual read/write/delete access as applicable; do not assume a successful HeadObject proves backup, version or lifecycle permissions. Application bucket version/lifecycle inspection returned403; subsequent [operator inspection](storage-acceptance.md) found no versioning status or lifecycle configuration and confirmed the current read/delete prefix policies. Rotation acceptance requires installing a replacement credential securely, verifying required application operations, then retiring the old credential and checking it fails. Do not publish credential values in issues or logs.

Follow [recovery.md](recovery.md) using an isolated destination first. Before restoring public service, reconcile changes since the snapshot, including account/session revocations, deleted photo collections and provider-side payment/refund facts. Keep external photo objects and protected secret configuration recoverable separately. Confirm RPO/RTO and load targets before recording a successful pilot acceptance.

## Current evidence

Automated application tests cover canonical-origin rejection and HTTPS cookie/CSRF behavior through a local HTTP backend. Existing MQTT tests cover authenticated browser connections and rejected origins. These are application-level simulation checks, not an actual certificate/proxy/browser deployment test. Actual S3 application credential rotation and a manual photo restore have been verified for the existing demonstration prefix; see [storage acceptance](storage-acceptance.md) for the exact scope. Production dealer-prefix provisioning, actual HTTPS/WSS deployment and target-based pilot acceptance remain open under #49. Required integration inputs are listed in [pilot integration gates](pilot-integration-gates.md).
