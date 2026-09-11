# Manual supplies safety

Tracks #76/#44/#38. Execute inline with TDD, migration/recovery verification and independent review.

- [x] Add failing persisted replay tests for stock, replacement and inspection: same key/no duplicate effects; conflicting payload; revoked permission; stale stock/load/profile/custody; reopen database and retry.
- [x] Add schema v26 operation ledger and transactional manual mutation API. Fresh authorization precedes replay; stable fingerprint binds actor/action/payload/expected state. Successful effects and stored result commit together. State hashes detect obsolete forms; GET only computes state, no writes.
- [x] Require operation identity and expected state on all three HTTP mutations; emit per-form keys and selected target state in modal forms. Existing trusted domain primitives remain internal mutation building blocks.
- [x] Verify actual browser replay, stale tabs and revoked forms, full tests/build and v25 backup migration preservation. Document and deliver draft PR plus issue updates; migrate local service only after recovery evidence.
