# Work order browser acceptance

Tracks #38/#43/#49. Execute inline in isolated worktree; test-first fixes, accessibility checks and independent review.

- [x] Chrome create work order, assign scoped member, add note and private PDF-labelled byte fixture, download and verify bytes; transition assigned/in-progress/resolved/closed/reopened with retained history.
- [x] Verify secondary modal Escape restores ticket detail and original button focus, narrow-screen layout, scoped listing and revoked note/attachment access.
- [x] Fix reproduced issues, run build/relevant suites and review. Update bounded acceptance ledger and prepare draft PR on #80. Browser fixtures render the current local templates. Physical fault recovery/external alerts remain open.

Validation: build and typecheck passed; Chrome suite 21/21. Focus regression failed before explicit opener restoration and passed afterwards. Independent review found no remaining important issues. Live hardware and external notification acceptance are not covered.
