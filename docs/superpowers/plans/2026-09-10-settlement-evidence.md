# Settlement Evidence Completeness Plan

> Execute inline with executing-plans and test-driven-development in the existing linked worktree.

Goal: prevent payable/receipt/verification from bypassing newly confirmed, unsynchronized, unreviewed or changed evidence in a bill period. Tracks #38 / #42 / #67 A6.

Architecture: a read-only scoped projection compares confirmed payment/refund facts with immutable ledger evidence and reviewed bill assignments. Run it inside the existing write transaction before financial progression; show exact gaps in bill details. No schema changes or alterations to frozen bill balances.

- [x] Add regression: review January bill; receive same-period refund; payable must reject before sync and until a supplemental bill is reviewed. Changed original evidence must reject too.
- [x] Run focused tests to observe intended failure.
- [x] Implement `billEvidenceGaps(bill)` and wire transactional progression and modal display. Include original-time/currency/location/source matching, and detect removed confirmed evidence from previously synchronized ledger entries.
- [x] Check scoped reads and unchanged GET state, independent review, full backend/browser tests and build.
- [x] Draft PR stacked on #70, update #38/#42/#67 and local service.

Period locks, controlled reopening and external provider completeness remain distinct tasks. This projection validates locally received confirmed evidence; it cannot assert that a provider sent every transaction.

Completed: independent review and cross-period regression fix; build, 282 backend tests and 14 Chrome tests passed. Schema remains 25. Full #38 goal remains open.
