# Integrated dealer pilot evidence

The commands and results below apply to the historical Node checkout at `1092089b97ef`. Current verification uses the [repository verification commands](../README.md#repository-tools-and-verification).

Run the isolated simulation suite from the repository:

```
npm run pilot:acceptance
```

The command runs the role/finance integration scenario and the MQTT load/recovery regressions. It creates only temporary databases and ephemeral loopback servers. It does not open the live database, contact a payment provider or write S3 photos. Temporary fixtures are removed at the end; use [pilot:load](pilot-load.md) for retained load/recovery artifacts. Capture the test output with the tested commit when recording acceptance evidence.

## Covered scenario

Two dealers have two shops each. Four synthetic devices publish orders through the real MQTT-over-WebSocket runtime. A client reconnects and replays an order without creating a second order. The accompanying load suite also verifies an offline-buffered order, exact persisted revenue, exclusive output directories and failure cleanup.

All seven assignable member roles are created independently through `POST /members`, with distinct emails and initial passwords. First-password replacement is required, mismatched confirmation fails and successful replacement removes the gate. Duplicate email across dealers is rejected without adding membership, and the old invitation route returns 404. Authentication sessions are created by the fixture: this scenario exercises password replacement and authorized HTTP requests, not the login form or browser cookie behavior. Existing authentication tests cover login separately.

The literal role matrix checks these routes for both dealers:

| Role | Devices | Order operations | Settlements | Members |
|---|---|---|---|---|
| Owner | Allow | Allow | Allow | Allow |
| Manager | Allow | Allow | Allow | Deny |
| Operations | Allow | Deny | Deny | Deny |
| Finance | Deny | Allow | Allow | Deny |
| Clerk | Deny | Allow | Deny | Deny |
| Viewer | Allow | Deny | Deny | Deny |
| Refund approver alone | Deny | Deny | Deny | Deny |

Roles other than owner are scoped to their first shop. Direct foreign-dealer order URLs are denied; hidden-shop URLs are visible only to the owner. A legacy read account retains its existing order-reading access without settlement access. Refund approver is supplemental: an explicit finance grant supplies order-reading access for the same shop before approval is attempted. This is a selected-route matrix, not exhaustive coverage of every application resource.

Platform authority is provisioned explicitly in the isolated fixture and tested separately. A dealer owner has no implicit platform role. A viewer with platform authority can enter platform administration without gaining finance or order access. Removing that platform grant through HTTP denies the next request.

## Finance and recovery evidence

A 2500-minor-unit simulated order initially appears as unconfirmed in reconciliation. An authorized manager confirms the simulated payment with exact-request retry, and an owner requests a 1000-unit refund. Self-approval fails; finance without approval authority fails; a separately authorized reviewer approves. Processing the simulated refund succeeds.

Reconciliation then reports a missing rule. Adding a 1% fee rule and syncing removes the scoped exception, while the other shop's unconfirmed order remains visible only to workspace-wide access. The bill has two ledger entries, gross2500, refund1000, fee25 and due1475. Manager review is denied; finance reviews and records a simulated receipt. `simulatedPaidMinor` is1475 while real `paidMinor` remains0. Cross-dealer bill access is denied, and the authorized export contains the simulation reference.

Disabling finance removes access immediately. Verified SQLite backup/restore preserves the independent accounts, disabled membership, successful refund and simulated-paid bill with exact amounts. The restored account still lacks settlement permission.

## Remaining acceptance

This command supplies repeatable HTTP/MQTT/SQLite simulation evidence for #49. Actual S3 application credential rotation for the current demonstration scope is recorded separately in [storage acceptance](storage-acceptance.md). Real browser clicks, focus and keyboard behavior, actual HTTPS/WSS proxy deployment, external alert delivery, physical device disconnection/persistent buffering and actual payment-provider/refund reconciliation remain separate gates. Confirmed device/concurrency/rate and RPO/RTO targets are still required; a local green suite does not establish production readiness or authorize a merge.
