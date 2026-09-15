# Field Operations Miniapp Specification

## Purpose

Provide onsite staff with a focused miniapp for device status, consumable replacement, and repair ticket handling. This is a separate application from the customer album viewer.

## Authentication and scope

- Use the existing operator username/password JSON login and Bearer JWT session.
- Accept `admin`, `super_admin`, and `printer_store` accounts; reject all other roles in the app and API routes.
- A non-super-admin remains limited to its current operator. The app has no operator switcher.
- Reuse the current WeChat/Alipay AppID and secret during initial registration; secrets stay in server environment and never ship in artifacts.

## Device maintenance

- Home displays paginated physical devices, current status, location, paper/ribbon remaining, low-stock state, provenance, and confidence.
- Unknown MQTT observations are displayed as unknown; the client never derives a copy count from missing values.
- Device detail offers modal `inspect` and `replace` actions. Replacement sends `source=device`, counted paper/ribbon values, expected revision, and a required reason.
- Replacement consumes location inventory server-side and returns a conflict when stock or revision is stale.

## Repair tickets

- Staff can open a ticket for a selected device with title, description, source `device`, and optional alert context.
- Ticket status follows the backend state machine `open -> assigned -> in_progress -> resolved -> closed`; the app exposes only valid transitions and shows server conflicts inline.
- Ticket and event lists use backend pagination.

## Deployment

- Build a separate `field-miniapp` artifact for WeChat and Alipay.
- Serve artifacts through a loopback-only Docker service and authenticated `/field-artifacts/` edge routes.
- Docker updates must not remove or recreate PostgreSQL/Flowie persistent data.
