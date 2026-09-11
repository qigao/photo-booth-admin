# MQTT upgrade contract

The Go service at `C:\projects\photo-booth\PicImpact\backend` is the reference implementation for the MQTT upgrade. The copied `web-backend` package must keep the protocol rules below stable while HTTP clients are migrated.

## Canonical topics

| Direction | Topic |
| --- | --- |
| Device event to backend | `{domain}/service/{client}/{camera|trident}/event` |
| Backend command to device | `{domain}/groups/{group}/devices/{device}/{camera|trident}/command` |

The Go topic parser rejects invalid segments, wildcard device names, unknown suffixes, and topics outside the canonical tree. The old Node broker uses `v1/{workspace}/devices/{device}/events` and `/commands`; that format is legacy-only and requires an explicit compatibility adapter during fleet migration.

## Command envelope

Station commands use `picimpact.station.command.v1` with `kind: "command"`, a supported `type`, `message_id`, `operation_id`, `correlation_id`, `causation_id`, `aggregate_id`, `generation: "station-command-v1"`, a positive `aggregate_sequence`, and a JSON `payload` object. The backend generates the identity fields; clients submit an operation and command payload, not an arbitrary MQTT message.

Supported baseline command types include `start_app`, `stop_app`, `restart_app`, `status_app`, `package_sync`, `print`, `config_update`, photo-template sync/delete, screensaver list/delete, and background list/delete. New types require a protocol test and device compatibility entry.

## Delivery and safety rules

- Outbound messages receive a positive `expires_at` Unix timestamp when absent; expired inbound messages are rejected.
- Device commands use QoS 1. Event messages use the Go service's topic-derived QoS policy.
- Topic filters are validated according to MQTT wildcard placement rules.
- Principal/ACL scope is derived from operator, group, device, and policy role; the persisted `tenant_id` is the compatibility name. A browser or miniapp cannot select another operator's topic.
- Outbox records are retried on reconnect and traced for inbound/outbound diagnostics.
- Browser realtime is a separate authenticated application WebSocket. It receives operator-scoped `device.runtime` events and sends typed `station.command` or `station.command.broadcast` envelopes. It is not a browser MQTT credential channel.

## Compatibility test vectors

The migration must test at least:

1. valid camera and trident event topics;
2. valid station command envelope and operation correlation;
3. expired envelope rejection;
4. wildcard/foreign/unknown topic rejection;
5. operator-scoped `device.runtime` WebSocket delivery;
6. reconnect/outbox replay without duplicate command completion.

Any legacy Node message accepted during migration must be translated into this contract, logged with a compatibility marker, and covered by a removal ticket. Silent protocol forks are not allowed.
