# Operator Terminology Migration Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Replace the product-facing “tenant/租户” concept with “operator/运营商” while preserving existing storage and compatibility contracts during the migration.

**Architecture:** `legacy-node` remains the product vocabulary and interaction reference. The independently deployed React SPA adopts the operator vocabulary for visible labels. The Go backend keeps `tenant_id`, the `tenants` table, and legacy routes as internal/compatibility identifiers, while new public response aliases and documentation use operator terminology.

**Tech Stack:** React, TypeScript, Vite, Go, Gin, GORM, JSON API, Markdown.

**Spec:** `docs/architecture/operator-terminology.md` and the existing legacy admin screens under `legacy-node/views/`.

## Task 1: Define the terminology boundary with a failing frontend test

- [x] Add a small shared vocabulary module for product-facing operator labels.
- [x] Add tests that require the settings and login surfaces to expose “运营商” terminology.
- [x] Run the focused frontend test and confirm it fails before implementation.

## Task 2: Migrate the web frontend product vocabulary

- [x] Update settings, login, empty-state, navigation, and capability labels from “租户” to “运营商”.
- [x] Move the SPA to operator-named request paths and login fields while keeping tenant-named backend aliases for rollback compatibility.
- [x] Add fallback handling for operator-named response fields where the API exposes additive aliases.
- [x] Run frontend tests, typecheck, and production build.

## Task 3: Align the Go public surface without breaking persistence

- [x] Add operator-named public aliases for organization summary fields where existing tenant-named fields are consumed.
- [x] Update user-facing API errors, seed labels, comments, and backend README wording to say operator.
- [x] Preserve `tenant_id`, `tenants`, and legacy `/api/tenant*` routes as compatibility identifiers.
- [x] Run Go tests, vet, and build.

## Task 4: Document the migration contract and verify the running system

- [x] Add the explicit operator-to-legacy naming map and rollout rule to architecture documentation.
- [x] Rebuild/restart the affected local services and verify health/readiness and the SPA routes.
- [x] Run repository diff checks and review the final change set for accidental data-contract renames.
