# Unified EU Compose Specification

## Requirement

`deploy/eu/docker-compose.yml` is the single Git-managed Compose entry point for the EU environment and must define these first-class services:

- `postgres`: the persistent PostgreSQL repository used by Flowie;
- `flowie`: the Flowie broker and control plane;
- `backend`: the Frame Admin Go API and MQTT client;
- `frontend`: the React/Vite admin SPA;
- `mini`: a containerized, deterministic build of both native miniapp targets, exposed only as private downloadable build artifacts.

The existing HTTPS edge, certificate renewal and backend data initialization services remain in the same Compose project.

## Runtime boundaries

- Miniapp output remains native WeChat and Alipay code. The `mini` container may serve immutable `dist/weapp` and `dist/alipay` artifacts for operator retrieval, but must not claim to run either platform runtime.
- Flowie continues to use its existing immutable EU image, TLS configuration and plugins through a configurable absolute `FLOWIE_DATA_DIR`. For this cutover, the operator selected a clean Flowie reset: delete only the existing PostgreSQL data and Flowie runtime state after the replacement stack has passed build/config validation; preserve configuration, certificates and plugins.
- Flowie keeps host networking because its validated configuration and TLS material bind loopback ports and refer to PostgreSQL at `localhost:5432`.
- The backend also uses host networking and binds its HTTP server to loopback. Its hosts entry resolves the Flowie certificate hostname to `127.0.0.1`, and it mounts only the Flowie control CA, never Flowie private keys. This is required because the validated Flowie listeners do not accept traffic through Docker's bridge gateway.
- PostgreSQL is not public. Its host port remains bound to `127.0.0.1` for the host-networked Flowie process.
- The web frontend and mini artifact server publish loopback-only host ports. The host-networked edge proxies the frontend and backend through loopback; mini is not routed by the public edge.

## Configuration and safety

- Server secrets remain in the root-only `deploy/eu/.env`; examples contain placeholders only.
- `FLOWIE_SERVER_IMAGE` must be an immutable non-`latest` tag or digest.
- Compose configuration validation must fail when required PostgreSQL/Flowie ownership settings are missing or unsafe.
- The migration must stop the old `flowie-booth-dev` containers only at the cutover boundary. The destructive reset is limited to `${FLOWIE_DATA_DIR}/postgres` and `${FLOWIE_DATA_DIR}/flowie/state`; backend data, Flowie configuration/TLS/plugins, and unrelated Docker projects remain untouched.

## Acceptance

- `docker compose config` resolves a project containing `postgres`, `flowie`, `backend`, `frontend`, and `mini`.
- Both miniapp targets build and pass the artifact checker inside the mini image.
- PostgreSQL and Flowie are healthy; backend, frontend, mini, edge and certbot are running.
- The public deployment smoke test passes and backend `/ready` reports HTTP 200 after Flowie/MQTT convergence.

