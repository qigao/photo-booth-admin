# New dealer owner sign-in

Tracks #38/#39/#49. Extend platform creation fixture with a separate anonymous Chrome context.

- [x] Login using newly issued initial password; require password screen even when navigating directly to devices. Replace password and assert first-change flag clears.
- [x] Verify new owner reaches its workspace, cannot read foreign device or platform page, old password fails, replacement password works.
- [x] Focused/type/full browser verification, review and bounded docs; draft PR on #89. No live accounts or credentials changed.

Evidence: focused platform scenario, full Chrome27/27 and typecheck pass. Independent review found no important gaps. Tests/docs only; existing-session invalidation and all cross-workspace paths are outside this evidence.
