# Locally confirmed settlement evidence completeness

Tracks #38, #42 and audit #67 A6. Extends #70 without changing schema 25 or rewriting frozen bill balances.

Before payable, receipt submission or receipt verification, the existing write transaction checks:

- Confirmed payments and successful refunds in the exact bill period have immutable ledger entries.
- Period ledger entries belong to this bill or another reviewed bill. Unassigned entries and entries held by another draft block progression.
- Live evidence still matches the ledger's amount, currency, source, order, historical location, status and timestamp, including records subsequently moved outside the period or removed from confirmed status.
- Refunds also validate original payment evidence outside their own period. Those dependencies do not need prior-period bill assignment to settle a refund-period bill.

A late same-period refund therefore blocks an already reviewed bill until synchronization and review of a supplemental bill. The original bill stays frozen; the supplemental bill records the additional refund balance. Different periods and sources do not create unrelated coverage gaps. Existing live difference and case-review gates remain in effect.

Bill details show the evidence IDs and required next steps. The projection is read-only; GET requests do not sync, create or review bills. It is not a provider reconciliation guarantee: events the provider has never delivered cannot be detected locally. Period locks, controlled reopening and externally reconciled statement completeness remain open requirements.

Validation: build and type checks; 282 backend tests and 14 Chrome tests. Regressions cover late refunds, supplemental draft/review coverage, changed original evidence, cross-period refund dependencies, receipt verification, source/period isolation and read-only projection. Chrome exercises the visible unsynchronized-evidence blocker and its removal after supplemental review. Independent review identified the cross-period dependency gap; it was regression-tested and fixed.
