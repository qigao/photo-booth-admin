# Real browser acceptance

This record covers the historical Node and EJS checkout. The current React suite uses the [repository verification commands](../README.md#repository-tools-and-verification).

The user explicitly selected standalone Playwright on 2026-09-09. Browser verification can now run directly against Chrome; it does not depend on the unavailable ChatGPT browser extension. Tests use isolated SQLite stores and browser contexts. Login scenarios use the actual sign-in form; other workflow scenarios create test sessions and set their cookies. Fixtures use test-only passwords or unused password hashes. They do not use the operator's Chrome profile, production database or S3 credentials.

## Reproduce

```sh
npm ci
npm run build
npx playwright-core install --with-deps chromium
npm run test:browser
```

CI installs the browser pinned by `playwright-core` and runs the same command. To use the supplied default Chrome on Windows instead:

```powershell
$env:FRAME_BROWSER_EXECUTABLE='C:\Program Files\Google\Chrome\Application\chrome.exe'
npm run test:browser
```

`FRAME_BROWSER_CHANNEL=chrome` also selects installed Chrome. Without an override the test uses Playwright Chromium. These commands launch a separate headless browser with real rendering, input events and native dialogs.

The default browser command runs files serially (`--test-concurrency=1`). Each fixture is isolated, but every case starts a server and a real browser; unrestricted Node test concurrency can exhaust local process and socket resources and produce initial-navigation timeouts even when the affected cases pass in isolation. `npm run test:browser:parallel` remains available for diagnosing that contention and is not the deterministic acceptance command.

## Initial verified scope (historical)

The initial local run used Chrome152.0.7977.76 and reported nine behavior checks plus its parent test. This historical list is supplemented by the dated sections below. At `c1613de`, the full suite reports27 tests, including parent/child tests, and passed separately with Playwright Chromium and installed Chrome:

- Password login; create an independent clerk using the account modal; Tab does not focus background controls, Escape dismisses the modal and restores the opener's focus.
- First-login password replacement; mismatched confirmation is rejected, matching replacement succeeds, and the clerk receives403 at the member-management URL.
- Location creation, address/status updates and deletion refresh the visible All locations table without navigation; Escape discards a focused address edit and reopening shows the stored value without another discard prompt.
- Device registration opens its detail page; edit/discard/save and deletion use management dialogs.
- Member role replacement to Read only removes registration controls; deactivation denies an already signed-in browser access on its next request.
- The last navigation entry can be scrolled into a720px-high desktop viewport and actually clicked.
- At1440px width, the date filters share a row and the filter panel stays below320px high.
- At390px width, the mobile navigation can reach its last entry and close with Escape; dealer filter controls remain within the viewport.
- Week, month and day selection survives form submission and renders an ECharts canvas for each grouping.

An additional local visual walkthrough opened Devices, Locations, Audit and Dealer pages and checked a390px Members screenshot. The Leaflet tiles and shared icon navigation rendered. This walkthrough proves those observations, not every operation on those pages. No page script exceptions were observed.

## Defects found and repaired

The original fixed sidebar had no vertical overflow handling. Its longer role-dependent menu extended below short desktop and mobile screens, leaving bottom links unreachable. It now scrolls vertically while keeping its sections from shrinking.

The dealer filter form inherited daisyUI card's column direction. Every filter appeared in a narrow column at the right of a tall empty panel. It now explicitly lays out a wrapping row with padding. Before the fix, real browser assertions failed for desktop navigation, mobile navigation and same-row date controls; afterward they passed.

Location mutations previously refreshed map cards but left the server-rendered table stale. A successful map mutation now triggers an HTMX refresh of that authorized table. The browser creation assertion failed before the fix and creation/update/deletion pass afterward. Closing a dirty address input also emitted a final change event during focus restoration, incorrectly marking a discarded form dirty again. Clearing the flag after focus restoration fixes the repeated discard prompt; the reopen regression failed before this change and passes afterward.

## Still open

Continue browser coverage for the other role matrices and scope combinations, device delivery/transfers, order/refund and settlement actions, operations/supplies/configuration, photo delivery/collection management and service-center workflows. The entire58-requirement ledger is not accepted by this initial suite. Physical hardware, actual payment providers, public HTTPS/WSS deployment, external alert delivery and agreed production capacity/recovery/retention targets remain separate gates under #38/#49.

## Service Center browser evidence (2026-09-10)

`test/browser/service-center.test.ts` uses real installed Chrome and an isolated in-memory store with an owner, one location-scoped operations user and a hidden location. It creates and revises warranty/contact data through the modal, checks Tab confinement and Escape focus restoration, and associates an existing repair ticket with warranty revision 2. It creates a replenishment request, confirms it, records shipment and confirms receipt through the UI; backend stock is exactly 100 paper sheets and 30 ribbon cycles. Submitting a second pre-opened receipt form returns 409 and leaves stock unchanged. A separate request is cancelled without changing stock, and both histories remain recorded.

The test opens a replenishment modal at 390px, checks page overflow, navigates to instructions, verifies hidden-location names are absent, and verifies a revoked operator receives 403. This proves these specific interactions and assertions, not every visual detail, all roles, manufacturer warranty validity or physical supplier delivery. The test uses synthetic records in a disposable store; existing local stock is untouched. Procurement-to-ticket linking, additional permission combinations and physical acceptance remain open.

## Supplies browser evidence (2026-09-10)

`test/browser/supplies.test.ts` uses isolated synthetic records. Chrome configures all five model capacity/consumption/threshold fields as owner, then switches to a location-scoped operator. The operator records 200/160 stock, installs 100 paper sheets and 80 ribbon cycles, and inspects 30/15 remaining with exactly 15 available copies and a low-supplies status. Stock remains 100/80 after inspection. The test checks both visible history reasons, expands recorded values, and verifies the inspection actor and before/after quantities. It checks stock-dialog Escape/focus restoration, a 390px inspection modal, hidden-location names and rejection of an already-open inspection form after revocation without changing quantities.

This does not establish manual-operation replay safety. Isolated reproduction showed two identical stock adjustments doubled quantities; #76 tracks persistent operation keys and stale state protection for stock/replacement/inspection. Service receipt retry protection does not cover these manual operations. Physical printer/consumable behavior remains open.

## Configuration browser evidence (2026-09-10)

`test/browser/configuration.test.ts` verifies a location-scoped operator creates and edits a draft, reviews 2500 minor units/three copies and exactly one affected device, publishes an immutable version and sees unsupported deployment failure. Retry opens its confirmation modal, creates a second deployment and preserves the target. Unsupported devices now show a Rollback unavailable explanation without an unusable button/modal; ingesting a source-matched heartbeat advertising both capabilities enables the rollback modal. Backend checks remain authoritative.

Chrome also verifies draft Escape/focus restoration, hidden-location exclusion, 390px draft overflow and rejection of a pre-opened draft after publish permission revocation. It does not submit an actual rollback or establish physical firmware application. Existing domain/MQTT tests cover rollback protocol behavior separately. Full role matrices and hardware acceptance remain open.

The follow-up rollback-submission scenario publishes a second version through Chrome, opens its comparison modal (3000 current versus 2500 previous minor units), selects the first immutable version and submits rollback. The stored deployment targets the first version, retains the second published binding, is queued and has no confirmed applied version. An older retry form left open in another tab then returns 409; deployment count and latest rollback intent remain unchanged. This supersedes the earlier browser-submission gap above, while physical application remains unverified.

## Work order browser evidence (2026-09-10)

`test/browser/operations.test.ts` creates a work order as a location-scoped operator, assigns that operator, adds a note, uploads a PDF-labelled byte fixture through the file control and downloads it through the ticket link with identical bytes. It transitions through in progress, resolved, closed and reopened, asserting each persisted status and the exact ordered history actions, reasons and actor. Closing the Add note modal with Escape returns to ticket detail and restores the original button focus. A 390px note modal stays within the page width. The focus assertion reproduced a failure even with a condition-based wait; action dialogs now retain their triggering button and explicitly restore focus after reopening detail. The byte fixture is not a complete readable PDF.

After the operator loses the original location, a pre-opened note POST and the attachment URL return 404; the note count is unchanged. A seeded hidden-location ticket is absent from the initial listing while a visible-location ticket is present. This is isolated synthetic repair evidence, not a physical fault/recovery or external notification delivery test. Other role combinations, alert settings/acknowledgement/silence browser flows and hardware acceptance remain open.

## Unified Overview update

Issue #65 replaces the duplicate Dealer home landing with Overview. The browser suite now has ten behavior scenarios plus its parent (eleven reported tests). Date-filter and day/week/month checks run on Analytics. It additionally verifies icon-only Alpine AJAX windows, message-detail dialogs, hide/reopen controls and cancellation of delayed responses after closing. Existing location CRUD checks use the new list dialog. See `docs/overview-events.md` for the current architecture and backend daemon configuration.

## Scoped relocation picker (2026-09-10)

Same-dealer relocation now selects a location name instead of asking for an internal ID. Options use current `device.transfer` scope and exclude the current location; no destination shows an explanatory message and disabled submit. Cross-dealer transfer still requires explicit destination IDs.

`test/browser/device-lifecycle.test.ts` exercises a manager with two permitted locations and a third hidden location. It verifies exact options, successful movement to delivered state and the stored lifecycle reason, Escape/opener focus, a 390px dialog, revoked-destination submission returning 403 with unchanged lifecycle details, and the empty state. This does not verify physical activation or cross-dealer handover. Build/typecheck, 22 Chrome tests and 9 lifecycle domain/HTTP tests pass. The updated local service returned authenticated lifecycle GET 200 with the picker.

## Cross-dealer handover browser evidence (2026-09-10)

The second scenario in `test/browser/device-lifecycle.test.ts` uses two isolated signed-in Chrome contexts. The source owner requests a transfer through its modal; a destination manager accepts. Persisted records retain the requester, acceptor and destination IDs. Revoking the acceptor's transfer permission after the source opens completion causes the submission to return 403 without changing the accepted transfer or source custody. Restoring that permission allows completion, records its reason, and places the device in delivered state at the receiving workspace/location.

After completion, the former owner's device lifecycle URL returns 404. Both participants can still open the transfer record and see its completion reason; the receiver can open the device lifecycle URL. The completion modal's Escape/opener focus and 390px page overflow are exercised. These are browser authorization and custody observations, not physical delivery, reconnect, credential rotation or historical photo acceptance.

## Photo claim browser and form-origin fix (2026-09-10)

Chrome creation exposed a real failure: the admin page's `no-referrer` policy produced `Origin: null` on a native form POST, despite a matching CSRF token. Admin response/header policy is now `same-origin`; CSRF validation remains unchanged and the public claim page retains `no-referrer`.

`test/browser/photo-claim.test.ts` creates a 120-second view-only link as a location-scoped clerk, checks persisted access/lifetime and that the secret is absent after Done. A separate anonymous browser loads two thumbnails, opens the collection modal, advances to photo 2 and receives exact injected PNG bytes. The test checks no download control and rejected download access, Escape/opener focus, 390px overflow, revocation through its modal, and subsequent claim/preview 404. A hidden-location collection URL is rejected. The test uses an injected image reader and touches no existing S3 objects. Expiry over elapsed time, retention cleanup, real downloads and production storage remain separate gates.

## Retention cleanup browser evidence (2026-09-10)

`test/browser/photo-retention.test.ts` saves a 3600-second claim /30-second signed URL /1-day retention policy through its modal. It opens cleanup in another tab, applies a retention hold and proves the stale cleanup returns409 without invoking deletion or setting a deletion state. After releasing the hold, an injected second-object failure leaves the collection pending with the first object deleted. The retry modal finishes deletion; the call sequence is first,second,second, so the completed object is not deleted twice. Final UI reports the collection deleted and removes the retry action.

This is isolated browser evidence using an injected deleter; no existing S3 objects are touched. It does not establish production version/backup deletion, physical storage recovery, elapsed-time claim expiry or additional role combinations.

## Refund remaining balance (2026-09-10)

Refund request dialogs now show and cap the remaining refundable amount, subtracting requested, approved, processing and succeeded refunds from confirmed payments. At zero remaining balance the request action disappears. Rejected/failed requests release capacity as in backend authorization; concurrent submissions still recheck on the server.

Chrome uses simulated payment evidence prepared in the backend, then separate owner/approver sessions request1000 of2500, replay the exact request without duplicating it, verify a1500 input maximum, approve independently, and reserve the remaining1500 so the action disappears. The requester has no self-review button. HTTP regression additionally proves rejection releases the reserved balance. No payment-provider refund is executed or claimed.

## Alert acknowledgement, silence and settings (2026-09-10)

The notification Chrome scenario continues from the specific alert link through native Acknowledge, Silence and Edit alert settings dialogs. It verifies acknowledged status and actor, exact Shanghai silence deadline and reason, visible silence status, and persisted trigger/recovery/escalation/repeat timings of2000/3000/120000/180000ms plus the location-wide silence deadline. Existing paged notification, per-user read and delayed-response checks remain in the same scenario.

This uses the isolated simulated printer-fault fixture and local WebSocket runtime. It does not establish hardware recovery, external delivery, location silence expiration or permission revocation during these particular dialogs.

Validation note: focused notification flow/typecheck passed. The first concurrent run timed out waiting for the unrelated retention Edit policy button; isolated retention and full rerun passed (26/26). This does not establish that the intermittent actionability timeout is resolved.

## Order and settlement action focus (2026-09-10)

Adding condition-based opener-focus assertions to the existing Print remaining copies and Verify receipt Escape paths reproduced both failures: detail reopened but focus did not return to the action button. Both template action helpers now capture the actual trigger before closing detail, and restore it after reopening detail. The two regression paths pass with their existing print/receipt behavior checks retained. This is evidence for those two Escape paths, not a complete keyboard or screen-reader audit.

## Platform dealer creation errors (2026-09-10)

Chrome reproduced a creation failure returning422 with the Create dealer modal closed. Creation errors now reopen that modal and show its alert inside it. Only bounded dealer name and owner email are preserved, escaped by EJS; both password inputs remain blank.

The isolated platform browser test corrects a password mismatch, creates a separate owner membership with the first-password-change flag and no platform role, then revokes the acting platform administrator while a new creation form is open. The old submission returns403 and neither account nor workspace is created. No live platform roles or real dealer accounts are changed. Actual new-owner login and the complete platform role matrix are separate checks.

## Newly created owner login (2026-09-10)

The platform creation Chrome fixture now signs in the newly created owner in a separate browser context. The initial password leads to mandatory replacement; a direct devices URL also returns to that screen. Replacement clears the flag and opens the new dealer's workspace. The account receives403 for platform administration and404 for a seeded foreign-workspace device. After clearing cookies, the initial password returns401 and the replacement password successfully signs in.

This closes the new-owner login gap noted above for this isolated scenario. It does not validate every cross-workspace endpoint, recovery email, live account or complete role matrix. No live credentials are modified.

## Member creation correction modal (2026-09-10)

Creating a member with mismatched passwords previously returned422 but closed the modal and lost the selected role/location. Creation error rendering now reopens the modal, shows its alert and retains only bounded email, normalized role/scope and selected known location IDs. Password inputs remain blank. The same render is used for creation rate-limit errors; member editing is unchanged.

The existing account Chrome scenario now reproduces mismatch after selecting Clerk/Central shop, verifies retained values and empty passwords, confirms no account was created, then corrects and continues through creation and first password replacement. This is browser evidence for that selected-location path, not all member error or role combinations.

## Consistent browser selection (2026-09-10)

All browser launch sites now honor the same precedence: `FRAME_BROWSER_EXECUTABLE`, then explicit `FRAME_BROWSER_CHANNEL=chrome`, otherwise the Playwright-managed Chromium. Ten newer files previously selected installed Chrome unconditionally, so a default CI run mixed browser distributions despite installing Chromium. The prior successful Actions run34419348893 at523defc is mixed-browser evidence, not a unified Chromium result.

On a new machine run `npx playwright-core install chromium` before the default suite (CI additionally uses `--with-deps`). The Windows machine needed the pinned headless-shell revision installed; the initial default run could not launch before installation.

Validation after installing the matching Chromium revision: default Playwright Chromium27/27 and explicit installed Chrome27/27 passed separately; typecheck passed. Independent review confirmed all17 launch sites follow the same precedence. These local runs do not claim the new commit has completed remote CI.

## Remote unified Chromium verification (2026-09-10)

[Actions run34420101881](https://github.com/qigao/photo-booth-admin/actions/runs/34420101881) completed successfully at `c1613de58fa0c61edde08687133a9684003b07ed`. Ubuntu CI performed `npm ci`, build/typecheck, backend tests (289 passed,0 failed), pinned Chromium installation and browser tests (27 passed,0 failed). The counts were read from the completed job log, not inferred from the overall green status. Both checks on PR #92 completed successfully. This supersedes the earlier pending status for that commit; it does not establish deployment readiness, real hardware/payment behavior, or results for later code changes.


## Overview map access and read-only interaction (2026-09-10)

`test/browser/overview-map.test.ts` uses an isolated SQLite store, the real local HTTP server and WebSocket runtime, and test session cookies. External raster tiles are blocked; this verifies local markers and lists, not tile delivery or cartographic accuracy.

- A scoped manager left-clicks the empty map and a positioned marker, sees location/address/device/unknown status, and has no map mutation controls. These interactions issue no POST and preserve location records.
- The Locations dialog opens an unpositioned site's status and focuses a positioned site using Show on map; the dialog fits a 390px viewport. An empty workspace renders its empty list without markers. Escape closes the list and restores its launcher focus. Leaflet popups are closed with their close control; their Escape behavior is not claimed here.
- Removing a location from the member's scope while its popup is open updates the header and clears revoked names, address, marker and list entries. Revoking the session clears the other open popup and fleet summary.
- A real authorized map response is held while access changes before the first WebSocket connection is allowed through. After the new scope renders, releasing the old response cannot restore revoked data. Both open-popup retention and first-snapshot ordering failed before their respective fixes and passed afterwards.

Final local validation: 28/28 Chromium suite, focused map test on installed Chrome, 13 related backend access/runtime/event tests, and build/typecheck passed. Independent review's first-snapshot finding was reproduced and fixed. Full payment/hardware/deployment and remaining keyboard/role/resource matrix gates stay open.


## Map popup keyboard correction — #95 (2026-09-10)

The Overview map scenario now exercises Escape after a marker click, Enter to reopen the focused marker, the popup close control, unpositioned View status, and Show on map at 390px. Dismissal restores the positioned marker or the Locations launcher; it does not restore a hidden list button. This supersedes the earlier explicit exclusion of popup Escape behavior.

The shared editable Locations map is also exercised: Escape dismisses an empty-point action popup and focuses the map; a marker's edit action opens the native editor, 12 forward Tab steps remain inside, and Escape returns to the stable marker. The first Escape test failed because the popup retained focus while Leaflet's map keyboard listener was inactive. The editor focus test then exposed return to a fading popup button; it now captures the stable marker instead. Neither observation changes the read-only Overview behavior.

Validation: full Chromium28/28, focused installed Chrome map scenario, build/typecheck and independent review passed. The unchanged backend was not rerun for this keyboard-only change. This is bounded keyboard evidence: screen-reader behavior, Shift+Tab/full boundary traversal, and the wider #38 role/hardware/payment/deployment gates are not claimed complete.


## Order exception queue context (2026-09-10)

`test/browser/order-filters.test.ts` uses an isolated SQLite store and backend-recorded simulated orders/payments. A manager scoped to two of three locations selects print-plan exceptions, location, machine, From and To successively; each selection removes a distinct fixture. Shanghai 23:59:59.999 on the selected day is included, previous-day end and next-day midnight are excluded. Hidden location/device options are absent.

Review and Refresh status preserve the date inputs and filter query. Submitting a two-copy print plan keeps those filters; closing review reveals the now-empty matching queue. This records the print target only, not physical fulfillment. The missing-review-query assertion failed before the fix.

The 51-order HTTP fixture also covers invalid action rendering on valid page 2, resolution of the last page, stale-page error fallback to page 1, and malformed-filter422 instead of500. Successful actions retain filters and restart pagination; validation errors preserve the page unless it no longer exists. Independent review found the stale-page500 regression, which was reproduced and fixed.

Final validation: 290/290 backend, 29/29 Chromium, focused installed Chrome queue scenario and build/typecheck passed. An earlier full browser run had an initial navigation timeout in this new scenario (28/29); its functional test now blocks external resources, including web fonts, and the full suite rerun passed. This does not prove the original timeout was caused exclusively by fonts. Local authenticated order review returns200 with preserved filter links after service update. Remaining role, responsibility/next-step presentation, payment channel and hardware gates stay open.


## Settlement review and real browser export (2026-09-10)

The existing settlement-controls scenario now uses the finance account's actual Review & freeze and Mark payable modals rather than calling those backend methods for the main bill. Escape restores the review opener; persisted state and reviewer identity are checked. The creator's self-review control is absent, while the underlying direct-POST denial remains backend evidence. Accounts use isolated test session cookies, not a new login-form scenario.

After independent receipt verification, the browser downloads the CSV and checks its filename, UTF-8 BOM and literal monetary rows: gross/net/due2000 minor units, refunds/fees0, CNY, simulation and simulated_paid. It checks the receipt reference and verifier ID, the original order's presence and the supplemental order's absence. The successful export audit records the correct bill, finance actor and outcome.

Changing that actor to operations while the export link remains on screen makes a click return403, with no second download or successful export audit. This covers a role-revocation path, not the full cross-dealer/export matrix. Simulated receipt evidence is not a bank transaction. External resources are blocked in this functional test.

Validation: full Chromium29/29, focused installed Chrome settlement scenario and typecheck passed; independent review found no important issues. Tests/documentation only; no product or schema change, no live receipt/export operation.


## Order responsibility and recovery guidance (2026-09-10)

The new responsibility browser scenario uses isolated session cookies and backend-recorded simulation orders. At390px it assigns an eligible reader, reassigns, clears and assigns again using native dialogs. It verifies both Tab boundaries, Escape/opener restoration, an independently opened stale tab retaining its escaped draft while a newer assignment survives, hidden out-of-scope candidates, a read-only assignee and unavailable-member display after revocation. A real requested refund confirms that assignment does not grant the clerk independent review authority. This is not a new password/login test or full role matrix.

The queue browser scenario now opens print-plan through the Next step action and observes guidance change to print_pending after submission. The print browser scenario verifies missing protocol blocks a new remaining-copy action, then a backend heartbeat advertising protocol1 enables it; the submitted attempt still contains exactly one outstanding copy. Source/payment/refund overlap, failed/capture/legacy stages, unknown/zero counters, pending legacy commands and safe rejection during unsafe printing have backend policy/integration tests. Actor labels are resolved only through membership in the historical order workspace.

Final verification: backend316/316, full Chromium30/30, installed Chrome3/3 (responsibility, queue filters, print fulfillment), build and TypeScript checks pass. Initial backend failures were six old-schema fixture teardowns that omitted new migration27 tables; those fixtures now remove the new tables before rebuilding their historical schema. The first full browser run failed the old print fixture lacking protocol advertisement; it now explicitly tests rejection before the heartbeat and successful admission afterward. Independent review found legacy-pending guidance and hidden safe refund rejection; both were reproduced and fixed, then re-reviewed with no remaining important findings.

Rehearsal uses the existing SQLite backup API against the live schema26 database, then only isolated restored files for migration and assignment. All69 prior business tables retained their row counts/hashes; original schema26 restore and assigned schema27 backup/restore/reopen matched. Report: ignored data/recovery-check/order-responsibility-1789004191193/report.json. A separate pre-update bundle is at data/recovery-check/pre-order-responsibility-local-update. Local service upgrade to27 is verified by an authenticated order detail200, actual assignment modal,390px screenshot and Escape focus restoration; no live order was assigned or otherwise changed by verification. Temporary verification sessions were revoked. Real payment, hardware and production gates remain open.


## Finance reader order drilldown (2026-09-10)

Issue#102 is reproduced through the existing Overview finance scenario: successful refunds → supporting records → View order failed to show a dialog for a finance member without photo.view. A separate read-only Order details modal now displays the selected order and machine IDs, transaction, CNY99.00 device-reported amount, Shanghai paid time and expected photo count. The original recorded confirmation remains20.00; the modal explains that the report is not receipt-of-funds confirmation.

The test contains a real private object-key string in its isolated database but observes no exposed key, image or photo request. It follows Device data to the exact machine with source=device, checks the report amount, verifies Tab/Shift+Tab wrapping at390px and Escape back to the order list, rejects an out-of-scope order404 and rejects detail access403 after finance becomes operations. Existing WS financial revocation/session tests still run. This covers the refund-record/order/device path, not every settlement/ticket metric path.

Validation: full Chromium30/30, focused installed Chrome1/1, order backend9/9 and TypeScript pass. The existing photo collection viewer is unchanged and its browser/backend regressions pass. Template-only product change; no schema migration, live role mutation or production rollout.


## Settlement and readiness supporting-record links (2026-09-10)

The settlement-controls browser scenario now first opens a scoped settlement supporting-record page and clicks View filtered bills. It verifies exact UTC inclusive/exclusive textbox values and hidden numeric from/to parameters, source=simulation, currency=CNY and selected location. Applying the form retains the numeric bounds; a real bill at a second location is absent, and clicking View bill opens the expected ID. Existing bill snapshot and audit count remain unchanged across these reads. Source/currency/date are parameter assertions, not a complete contrasting-data matrix.

The operations browser scenario records readiness observations for both devices with backend observation methods. An owner read proves the hidden device has an observation. The scoped operations browser then opens readiness records without a location filter, sees only its device, receives no analytics link and clicks the latest open ticket for that device. An older open ticket is also present in the fixture, so the chosen ticket assertion distinguishes a target. Ticket snapshot and audit count remain unchanged. The existing assign/note/attachment/status/revocation workflow then continues unchanged.

Validation: full Chromium30/30, focused installed Chrome2/2 and TypeScript pass. After independent review, the readiness location filter was removed to make authorization coverage non-vacuous; the strengthened scenario passed Chrome again and final fullChromium30/30. No product/schema changes and no live tickets or bills were read/changed by these isolated tests. Supporting-record pages are initial navigation targets; this does not verify discoverability of all Overview KPI links, physical readiness or bank settlement.


## Overview readiness navigation and revocation (2026-09-10)

Issue#105 adds an entry link to the existing Ready for customers title rather than restoring the removed duplicate operating home. The operations browser scenario now starts at Overview, clicks the link and checks the current Shanghai date, timezone, source=channel and currency before following the permitted observation to its latest open ticket. Hidden recorded devices remain excluded by member scope.

The Overview finance scenario verifies no href/link for finance alone, a visible link after granting operations, removal after returning to finance, and removal on an owner session's policy-close1008. The fallback label remains visible. Backend tests cover source mapping for device/simulation and current-date values; the existing idle-snapshot suppression test still passes. No rollover-clock boundary browser test is claimed.

Validation: backend317/317, fullChromium30/30, focused installed Chrome2/2 and build/typecheck pass; independent review found no important issues. The missing server URL and absent native link were reproduced before implementation. Authorized local service was rebuilt/restarted with existing database/S3/simulator settings; authenticated390px Chrome clicked Overview→readiness with200 responses and expected simulation/Shanghai query. No live business records were mutated by verification; temporary session revoked. Existing schema27 unchanged. Other KPI entry links and real hardware/payment/deployment remain open.

### Supporting-record return navigation (PR #106 follow-up)

The supporting-record header now returns directly to Overview. It no longer promises to preserve filters on the removed operating homepage, and the empty state no longer instructs users to adjust filters there. The supporting page's current filter context and pagination remain intact. Verification: existing dealer HTTP checks 2/2; an isolated authenticated HTTP render followed the actual header href to Overview (200/200, no redirect). This does not implement date controls or the missing exception/pending-settlement homepage metrics.

### #107 Overview daily operating entries

Overview now exposes compact native links for today's exception-order count and today's recorded pending settlement. Both use the Shanghai calendar day, CNY and the server-selected source; the visible note explicitly excludes earlier periods. Exceptions reuse the reported-order cohort and current workflow classification. Pending settlement reads the existing ledger without synchronizing or creating bills. Each metric is omitted without its own permission; unavailable calculations/missing fee rules remain Unknown. WebSocket changes remove values and hrefs on permission/session revocation, and stable URLs preserve idle suppression.

Validation: backend 319/319, Chromium 30/30, focused installed Chrome 1/1, build/typecheck and independent review. Browser coverage clicks both Overview links, reconciles a CNY 20.00 recorded pending amount, excludes a hidden location's order, checks revocation and 390px overflow. The narrow screenshot was visually inspected. Backend tests distinguish Shanghai date/source/location, verify no reads write, reconcile detailed counts/amounts, and verify missing fees remain unknown. The first concurrently executed backend/browser run had two 5-second subprocess timeouts; the affected tests then passed 9/9 and the standalone backend run passed 319/319 without timeout changes.

Limits: this adds today's entry points, not historical date controls or an all-period backlog. No physical payment/hardware or production acceptance is claimed. Missing-rule browser presentation is supported by backend null coverage and shared client rendering, not a dedicated browser fixture.

### #109 Historical supporting-record filters

Supporting-record pages now open a native Filter records dialog with From/To, metric-scoped location choices, currency and timezone. Source and grouping are retained as hidden values. Submission resets pagination and removes the original asOf cutoff; today-payments/refunds submit to ordinary payments/refunds so historical dates are respected. The visible help explains full calendar days and the 366-day limit. Existing backend validation and authorization remain authoritative.

Evidence: backend 319/319, Chromium 31/31, focused installed Chrome 1/1, build/typecheck and independent review. Browser coverage starts from a today's-payment URL, filters to a historical USD order in one permitted location, excludes contrasting currency/location records, changes its inclusion by switching UTC/Shanghai, and rejects a stale form after finance permission is revoked. It verifies no filter-driven audit writes, scoped options, reversed dates, 366/367-day boundaries, future UTC dates, Tab wrap, Escape/focus return and 390px overflow. The mobile dialog screenshot was visually inspected. The 366-day/future additions were run in the final focused Chrome check after the full Chromium run.

Limits: the actual historical refund-form submission and timezone-midnight future-limit boundary do not yet have dedicated browser fixtures. This does not implement new operating charts, an all-period backlog, real payment/hardware integration or production acceptance.

### #111 Business performance within Analytics

Analytics now has Device reports and Business performance views. The new /analytics/business entry uses confirmed-flow and historical-readiness calculations without restoring /dealer or adding order/photo/device-history rows to Analytics. It offers period receipts/refunds/net, distinct paid orders, average order value, cohort refund rate, revenue per earning device, location comparisons and historical serviceability/coverage. Filters use the shared modal; Day/Week/Month preserve dates, source, location, currency and timezone. Source remains hidden and report updates are explicit snapshots.

Evidence: backend 323/323, Chromium 32/32, focused installed Chrome 1/1, full build/typecheck and independent whole-branch review. Browser clicks the actual Analytics view link, verifies trend and location chart series, checks partial-refund/distinct-order denominators, changes UTC/Shanghai buckets, filters a real contrasting USD/location fixture, follows location/readiness supporting links, verifies 50% serviceability from recorded busy/blocked intervals, and tests unknown denominators and next-request revocation. The modal has direct Tab/Escape/focus coverage here. Desktop/390px/observed-readiness screenshots were visually inspected; wide tables scroll with keyboard focus. Positive coverage below 0.1% displays <0.1%, not 0.0%.

Four new HTTP tests cover invalid input, physical/simulation distinction, financial omission, foreign/unrelated location rejection, escaped hostile labels and read-only business snapshots; combined focused business/dealer HTTP run passes 6/6. Mixed per-permission scope tests use an isolated scope-resolver override because current fixed roles share location sets; they are not presented as real-role browser evidence. The malicious </script> fixture reproduced and verified the fix for an initial chart-JSON escaping defect.

The first full browser run had initial-load timeouts in existing audit/refund scenarios. Both passed individually and full browser rerun passed 32/32 without changing their code or timeouts. Final presentation changes (wide tables and tiny positive percentages) were then exercised in focused Chrome, not another full suite.

Limits: this is generated/isolated channel evidence and backend simulation, not real provider or hardware acceptance. All-period backlog, remaining role/resource combinations and production acceptance remain open. The page is an aggregate snapshot, not a live financial subscription. Current schema remains 27.

## Deterministic installed-Chrome baseline (2026-09-13)

The unrestricted browser command was reproduced with the installed Chrome executable: 25 of 29 reported cases passed, while four cases timed out during initial navigation or a dependent page load. Each affected file then passed in isolation, including the dealer navigation, overview finance, overview map and order responsibility scenarios. A full serial run with the same executable (`npx tsx --test --test-concurrency=1 legacy-node/test/browser/*.test.ts`) passed all 39 tests in 199 seconds. The default `npm run test:browser` now uses that serial setting; `test:browser:parallel` is retained for contention diagnosis. No product timeout, assertion or behavior was changed.

This establishes a repeatable local browser baseline for the current 42-test suite. It does not close the remaining #38 gates for all role/resource combinations, physical devices, real payment providers, public HTTPS/WSS, external notifications or production recovery targets.

## Two-dealer role/resource matrix (2026-09-13)

`role-resource-matrix.test.ts` runs against two independent dealer workspaces in installed Chrome. It creates all seven assignable roles with a location-scoped grant for non-owners and checks the literal device, order operations, settlement and member resource matrix for each role in each dealer. It follows visible and hidden location order URLs, rejects foreign-dealer order URLs, and then disables a manager through the store and verifies that the already-open browser session is redirected to login on its next device request.

Focused installed Chrome validation passed 1/1 and TypeScript checks passed. This is browser authorization and scope evidence using isolated simulated records; it does not prove physical connection revocation, device custody, external payment or production deployment acceptance.

## Two-dealer business analytics matrix (2026-09-13)

`business-matrix.test.ts` opens the real Analytics business page for two isolated dealer workspaces. It verifies that each owner sees only its own aggregate and location comparison, follows the aggregate-to-supporting-record link without crossing dealer data, switches between CNY/USD and backend-selected simulation records, and receives the documented empty-range summary plus empty supporting-record page. A location-scoped finance member can read the matching report; an operations member receives 403. Focused installed Chrome passed 1/1. This covers the software source/currency/empty-state matrix with synthetic records; real payment channels and production data remain separate gates.

## Cross-dealer Service Center matrix (2026-09-13)

`service-center-matrix.test.ts` seeds warranty, replenishment and repair-ticket records for two dealer workspaces, then opens the actual Service Center and ticket URLs for all seven roles. Owner, manager and operations can read the matching workspace records; finance, clerk, viewer and refund approver receive 403. A second dealer cannot open the first dealer's device, ticket or location-filtered service URL. Focused installed Chrome passed 1/1. Supplier automation and physical delivery remain outside this browser evidence.
# Business analysis live performance follow-up (2026-09-10)

Both PR #113 CI runs passed at head 57a3d30: [34433491344](https://github.com/qigao/photo-booth-admin/actions/runs/34433491344) and [34433488289](https://github.com/qigao/photo-booth-admin/actions/runs/34433488289), including build, backend and browser steps.

Final Chrome suite: `FRAME_BROWSER_CHANNEL=chrome npx tsx --test --test-concurrency=2 test/browser/*.test.ts` passed 32/32 in 102 seconds, including both previously timed-out cases. No test timeout or assertion was changed. Logs are retained locally under ignored `data/recovery-check/business-performance-*.log`.

Actual local Chrome acceptance initially timed out loading `/vendor/echarts.js`, including with external fonts blocked. Query profiling of the live database found `todayWorkload` spent 1,249 ms classifying 1,264 orders, including 760 ms in 1,264 consumable-history queries. Exception counts now share the full workflow classifier but load print status without consumables or payment/refund timelines. Full order summaries retain those details. No cache, schema change or simulator shutdown was used to obtain the improvement.

The same profiling path subsequently took 217 ms for 1,267 orders. This is a local observation, not a production capacity guarantee; classification still scales with the selected order cohort. A regression compares lightweight classification with full summaries through unconfirmed payment, missing print plan, elapsed photo/print deadlines, partial printing and refund hold, while checking detail-evidence queries are absent. Backend 324/324 and build/typecheck passed.

After rebuilding and restarting the local service with its existing database, S3 configuration and daemon settings, actual Chrome at 390px completed `/analytics` → Business performance → Week with HTTP 200 at each navigation, an initialized ECharts chart, preserved simulation source and no page overflow. Both font-blocked and normal network runs passed; temporary sessions were revoked. The unrestricted parallel Chrome suite had two initial-navigation timeouts (photo claim and service center), 30/32 passing; a bounded-concurrency rerun is recorded separately. These checks do not establish real payment-provider or physical-printer acceptance.

## Device delivery and activation keyboard workflow — #114 (2026-09-10)

The new `device-activation.test.ts` starts at the actual device page and follows Delivery and ownership. It exercises delivery, rejected activation without a heartbeat and with a simulation heartbeat, activation with isolated authenticated physical-source test input, disable and resume. It verifies reasons and actor IDs in lifecycle history, old credential rejection at delivery/disable, restoration to delivered rather than active, subsequent activation rejection, and a revoked open form returning 403 without changing state/history. The newly read-only member sees no lifecycle action dialogs.

For all four delivery/activation/disable/resume dialogs, Chrome directly checks both Tab boundaries, Escape and opener focus restoration. The first regression failed: Shift+Tab from Reason left focus outside the native modal. A page-specific TypeScript handler now wraps visible enabled controls. The initial test also needed two locator corrections: the inline modal error is scoped separately from the page alert, and lifecycle dialogs are distinguished from shared event-center dialogs. Neither correction weakens the state or keyboard assertions.

Validation: focused installed Chrome 1/1, full Chromium 33/33 with concurrency 2, lifecycle backend 9/9, build/typecheck. No server behavior or schema changed, so the earlier full backend 324/324 evidence remains attached to PR #113 rather than being claimed as a new full run. Actual local Chrome at 390px also followed the device-page link and opened/closed all four dialogs with both Tab boundaries and no page overflow; no device action was submitted and the temporary session was revoked. Build assets are generated and ignored consistently with other client scripts.

Limitations: success-path heartbeat data is passed through in-process authentication/telemetry test APIs, not MQTT transport or a physical device. Physical delivery, firmware reconnection and wider role/resource combinations remain unverified; this does not close #38/#40/#49.

## Procurement request to original repair ticket (2026-09-11)

The existing service-center scenario now links a replenishment request to its original repair ticket through the request card's modal. Real contrasting tickets verify that hidden-shop and same-device simulation tickets are absent from the physical-source candidate list. The linked request retains its revision and state history, references warranty revision 2, and does not change the existing ticket list. Clicking its rendered link opens the original ticket modal with the original description. The scenario then completes shipment/receipt, duplicate-receipt rejection and cancellation as before.

Focused installed Chrome 1/1, combined service-center/operations Chromium 2/2 and TypeScript checks passed. This change adds test evidence only; no runtime code, schema or live data changed, and no new full-suite/build claim is made. Initial fixture setup correctly rejected a simulation ticket without matching telemetry; the final fixture establishes each source through isolated telemetry APIs. The destination assertion was corrected to inspect the actual ticket modal outside main. An intervening all-NUL test file was preserved locally and reconstructed from Git plus the recorded patch; final tracked-text inspection found no NUL bytes. Cause of the file corruption is unknown.

This adds bounded evidence for #48.3. It does not establish actual supplier delivery, physical repair or every role/resource combination. PR #115 CI runs 34434147971 and 34434172518, and PR #116 runs 34434414370 and 34434435665, all completed successfully before this test change.

## Remaining owner under concurrent member changes (2026-09-11)

`member-owner-protection.test.ts` uses two independent owner browser contexts. Each owner has no self-management button or self-edit dialog. The first owner opens both deactivate and replace-access forms targeting the second. The second owner then demotes the first through the actual member editor. Both stale forms return 403, the sole remaining owner's membership is unchanged, and neither rejected action adds audit entries. The former owner's next Members request is denied, while the remaining owner retains access and still has no self-edit action. The second owner's editor also has Escape/focus-return and 390px page-overflow checks.

This verifies protection through current HTTP authorization and the hidden self-management entry; it does not pretend to exercise the internal last-owner-count guard through an otherwise impossible authorized self-edit. No role or permission behavior changed. The initial locator was corrected to match the select's accessible name consistently with existing browser tests.

Validation: focused installed Chrome 1/1; Chromium new scenario plus dealer UI suite 12/12; membership backend 4/4; TypeScript checks. No full application-suite rerun or production/hardware claim is made for this tests-only change. Fixtures create local sessions rather than performing login; the paired dealer UI suite covers its own actual login/account-creation flow.

## Consistent owner grant scope — #119 (2026-09-11)

Account creation already rejected owner grants limited to selected locations, but `setMember` and `addGrant` accepted them. That contradicted both the editor's whole-dealer owner description and the workspace-owner check used for membership administration. Both mutation entry points now require `locationIds === null` for owner grants, matching account creation. Other roles retain selected-location scopes; existing records are not rewritten or automatically expanded.

The failing regressions observed a missing store exception and HTTP303 instead of422. Store/HTTP tests now verify both replacement and additional-grant rejection with unchanged grants/member directory and audit history. Chrome submits both invalid forms and verifies the 422 explanation, then continues the concurrent-owner revocation scenario. The actual validation message is on the returned Members page, not claimed to be inside a reopened editor.

Validation: full backend324/324, related Chromium12/12, focused installedChrome1/1, build/typecheck. This is a new full backend run but not a full browser run. The local server had no process/listener when checked; the latest build was started with the existing database/S3/daemon configuration and core readiness returned200. No live member grant was modified to demonstrate the fix, and no schema migration was introduced. This corrects an application invariant under #39; real integration gates under #38 remain open.
