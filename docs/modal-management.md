# Modal management

All administrative create/edit/action forms live inside native dialog windows. Pages keep summaries, read-only lists, maps and filters. Authentication and sign-out are outside this rule.

- Overview, Locations and Devices share the device-management dialog. Ordinary device links open it without navigation; modified clicks/direct URLs open the fleet page with that dialog already displayed.
- Device status and diagnostics history are live while its detail content is mounted. Editing registration, issuing/rotating/revoking credentials, running diagnostics and deleting a device are disclosed within that dialog.
- Existing booking, location and device registration dialogs remain the entry points for creation.
- The credential secret appears only in the issuance response. Leaving asks whether it has been saved; closing removes the content. Secrets are not put in URLs or storage.
- Device requests lock controls and closing until completion. Failed requests stay in the dialog. Unsaved registration edits are guarded before leaving or replacing them with another operation.
- Closing stops the live WebSocket, aborts fragment requests, releases HTMX listeners and refreshes the fleet/map after changes. A nested map device list closes after a detail mutation to avoid stale actions.
- Role, workspace and CSRF checks apply to fragments and modal submissions just as they do to normal requests. Viewers can inspect status, without management forms.

Validation covers direct-page dialog containment, all management forms across pages, fragment authorization, secret non-replay, modal JSON save and credential issuance. Browser click, keyboard/focus and responsive visual checks remain pending when a browser is available.
