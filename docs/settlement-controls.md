# Settlement review and receipt controls

Tracks #67 A5–A6 and #42. This is a partial audit remediation, stacked on the payment/print/refund work.

A bill creator cannot review their own bill, including workspace owners. Existing location-scoped `settlement.review` authority remains required on every mutation, including retries. Another independently created finance account reviews and freezes the draft.

Receipt submission records the full absolute balance in integer minor units, matching currency, direction, bank reference, actual Shanghai receipt date/time and reason. Negative balances mean dealer repayment; zero balances require a zero-close record. Future and impossible dates are rejected. Submission keeps the bill payable and its balance pending; it does not move money.

Another finance user verifies the receipt against an external statement or rejects it with a reason. The recorder cannot perform either action. The exact receipt request key binds decisions to the evidence displayed, so a stale modal cannot decide a replacement receipt. Rejected evidence remains in the bill and CSV export when a replacement is submitted. Reference and request-key reuse is blocked across current and rejected receipts in the same workspace and evidence source, including other locations and currencies.

Verification alone marks the bill paid, simulated-paid or zero-settled. Simulation totals remain separate from channel settlement. All mutations and their audits share a SQLite transaction. Live reconciliation for the bill's location, source, currency and exact period is checked before payable, submission and verification. A discrepancy arising after submission therefore blocks verification; rejection remains available.

The existing JSON payment field holds pending, rejected and verified receipt evidence. Schema version remains 24; historical terminal bills and their totals are unchanged and retain database immutability. Their detail view explicitly says when independent verification was not recorded. No review history is backfilled or invented.

The detail modal emphasizes due and pending amounts, with collapsed fee and calculation details. Receipt capture, verify, reject, adjustments and bill actions all use modal dialogs. Native dialog behavior supports Escape and returns to bill details. Desktop and 390 px layouts were checked in Chrome.

## Remaining audit work

- Separate cashier/preparer/verifier permission templates; current controls enforce account separation within the existing finance capability.
- Partial bank receipts, allocated bank-statement reconciliation and automated payment-provider evidence ingestion.
- Persistent discrepancy cases, assignment and independently approved resolution are implemented in [reconciliation cases](reconciliation-cases.md). Evidence-bound waivers remain separate work.
- Period locks, completeness checks for unsynchronized or late evidence, and controlled reopening. The live difference gate does not establish a closed accounting period.
- A7–A9 overview financial definitions, notification action links/read state, and audit search/export.

## Validation

`npm run build`, 276 backend tests and 13 Chrome browser tests passed. Tests cover self-review rejection, pending balances, exact amounts/currency/calendar dates, stale decisions, rejection history, duplicate references, live discrepancies, terminal legacy compatibility, role/scope/CSRF, and backup/restored settlement evidence. No physical bank transfer or production deployment was performed.
