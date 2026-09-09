# Dealer service center

Issue #48 connects recorded warranties, replenishment requests and the existing repair-ticket workflow. Open `/service`, or use Warranty & service from a device page. `/service/help` provides the operating instructions. All management actions use dialogs.

## Recorded warranty and repair history

A device without warranty information shows unknown coverage. Recorded start/end calendar dates are inclusive and must be valid, with start no later than end. Contact details and notes are operator-entered information; the application does not verify manufacturer coverage. Changes require a reason and the revision being edited. A stale edit is rejected instead of overwriting another administrator's change.

Warranty revisions and service associations preserve the workspace, location and device custody under which they were recorded. Forms identify both the expected revision and expected custody, so an old open form cannot overwrite terms recorded after relocation or a later return. Device transfer does not expose the previous dealer's contacts to its new owner. Previous records remain available within their historical permissions, including a custody with only a linked ticket and no warranty. Historical links retain location and custody rather than silently reopening current records. Editing belongs to current custody. Physical and simulated service records are labeled and kept separate.

Repair history uses existing Operations tickets. Linking a ticket does not create a second repair status or automatically change the ticket. The association preserves the relevant warranty revision and, when selected, the replenishment request. Ticket links require the corresponding ticket permission as well as service access. A matching device ID alone cannot attach a ticket from another workspace, location, source or ownership epoch.

## Replenishment lifecycle

Requests record the receiving location, model, source, paper/ribbon quantities and reason. Quantities use the existing inventory units, not packages or rolls unless that is the configured unit. The receiving location and quantities are immutable once submitted. Moving an associated device never redirects its outstanding shipment to another location.

| Current status | Allowed next status |
| --- | --- |
| Submitted | Confirmed, rejected, cancelled |
| Confirmed | Shipped, cancelled |
| Shipped | Received, cancelled |
| Received, rejected, cancelled | None |

Shipping records a manually supplied carrier/reference. Receiving requires a receipt reference and confirmation of the complete requested quantities. Partial receipt is not supported in this version: if quantities differ, do not confirm receipt; resolve the discrepancy through the existing repair/service ticket. Cancelling a shipped request requires a return or failed-delivery explanation. Cancellation never subtracts inventory, and a received request cannot be cancelled.

The application records these facts; it does not place supplier orders, send external notifications, charge a card or verify a carrier. Simulation updates only simulated inventory.

## Atomicity and permissions

Every mutation uses a request key and canonical input comparison. Retrying identical input returns its original result; reusing a key with different input fails. Authorization is checked again before a retry returns information. Status transitions also compare the expected revision, so competing changes cannot silently overwrite one another.

Receiving requires both `service.manage` and `supplies.manage` at the receiving location. The transition, stock increment, supplies history and audit evidence share one SQLite transaction. A failure rolls them all back; a duplicate successful receipt cannot increase stock again. Invalid quantities and integer overflow fail before commit.

`service.read` and `service.manage` retain their own role/location pairs. Ticket disclosure and linking additionally respect ticket permissions. Platform access does not automatically grant access to dealer service data. User accounts remain independently created; no invitation flow is involved.

Read pages do not write audit events or synchronize stock. Lists paginate, untrusted text is escaped and all forms require CSRF validation. Historical records remain scoped after device relocation or transfer.

## Recovery and acceptance

Before applying migration 23, make a consistent SQLite backup of schema 22, migrate a copy and compare the original business columns, integrity and foreign-key checks. The migration adds service records without manufacturing warranty or purchase history. Restoring the prior application requires its matching database backup; retain the newer database separately to avoid discarding newly recorded receipts.

Automated tests, local simulation and actual browser acceptance are separate evidence. Do not treat a recorded shipment as supplier confirmation, a simulated receipt as physical stock, or a green draft PR as production deployment. Browser, hardware and payment-provider gates remain tracked under #38/#49.

Validation on 2026-09-09: all 230 tests and the full build passed, including 14 new service tests. Independent review fixes cover stale custody forms, old-custody ticket matching, ticket-only history, historical navigation, warranty pagination and visible revision associations. Schema 22→23 rehearsal preserved original columns in 60 business tables; integrity and foreign-key checks passed. Eight authenticated local page checks passed after upgrade. A simulated receipt added 100 paper and 30 ribbon units exactly once and linked an existing Operations ticket to warranty revision 1; physical inventory remained unchanged. The in-app browser list remained empty, so click, keyboard and visual acceptance are still open.
