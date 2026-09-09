# Cross-dealer handover browser evidence

Tracks #38/#40/#49. Execute inline with isolated Chrome contexts and in-memory store.

- [x] Exercise request, destination acceptance and source completion through named modals; inspect both actors, status and final custody.
- [x] Open completion before revoking receiver permission; verify refusal preserves accepted transfer and source custody, then restore permission and complete. Old source device page must reject access; recorded transfer remains visible to both participants. Verify Escape/focus and 390px completion dialog.
- [x] Run typecheck/focused/full browser suite, review, update bounded docs and publish draft PR on #82. No physical delivery, credential reconnection or production migration claims.

Validation: focused lifecycle browser 2/2, full Chrome suite 23/23 and typecheck passed. Independent review found no important assertion issues. Claims limited to lifecycle URL, transfer record, source location and destination custody; hardware/live-connection/photo gates remain open.
