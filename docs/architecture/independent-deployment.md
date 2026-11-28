# Independent deployment boundaries

Frame Admin has two active web units. The browser loads the static Vite build and calls the Go business API. IoTPortal delivers authorized business facts to the Go BSI provider over HTTPS.

| Unit | Directory | Responsibility |
| --- | --- | --- |
| Admin SPA | `web-frontend/` | Operating overview, operator and member management, read-only order and payment history, settlement. |
| Admin API and BSI provider | `web-backend/` | Business account authorization, PostgreSQL projections, business reports, scoped object access and settlement evidence. |
| Native miniapp source | `miniapp/` and `field-miniapp/` | Historical customer and field clients. Migration to the corresponding current service is required before rollout. |

## Service ownership

| Owner | Boundary |
| --- | --- |
| IoTPortal | Device inventory and state, GIS, Flowie publication management, BSI delivery and device receipt tracking. |
| Flowie and RulesForge | Authenticated MQTT input and device delivery. Active signed packages select rules and output sinks. |
| Payment service | Channel callback verification, authoritative payment result and its event publication. |
| Admin | Accounting and reporting from normalized BSI order, confirmed payment and processed refund events. Settlement derives its minor-unit evidence from business records. |

See the [Admin BSI provider contract](../../web-backend/README.md#bsi-provider-for-iotportal) for supported events, keys and data scope. The old Node/EJS server remains accessible in Git history. Legacy protocol documentation may refer to the previous monolithic backend.

## HTTP and local development

- The Admin SPA uses `/api/v1`, with `/api` maintained as the legacy route alias. On the EU edge, the browser uses the relative `/gateway` base. `VITE_API_BASE_URL` contains a public HTTPS origin or a same-origin proxy prefix. Serve the static build separately and fall back application URLs to `index.html`.
- The Go service reads PostgreSQL, object storage, JWT/OIDC and optional BSI credentials from its server environment. `/health` without BSI headers is a process probe. `/ready` checks PostgreSQL connectivity and S3 configuration. `/metrics` exposes HTTP request counters. Use the authorized service checks to test object storage access.
- The BSI client uses the HTTPS API origin. Descriptor, query and event traffic share the BSI contract independently of the browser origin. Limit CORS to deployed browser origins when credentialed requests are enabled.
- Use the [Go startup guide](../../web-backend/README.md#run-locally) and [frontend startup guide](../../web-frontend/README.md#run-locally) with disposable local resources. Root [development checks](../../README.md#repository-tools-and-verification) cover tools, deployment configuration and the SPA browser fixture.

## EU deployment

The [EU Compose runbook](../../deploy/eu/README.md) describes the shared development host and edge. The Admin backend starts independently of Flowie readiness. IoTPortal manages gateway packages. The edge exposes the Admin SPA and BSI API on their configured HTTPS hosts.

1. Run the read-only `node deploy/eu/validate-config.mjs --config-file deploy/eu/.env` and resolve the Compose configuration using the runbook.
2. Publish the Admin frontend artifact and backend with server-only configuration. Preserve the deployed S3 signing region with `S3_REGION`.
3. Run `node deploy/eu/smoke.mjs --backend-url <api-origin> --frontend-url <admin-origin> --check-gateway --require-ready` against the intended deployment.
4. Verify BSI discovery and a known business event separately. Verify device MQTT and release health through IoTPortal using the corresponding signed package and client identity.
