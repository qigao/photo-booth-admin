# Frame admin

See [the design and delivery roadmap](docs/design.md) for planned device management, MQTT connectivity, orders, payment analysis and operations.

A responsive photo-booth admin dashboard built with TypeScript, Express, EJS, HTMX, Alpine.js, Tailwind CSS 4 and daisyUI 5.

## Run

Requires Node.js 22 or newer.

```powershell
npm install
npm start
```

Open http://127.0.0.1:3000. Startup type-checks and builds the server, client script and component CSS automatically. Use `npm run dev` for TypeScript server watch mode and `npm test` for the TypeScript HTTP integration test.

When editing templates or the theme, run `npm run watch:css` in a second terminal. When editing the client script, use `npm run watch:client`. Install dev dependencies when building, including for `npm start` / `npm run dev`.

## TypeScript workflow

- `npm run typecheck` checks server, client and test types with strict mode.
- `npm run build` checks types and compiles all application assets.
- `npm test` runs the HTTP integration test using `tsx`.
- `src/server.ts` is the server entry point; `src/types.ts` defines booking and booth types.
- Server modules compile to `dist/` as Node ESM. `node dist/server.js` runs a previously built server without rebuilding.
- `src/client/app.ts` compiles to `public/app.js`, a regular deferred browser script using the existing Alpine global.
- Generated JavaScript, source maps and `public/components.css` are git-ignored. EJS templates retain their inline Alpine expressions.

The compiled server expects `views/`, `public/`, `node_modules/` and `data/` alongside `dist/` in the project root. Keep that layout when packaging it. TypeScript types do not replace runtime validation of submitted form values.

## UI architecture

- daisyUI supplies buttons, cards, form inputs/selects, tables, status badges, alerts and the native dialog's modal styling.
- `src/styles.css` configures Tailwind source scanning and the shared `frame` daisyUI theme. Change its tokens to customize component colors and radii.
- `public/styles.css` retains the studio layout, typography, responsive rules and decorative artwork.
- Alpine.js controls navigation and opens/closes the native dialog; HTMX continues to request server-rendered booking fragments and submit forms.

## Features

- Overview with booking-derived revenue, booking counts, and a September 2026 revenue chart.
- Server-side booking search and status filtering through HTMX HTML fragments.
- Alpine.js navigation and a native, keyboard-accessible booking dialog.
- Validated booking creation with atomic local JSON persistence.
- Booth inventory and CSV export with spreadsheet formula escaping.
- Responsive layout, local HTMX/Alpine assets, loading, empty, and error states.

## Data and boundaries

This is a local demo workspace, bound to loopback. Sample bookings are seeded in `data/bookings.json` on first launch; subsequent launches retain edits. Booth availability/session counts are illustrative. The chart covers September 2026; the top revenue card covers all confirmed/completed bookings. New bookings start Pending. CSV export includes all bookings.

There is no authentication, role management, payment processing, booking status editor, or connection to PicImpact. Connect those services and replace the single-process JSON store before production use. Run only one server against a data file. Fonts use Google Fonts with local sans-serif fallbacks; scripts are served locally.

`src/app.ts` owns HTTP routes; `src/store.ts` owns persistence and sample inventory; `views/` holds server-rendered pages and fragments; `public/` holds CSS and generated browser assets.

References: [HTMX documentation](https://htmx.org/docs/), [Alpine state](https://alpinejs.dev/directives/data), and [daisyUI with the Tailwind CLI](https://daisyui.com/docs/install/cli/).
