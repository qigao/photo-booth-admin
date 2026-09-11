# Scoped relocation picker

Tracks #38/#40/#49. Execute inline in the existing isolated dealer worktree.

- [x] Add Chrome regression: manager scoped to source and destination sees named destination select, excluding current/hidden locations; submit and verify persisted custody/history. Revoke destination permission after opening the modal and assert rejected submission leaves custody unchanged.
- [x] Supply `relocationLocations` from `store.devices.locations(actor.workspaceId, store.scope(actor, 'device.transfer'))`, exclude current location. Replace only same-dealer relocation input with required select and an empty-state message/disabled submit. Cross-dealer IDs remain explicit; no dealer directory exposure.
- [x] Run focused regression, build/typecheck and browser suite; independent review, bounded evidence and draft PR on #81. Physical activation and handover remain open.

Evidence: missing-select Chrome regression failed before change; focused and full 22-test Chrome suite pass, 9 lifecycle domain/HTTP tests pass, build/typecheck pass. Independent review found no important issues. Local server refreshed and authenticated lifecycle GET 200 includes the picker.
