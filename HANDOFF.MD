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
