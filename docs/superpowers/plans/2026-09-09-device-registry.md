# Device registry milestone

Issue #4, stacked on database/authentication PR #10.

Scope: workspace-owned locations and physical device records, unique normalized serial numbers, model/location assignment, registration/update, search/filter/detail pages, hashed one-time-displayed credentials with rotation/revocation, and transactional audit records. Only administrators mutate; viewers may inspect their workspace's records. Telemetry, firmware/config reports, online state and actual broker enrollment remain #5; no simulated online state is shown.

- [x] Write failing registry and HTTP tests: uniqueness, tenant isolation, role/CSRF checks, credential lifecycle, persistence and validation.
- [x] Add migration 2 and a focused device repository sharing the platform database.
- [x] Add routes, daisyUI forms/detail pages and HTMX filters; link the existing navigation.
- [ ] Verify build/tests and compiled routes; review and open a stacked PR; update issue criteria with precise remaining MQTT integration scope.

Verification: strict build and eight integration tests pass, including the v1-to-v2 migration, credential hashing/persistence/rotation/revocation, audit rollback, isolation, role/CSRF enforcement, serial pattern validation and HTTP fragments. Compiled registry smoke checks pass. Independent review found no blocking defect; its serial-pattern finding was fixed. Browser visual/click verification remains unavailable.
