# Web backend

Admin stores business facts and serves the React reporting and operator-management pages. IoTPortal manages devices, credentials and Flowie releases. Flowie receives device MQTT and runs the signed RulesForge package. Portal checks the package generation, stores the approved business event and delivers it to Admin over BSI HTTPS.

## Run locally

Use an isolated PostgreSQL database and S3 storage account. Set `DATABASE_URL`, `STORAGE_DRIVER=s3`, `S3_ENDPOINT`, `S3_REGION`, `S3_ACCESS_KEY`, `S3_SECRET_KEY` and `S3_BUCKET`. Set `S3_REGION` to the region your storage endpoint expects for request signing. On existing deployments, keep the previously used signing region during cutover. Use a local secret manager or protected environment for credentials.

```powershell
go test ./...
go vet ./...
go run ./cmd/server
```

The `/api/v1` and `/api` paths share the business routes. The service exposes operator and member administration, business analytics, read-only order and payment history, and settlement reconciliation. Historical records and IDs remain available for business attribution. Device status, broker credentials, print dispatch, payment gateway operations and field deployment belong to their respective upstream owners.

The `/health` probe without BSI headers reports process liveness. `/ready` checks PostgreSQL connectivity and reports whether S3 is configured. `/metrics` exposes HTTP request counters. For platform administrators, `GET /api/v1/service-health` reads saved database, S3 and RustFS probe results. `POST /api/v1/service-health?service=<id>` runs the selected probe. HTTP 207 reports a result that could not be saved.

## BSI provider for IoTPortal

Enable provider `photo-booth-admin` with `BSI_TENANT_ID` (immutable operator ID), `BSI_GROUP_ID` (the authorized BSI group representing that operator), and `BSI_QUERY_TOKEN` (a random base64url bearer token of 43–128 characters). Add `BSI_EVENT_SOURCE=service:retro-facts` and a separate `BSI_EVENT_TOKEN` of the same format to enable business event reception. Set the source ID to the one configured in Portal. Omit all BSI variables when the provider is disabled. In EU, use the HTTPS API origin for the BSI service.

| Request | Function |
| --- | --- |
| `GET /health` with BSI headers | Verify the configured tenant is available. |
| `GET /api/v1/service/descriptor` | Discover capability, revision and schemas. |
| `POST /api/v1/query` | `orders.daily.query` counts visible orders by UTC creation date. |
| `POST /api/v1/events` | Validate and store a normalized business fact. |

All BSI requests carry `Authorization: Bearer …`, `BSI-Version: 1.0` and `X-Request-ID`. The POST routes use `Content-Type: application/json` and the current descriptor revision in `BSI-Revision`. The descriptor revision is `1.0.0` with query only or `1.1.1` with event reception enabled. Query, discovery and BSI health use the query token. Event delivery uses the event token.

The query takes exactly one authorized group, a half-open UTC range of at most 31 days, and a page limit of 1–31. Days without orders have no row. Counts use decimal strings. Cursors expire after five minutes and bind the query and its original observation time.

Events use schema version `1.0.0` with the BSI envelope and exactly one group in `subject.groupIds`. The service verifies tenant, source, group, type and field values. Event IDs are stable across retries. The fact and its receipt commit together before HTTP 204. Replaying the same event returns HTTP 204 without writing it twice. Conflicting data returns HTTP 409. If a payment or refund arrives before its referenced fact, Admin returns HTTP 503 with `Retry-After` so Portal can retry in its durable outbox.

| Event type | Required fields in `data` | Optional fields |
| --- | --- | --- |
| `orders.recorded` | `orderId`, `amountMinor`, `currency` | `terminalId`, `locationId` |
| `payments.confirmed` | `paymentId`, `orderId`, `amountMinor`, `currency`, `provider`, `environment` | `paymentVersion`, `transactionId` |
| `refunds.processed` | `refundId`, `paymentId`, `amountMinor`, `currency` | |

All data fields are strings. `amountMinor` is a positive integer in cents or the corresponding minor currency unit. Supported currencies are CNY, USD and EUR. Each order has one confirmed payment, with the same amount and currency as the order. Partial refunds are supported up to the confirmed amount. Production payment and refund facts come from the authoritative transaction service. Retro device observations and payment-application acknowledgments do not represent confirmed settlement evidence.

In Portal, configure the RulesForge sink source and the `photo-booth-admin` provider, map one approved local group to `BSI_GROUP_ID`, and bind `tokenEnv` to the query token and `receiveTokenEnv` to the event token. Discover both contracts and publish the business routes against the intended signed Flowie package. Operator statistics use BSI data after it commits; the historical order and settlement data stay in PostgreSQL.

## Cutover and rollback

Keep the previous images and a PostgreSQL backup. Schema additions preserve existing records. Publish the Portal routing and validate the new report using known order and settled payment examples. Review any legacy credentials previously issued to Admin users in Portal/Flowie before switching that deployment over. Future Admin account operations manage business identities, and Portal/Flowie manage gateway credentials.

Pause the Portal routes before rolling back Admin to a version that cannot receive the events. Retain Portal delivery records and the Admin fact receipts for replay after restoring the newer version. Historical broker and device tables are preserved for the handoff.
