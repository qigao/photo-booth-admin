# WeChat and Alipay customer mini-programs

Tracked in Issue125 and PR124. This extends the customer web/MQTT workflow in [customer-printing.md](customer-printing.md). The shared client is in `miniapp/`, with its own package lock and independent builds. The admin frontend and MQTT device protocol remain separate.

## Accounts and login

`customer_accounts` owns albums permanently. `customer_sessions` holds expiring, revocable opaque sessions; only a SHA256 token digest is stored. Platform identities are keyed by `(provider, appId, subject)`, using WeChat openid or Alipay oauth-token user_id verified on the backend. Nicknames, phone numbers and client-supplied user IDs never merge accounts.

The client obtains a platform login code and submits only `{provider,code}`. The server exchanges it against the fixed official HTTPS endpoint, validates the response and issues its own Bearer token. Codes are reserved before awaiting exchange to reject concurrent replay. No platform session key, access token, app secret, signing private key or MQTT credential is returned to the client. Missing server credentials return503 with a clear unconfigured state; there is no production mock-login fallback.

Server environment (kept outside source control):

| Variable | Meaning |
| --- | --- |
| FRAME_WECHAT_APP_ID | WeChat mini-program AppID |
| FRAME_WECHAT_APP_SECRET | WeChat backend AppSecret |
| FRAME_ALIPAY_APP_ID | Alipay mini-program application ID |
| FRAME_ALIPAY_PRIVATE_KEY | Application RSA private key, PEM or PKCS8 base64 |
| FRAME_ALIPAY_PUBLIC_KEY | Alipay verification public key, PEM or SPKI base64 |
| FRAME_PUBLIC_ORIGIN | Canonical public origin used in generated customer QR links |

Alipay keys can use escaped newlines in environment values. The adapter uses official `alipay-sdk` for RSA2 signing and raw response signature verification. HTTP transport disallows redirects and bounds the whole exchange to five seconds and64KiB. The SDK's urllib dependency is pinned to patched4.9.1. Source references: [Alipay oauth token](https://iopenhome.alipay.com/docs/ac/solution_api/oauth_token), [official SDK](https://github.com/alipay/alipay-sdk-nodejs-all), [WeChat login](https://developers.weixin.qq.com/miniprogram/dev/framework/open-ability/login.html).

## Linking accounts

Both platforms initially create independent accounts. In the first account, generate a five-minute link ticket. In the other authenticated account, paste/scan it and explicitly join. Return to the initiating account, refresh the verified platform and explicitly confirm the merge. Creating/scanning a ticket does not merge anything by itself.

The final transaction moves albums, consumed claims, identities and customer payment-request ownership to the initiator, revokes all source sessions and cancels other pending link attempts. Existing print jobs and immutable order facts are unchanged. A duplicate platform identity, payment request-key collision, or identical order ID across the two accounts rejects the merge before any mutation. Re-login on either linked platform resolves to the same permanent account. There is no automatic account merge by a customer's name.

Existing browser sessions and their albums survive schema29→30. Browser account-link controls allow a current guest session to join its historical albums with a verified mini-program account using the same explicit two-account process. Losing an unlinked anonymous browser token does not prove ownership; there is no automatic recovery by order ID.

## JSON API

All paths start `/api/v1/customer`. POST requires `Content-Type: application/json`. Except config/login, requests require `Authorization: Bearer <opaque session token>` from a verified platform login. Admin and browser cookies never authorize these endpoints. Errors have `{error:{code,message}}`; private responses are no-store. The old `/api/customer` path is not a client contract; it may be retained only as a controlled rollback alias during deployment.

| Method/path | Body / response |
| --- | --- |
| GET /config | Available login providers, `paymentMode: provider_qr`, `paymentBeforeLogin: true`, and `paymentBinding: verified_webhook`; no credentials |
| POST /login | `{provider,code}` → token,customerId,expiresAt,provider |
| GET /me; POST /logout | Current account; revoke current token |
| GET /albums; GET /albums/:id | Own paid albums/details; optional printerToken filters dealer |
| GET /albums/:id/photos/:index | Authorized HTTPS S3 URL with60-second expiry; exact session and photo authorization rechecked after signing |
| POST /claims | `{token}` → claimed orderId (legacy compatibility; not shown in normal UI) |
| GET /printers/:token | Enabled current printer metadata |
| POST /printers/:token/print | `{orderId,requestKey}` → existing/new initial attempt |
| POST /albums/:id/payment | `{requestKey}` → durable queue request (legacy compatibility; provider comes from login session) |
| POST /links | `{}` → id,token,expiresAt |
| POST /links/join | `{token}` → joined status |
| GET /links/:id; POST /links/:id/confirm | Initiator-only status and explicit merge |

