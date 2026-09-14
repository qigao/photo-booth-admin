# Role-aware UI Refactor Specification

## Goal

Make the deployed admin and customer miniapp task-oriented for each supported role, responsive on small screens, and operable with keyboard and assistive technology.

## Required behavior

- Configuration reads must return the requested drafts, versions, bindings, deployments, and stations without leaking GORM query state between models.
- `user` and `printer_store` must land on `/bookings`; `admin`, `accountant`, and `super_admin` retain `/` as their home.
- Direct navigation to a page outside the current role must redirect to that role's home instead of rendering permission-only panels.
- Realtime WebSocket connection must start only after session authentication succeeds.
- The persistent migration banner must become a compact task header with one page-level `h1`.
- Mobile navigation must be collapsed by default, disclose itself with a labelled button, close after navigation, and remain fully visible on desktop.
- Empty financial trends must use a concise onboarding state instead of 24 zero-value rows.
- Operator dialogs must behave modally: Escape closes, background is inert, focus starts inside, and focus returns to the trigger.
- Device and audit UI copy must be Chinese.
- The login form must explain when the operator identifier is required without misrepresenting it as universally optional.
- The miniapp home must not link back to itself. Album thumbnails must load progressively without a separate “load first 12” action.

## Verification

- Go configuration regression test.
- Web frontend unit/render tests and production build.
- Miniapp unit tests, typecheck, and both target builds.
- Playwright role, mobile, keyboard, modal, zoom, and RTL checks against a local production preview.

