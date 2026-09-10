# Actionable operations notifications

Tracks #38, #43 and #67 A8. The shared icon-only notification window now supports explicit user-specific read status and opening the exact alert with related work orders. The Operations page still has no inline notification form.

The backend applies current location grants before listing, paging and counting. Pages contain 100 notifications; unread counts cover all accessible records, including those beyond the old 500-row listing limit. WebSocket snapshots carry the full unread/total counts. First-page rows and pagination follow live updates; later-page rows stay stable while being read. Read status is not alert acknowledgement, hardware recovery or ticket resolution.

Message detail presents Open alert and Mark as read. The read form uses Alpine AJAX and the existing session CSRF token. Its endpoint reauthorizes the notification's historical location inside the write transaction and responds with a small no-store fragment. Reads affect only the current user. The client ignores a delayed response when the message was closed, replaced by another message, or access was revoked. Existing event-stream revocation clears dialogs.

The full unread count is shown in the badge tooltip; the compact badge remains capped at 99+. Unread entries are explicitly labelled. Pagination navigation preserves the dock opener and uses the same AJAX loader. A 100→101 live transition creates an Older notifications link without requiring the window to be reopened. Dynamically created navigation uses Alpine's full `x-on:click.prevent` attribute.

Validation: build/type checks; 282 backend tests; 15 Chrome browser tests. Domain coverage includes 607 notifications, seven pages, scope revocation and per-user counts. HTTP coverage includes CSRF, scoped read rejection and filtered alert links. Chrome generates 100 notifications through fault observations, receives the 101st while the window is open, navigates the newly available page, marks a message read without navigating away, and delays another read response until a different message is open. It checks that the stale response does not replace current actions and follows the alert link. Existing logout/revocation event tests remain passing.

No schema migration. External notification channels and delivery acceptance remain separate configuration/integration work. The broader #38 roadmap and production gates remain open.
