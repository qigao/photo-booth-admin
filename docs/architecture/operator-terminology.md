# Operator terminology contract

The product concept previously presented as “tenant” or “租户” is called “operator” or “运营商” in the new admin design.

`legacy-node` is the source of truth for the product model and UI semantics. The React web frontend must use “运营商” in visible labels, headings, permissions, empty states, and documentation intended for operators.

During the migration, these implementation identifiers remain stable for data and rollback compatibility:

| Product concept | New product term | Compatibility identifier | Rule |
| --- | --- | --- | --- |
| Organization owner | 运营商 / operator | `Tenant`, `tenants` | Keep in Go model and database until a separately planned data migration. |
| Organization scope | 运营商范围 | `tenant_id` | Keep in JWT, realtime filtering, and persisted records for compatibility. |
| Organization login selector | 运营商标识 | `operator_slug` | New clients send this key; Go still accepts `tenant_slug` from legacy clients. |
| Organization settings route | 运营商设置 | `/api/v1/operator/settings` | New clients use this route; `/api/v1/tenant/settings` remains a compatibility alias. |
| Operator member account | 用户名 | `User.Email` (email-shaped compatibility value) | `/api/v1` requires `username`; only the rollback `/api` routes accept email-shaped input during rollout. |

New clients use `operator_id` for explicit operator scope in query parameters and JSON request bodies. The `/api/v1` alias maps it to the internal `tenant_id` field before invoking compatibility handlers; `/api` keeps the old key. New public response aliases may use `operator`, `operator_id`, `operators`, or `total_operators` alongside the old fields. Clients should prefer the operator names and accept the tenant names during rollout. This vocabulary change does not alter MQTT topics, payment envelopes, authorization scope checks, or stored identifiers.
