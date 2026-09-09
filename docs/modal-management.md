# Device workspace and modal actions

Device management uses a normal detail subpage. The page shows three current-state cards, one next-step explanation, the latest check and basic device information. Device list and map Details links navigate to that page.

Daily actions are Edit device and Run check. More options contains physical-device connection, simulation and deletion. Each action opens one focused native modal; direct action URLs load the detail page with that modal open. Creation forms for bookings, locations and device registration remain modal. Read-only tables, filters and navigation remain on their pages.

Action saves return to the updated device page. Credential issuance displays its one-time secret inside the same action modal. Closing or returning asks whether it has been saved; close/page exit clears the secret. Pending requests lock the action; unsaved edits are guarded. Errors remain inside the modal.

The detail page receives authenticated backend live updates and has a periodic status fallback. History disclosure/focus survive status replacement. Maps refresh backend status every five seconds, including popup/device-list text while controls are open, without replacing form drafts. Reported simulator firmware is clearly labelled as simulated telemetry.

Browser status access uses the existing HttpOnly session and workspace scope, not MQTT passwords. Backend simulation owns a temporary per-device credential, expires after fifteen minutes, and does not provision or replace physical credentials. See [MQTT](mqtt.md).

Validation: real MQTT simulation to device/map status, failure/stop/expiry/credential-change cases, scope/CSRF protection, secret non-replay, action fragment authorization and form containment. Independent static review completed. Browser click, keyboard and responsive visual verification is pending because no browser is connected.
