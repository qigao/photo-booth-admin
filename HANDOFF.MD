# HANDOFF

## Frontend review notes

- `web-frontend` dependencies are not installed in a fresh checkout. Run `npm ci` before `npm test` or `npm run build`; otherwise `tsx` and `tsc` are reported as missing.
- In this Windows/npm environment, `npm run dev -- --host 127.0.0.1` is parsed as an npm CLI option and fails with `EUNKNOWNCONFIG`. Plain `npm run dev` starts Vite on `http://localhost:4173/`.
- Browser automation may expose neither Chrome nor the Codex in-app browser. Check the browser inventory before planning runtime UI verification, and report the missing surface instead of claiming visual checks ran.
- Keep browser auth forms native only when the API resolves to the SPA origin. A cross-origin native form follows backend-relative redirects on the API host; submit it through the credentialed API client and navigate on the SPA origin instead.
- In operator-scoped pages, invalidate earlier requests when the selected operator or page changes. Otherwise a slower response from the previous scope can overwrite the current view.
- A location summary row can represent multiple devices. Never implement its edit action by selecting the first matching device; edit devices from an unambiguous marker or device row.
- The route components already own their visible page titles and actions. Keep the shell title visually hidden outside overview routes so the UI does not repeat the same heading, while preserving the single page-level `h1` for assistive technology.
- Treat this admin as an Impeccable “Operate” surface: preserve the warm green identity, use fixed UI type sizes, avoid card-on-card depth and eyebrow labels, and reserve shadows for floating layers.
- Docker Compose's CLI `--env-file` supplies interpolation values but does not replace a service-level `env_file`. The EU Compose verification must set `FRAME_ADMIN_ENV_FILE` to `.env.example` and enable the `edge` profile before asserting that service; production keeps the `.env` default.
- The miniapp production audit can become stale even when direct package versions do not change. Refresh `miniapp/package-lock.json` with `npm audit fix --package-lock-only` and verify with `npm audit --omit=dev --audit-level=high` before merging.
- The EU host carries intentional uncommitted Flowie/Nginx deployment overrides. Before `git pull --ff-only`, stash only the explicit modified deployment files, then restore them and re-run config/Compose validation; do not blanket-stash unrelated host state.
- Before building on EU, align `FRAME_ADMIN_IMAGE_TAG` with an immutable `git-<12-character-commit>` value. A stale tag can silently overwrite an older release label even when the new image contents build correctly.
- Operator data scope must come from the authenticated session. Do not restore a platform-admin operator switcher or accept `operator_id` / `tenant_id` URL parameters in the order workspace; each operator must use its own login.
- Printer-store photo preview must stay order-scoped. Use the order-item view URL, which verifies the assigned order before signing the object, instead of granting printer stores tenant-wide gallery access.
- The standalone admin photo/gallery workspace was removed after order management took ownership of order-photo preview. Keep upload/storage APIs for device and client workflows, but do not restore `/photos`, `/images`, or `/photo-delivery` to the admin navigation.
- Password management has two distinct API paths: signed-in users change their own password through `/api/v1/auth/password`, while an authorized manager resets another account through `/api/v1/auth/users/:id`. Platform admins must retain `/members` navigation and frontend read/manage permission so they can reset an operator administrator without impersonating that operator.
- Session bootstrap must never rewrite the browser URL. Render a neutral session-checking state before `/auth/me` resolves, show login in place only for a confirmed 401, and keep transport/server failures in a retry state instead of treating them as logout.
