# Audit search and export

Tracks #38, #39, #42 and the search/export portion of #67 A9.

Audit history now searches all stored workspace events instead of showing only the latest 200. Actor ID, action, target and outcome match literal values, including whitespace. Inclusive date filters use Asia/Shanghai calendar days; displayed and exported event timestamps use UTC. Pages contain 100 rows and retain an upper event-ID bound so newly appended records do not shift existing pages. Latest events refreshes that bound.

Export audit opens a confirmation modal and downloads the entire selected snapshot as CSV, up to 5000 events. Larger exports are rejected with a request to narrow filters. CSV values are quoted and spreadsheet formula prefixes are neutralized. Export requires a CSRF-protected POST and records an audit.exported event before sending the response; this records issuance, not proof that a client saved the file. Page and download responses use no-store.

Both routes require current workspace-wide audit.read access. The store repeats authorization inside its query transaction. Location-scoped finance users cannot view workspace audit records. Queries bind values and always restrict the workspace. No schema migration or audit record editing/deletion is introduced.

Validation: build/type checks and all 285 backend tests pass. Full Chrome suite passed 16 tests; the audit browser test passed again after the review fix. Coverage includes older records, stable pagination, tenant isolation, immediate permission revocation, Shanghai midnight boundaries, valid leap day and reversed dates, literal whitespace searches, CSRF, HTML/formula escaping, export limits, modal keyboard focus, mobile overflow and actual CSV download contents. Independent review identified whitespace trimming; its regression failed before the fix and passed afterward.

This is locally stored audit evidence. Cross-module order/device correlation, comprehensive before/after values, retention policy and external evidence completeness remain separate acceptance work. #38 and #67 remain open.
