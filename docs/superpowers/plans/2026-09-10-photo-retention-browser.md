# Retention browser acceptance

Tracks #38/#46/#49. In-memory store, injected deleter, no S3 mutations.

- [x] Set retention and link policy via modal; open cleanup in second tab, hold collection and prove old cleanup409 without deletion.
- [x] Release hold via modal, confirm cleanup; inject second-object failure and verify pending state. Retry through modal; first object is not deleted twice, final collection deleted.
- [x] Run focused/full Chrome and typecheck; review, bounded docs and draft PR on #84. Production backup/version deletion and clock expiry remain open.

Evidence: full Chrome25/25 and typecheck passed. Independent review refinements assert exact policy and both photo states; focused test passed afterwards. SQLite policy row is normalized to an ordinary object for deep equality. Tests/docs only, no runtime restart required.