The supported pay-first flow uses the station's provider QR: the customer pays with WeChat or Alipay, the verified provider callback is received, and only then does the mini-program login with the same platform account. The verified payer subject is bound only when the payment account AppID matches the corresponding mini-program login AppID. Payment settlement remains authoritative even if an already-owned order produces a permanent ownership conflict. Photos are read from MinIO through short-lived backend-issued HTTPS URLs; the mini-program scans a printer QR only after selecting a paid, ready album, then submits immutable order quantities for fulfillment. The mini-program never accepts an order/payment ID as proof of ownership. Legacy simulated-payment and claim endpoints remain available for migration compatibility but are not part of the normal mini-program UI.

## Build and platform acceptance

See [miniapp/README.md](../miniapp/README.md) for exact install/build/import steps. Configure `FRAME_MINIAPP_API_ORIGIN` to the public canonical HTTPS backend origin at client build time. It is a public address, never a secret. `npm run miniapp:verify` at repo root typechecks, tests, builds both mini-program targets and scans both output directories for server-only credentials after `npm --prefix miniapp ci`.

Inside either mini-program, scanning a supported `/customer/claim/:token`, `/customer/printer/:token` or `/customer/link/:token` URL works through the client parser and explicit confirmation flow. Opening the mini-program directly from the host app's external scanner additionally requires each platform's registered URL-QR/launch configuration. A generated ordinary HTTPS QR is not automatically a platform-issued mini-program code. Platform-generated code APIs and routing rules must be configured/validated for the actual AppIDs; the client handles supported launch-query URLs without assuming that registration exists.

Each platform needs its own registered app, developer-tool import, configured HTTPS request/image/download domains (including the actual S3 host), device acceptance and review/release. Build success validates artifacts; it is not proof of real platform login, automatic external scanner launch, payment eligibility or published availability. No code is uploaded/published by this change and no platform credentials are committed.

## Verification

- Backend:368 tests; Chrome browser:36 tests, including the legacy account-link modal flow.
- Native client:15 tests, TypeScript checks, and both weapp/alipay production builds.
- Migration29 to30 rehearsed against a verified backup; all77 historical business tables preserved, integrity and foreign-key checks passed.
- Independent final security review found no remaining blocking defects. Production dependency audits are clean;18 development-toolchain findings remain documented in [DEPENDENCY-AUDIT.md](../miniapp/DEPENDENCY-AUDIT.md). Native login/device acceptance and publishing are pending actual platform configuration.

## Read-only configuration preflight

From the repository root, run `npm run miniapp:preflight` with the server environment already loaded. To load a protected local environment file explicitly:

```powershell
node --env-file=C:/projects/photo-booth/admin/data/miniapp.env --import tsx src/miniapp-preflight-cli.ts
```

The file stays outside source control. Alongside the server credentials listed above, set `FRAME_MINIAPP_API_ORIGIN` to the same HTTPS origin as `FRAME_PUBLIC_ORIGIN`, and `FRAME_MINIAPP_PHOTO_ORIGIN` to the actual origin returned by signed-photo URLs (for example `https://files.my-photo.xyz`). The photo origin can differ from `FRAME_S3_ENDPOINT`; this check does not assume a bucket addressing style. These release-preparation checks require DNS domains and the default HTTPS port.

The command only reads configuration and parses key material locally. It does not open a database, contact providers, change developer-tool projects or upload a package. Exit0 means the checked configuration is present and structurally valid; exit1 means missing/invalid configuration; exit2 means unsupported CLI arguments. Output contains fixed diagnostic messages and accepted public domains, never credential values or parser errors. `releaseVerified` is always false. A passing result cannot verify credentials, domain ownership/registration, backend reachability, built bundle configuration or a published app.

Pass only public `FRAME_MINIAPP_API_ORIGIN` to the client build process. Keep the credential environment file confined to server/preflight processes; do not copy it to miniapp sources or upload it to developer tools.

Use [miniapp-native-acceptance.md](miniapp-native-acceptance.md) to record separate device evidence for each platform. Missing credentials and unperformed native checks remain open in Issue125.
