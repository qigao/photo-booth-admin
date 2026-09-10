# Member creation correction

Tracks #38/#39/#49. Inline test-first extension of existing Chrome account flow.

- [x] Submit mismatched password after choosing clerk/location. Assert422 returns open modal with error, retained email/role/location and blank passwords; correction succeeds.
- [x] Preserve only bounded email and normalized role/scope/location IDs in creation error render. Include rate-limit creation error in same modal; do not change member editing here.
- [x] Focused/full Chrome, build/type/member HTTP validation, review and draft PR on #90. No live users created.

Evidence: missing-open-modal Chrome regression failed before fix, corrected account suite11/11 and full27/27 passed;12 membership/access tests and build/typecheck passed. Review found no important issues. Local authenticated members GET200 after service update. Workspace-wide scope and429 browser paths remain untested.
