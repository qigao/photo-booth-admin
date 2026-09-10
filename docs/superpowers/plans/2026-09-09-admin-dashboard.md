# Photo booth admin dashboard implementation plan

**Goal:** Build a runnable HTMX / Alpine.js dashboard in the empty admin workspace.
**Architecture:** Express renders EJS pages and HTML fragments. HTMX handles filters and booking submissions; Alpine owns dialogs and mobile navigation. A local JSON store persists demo bookings.
**Scope:** Overview, searchable/filterable bookings, create booking, booth inventory, CSV export. Local demo only; no production identity or existing service integration.

This is the original bootstrap plan. Implementation has since migrated to TypeScript; current architecture and delivery tracking are in `docs/design.md` and `docs/tracking.md`. Browser checks remain unverified.

## Files and execution

- [ ] Write `test/app.test.js` with real HTTP tests for HTML/fragment rendering, search, invalid submissions, persistence, escaping, and CSV export. Run `npm test` to establish failures.
- [ ] Implement `server.js`, `src/store.js`, and `src/app.js`. Expose `createApp({ dataFile })`; validate all booking fields before writing, use atomic file replacement, escape template output and CSV formulas.
- [ ] Implement `views/index.ejs` and partials with responsive sidebar, summary cards, revenue chart, bookings table, booth inventory, and native booking dialog. Add `public/styles.css` and `public/app.js`.
- [ ] Run HTTP tests and browser checks for search, creation, navigation, modal dismissal, and layout. Document startup and demo limitations in `README.md`.

Validation commands: `npm install`, `npm test`, `npm start`. Browser target: `http://127.0.0.1:3000`.
