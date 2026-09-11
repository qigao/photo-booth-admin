# Overview and event windows

Overview is the single landing page; /dealer redirects there. Its income metric is today's CNY MQTT-reported payments in Asia/Shanghai, before refunds/fees/reconciliation. Analytics retains aggregate comparisons; transaction history stays on device data and order/photo pages. Previous dealer report/detail APIs remain available for financial evidence links.

The floating dock contains only accessible icons and counts. MQTT activity, operations notifications, locations and devices open native dialogs. MQTT/notification entries open a second message dialog. Escape and close controls restore focus. The dock can be hidden and reopened. On map pages, the location icon opens the map's list dialog; selecting map actions closes that list first.

Alpine AJAX 0.12.7 is served locally before Alpine. New window requests use its $ajax helper, with an AbortController, timeout and per-open request identity. Closing, replacing, revoking access or ending the session cancels requests and rejects late merges. Existing business forms keep their current HTMX/native form behavior; no wholesale framework migration is claimed.

/events uses browser-native WebSocket and the existing ws server. The backend consumes authenticated MQTT events, persists them, then sends sanitized scoped snapshots (not broker credentials or raw payloads). It checks Origin and session on upgrade, reevaluates permissions on updates, limits sockets and backpressure, and sends a 15-second keepalive snapshot. The client reconnects with bounded jitter/backoff; access changes clear open message windows. Financial MQTT entries additionally require analytics.read. Operations notices reuse the existing notification store. Latest message windows are bounded to 100 entries.

## Background demonstration process

The server owns an optional supervised background simulator. It is not started from the business UI. Configure the server process with:

```
FRAME_DATA_SOURCE=simulation
FRAME_SIMULATOR_ACTOR=an-existing-authorized-account@example.test
FRAME_SIMULATOR_DEVICES=explicit-test-device-id,another-test-device-id
```

Only listed unprovisioned test devices with device.simulate permission are eligible; no physical credentials are replaced. The daemon renews expired MQTT leases, sends heartbeats, creates an order each minute and periodic partial refunds. Orders have zero photos until actual objects are supplied; it never invents S3 links or charges a provider. Shutdown stops and awaits connecting clients. Without simulator configuration it is off; ordinary reports default to device/channel records. Use a demonstration deployment/database for daemon mode. Source classifications remain persisted and isolated even though business controls no longer show source selectors or simulator controls. Explicit historical/API source filters remain for compatibility.

## Verification

Run npm run build, npm test and npm run test:browser (FRAME_BROWSER_CHANNEL=chrome for installed Chrome). Tests cover MQTT daemon-to-WebSocket forwarding, origin/session rejection, workspace/location/financial isolation and revocation, default source values accepted by settlement/operations domains, and actual browser AJAX/dialog/late-response behavior. Desktop/mobile Overview screenshots were inspected.
