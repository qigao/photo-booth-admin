# Unified overview and event center

User scope: merge duplicate Overview/Dealer home; retain today income, online/total fleet and read-only map. Icon-only launchers open dismissible dialogs for MQTT activity, operations notifications, locations and devices. No inline device history/orders/photos. Use Alpine AJAX for new asynchronous HTML requests and native WebSocket for scoped live messages. Generate synthetic observations in a backend daemon, not browser controls; preserve source isolation.

1. Add a scoped event snapshot module and authenticated /events WebSocket using existing origin/session/backpressure limits. Test unauthenticated and cross-scope access and revocation.
2. Add Alpine AJAX as pinned dependency, served locally before Alpine. Add common icon launchers and accessible dialog shell; server renders bounded escaped message/list fragments. WebSocket updates counters and live state without exposing credentials. Reconnect with bounded backoff, stop on authentication closure.
3. Replace duplicate home navigation with Overview; redirect legacy /dealer landing while retaining report/details APIs. Add authorized today revenue and online/total metrics; remove detailed links/cards from Overview/Analytics. Map lists use the same dialog pattern.
4. Remove visible simulation controls/labels and source selectors. Set display source in backend configuration; retain source fields internally. Add opt-in daemon supervising authorized test-device MQTT leases and generated transactions. Never auto-provision or mutate physical devices.
5. Verify scoped server tests, real MQTT-to-WebSocket forwarding, browser icon/dialog/AJAX behavior, responsive layout and relevant existing tests. Track in new GitHub issue and draft PR, no merge.
