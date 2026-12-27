
# VPNPanel

## Project navigation

Start at `cmd/vpnpanel/main.go` for service wiring and `docs/panel.md` for data flow. `README.md` indexes the topic docs.

Follow existing package boundaries and nearby implementations. Reuse existing validation, HTTP, storage and UI helpers rather than introducing parallel implementations.

Keep user-facing strings and docs in Russian. Update relevant documentation when behavior changes.

## API and security

Trace requests from `frontend/src/api.ts` through `internal/access/` to `internal/httpapi/routes.go`.

Use `api.ts` for the configured base path and selected node. For remote endpoints, check `internal/httpapi/nodes.go` and the `cluster.Operation` allowlist in `internal/cluster/peer.go`.

Preserve admin mTLS through nginx and signed `/node-api` requests, including status probes. Public subscriptions use a separate listener in `internal/subscription/`.

Never expose private keys, subscription URLs, authentication secrets or rendered credentials in logs or error messages.

## Storage and cluster

Each node has one SQLite connection. Use `tx` throughout a transaction and close rows before the next query.

The leader distributes users and client templates. Nodes own their active Xray config and report local usage.

Preserve compatibility with existing SQLite databases. For schema changes, check migrations in `internal/store/`, explicit column lists in `internal/store/snapshot.go`, and replication, handoff and recovery in `internal/cluster/`.

## Users and traffic accounting

Use `id` for user records and statistics, `uuid` and `limited_uuid` for Xray credentials, and `sub_id` for the secret subscription link.

MAIN is unlimited. LIMITED aggregates usage across nodes by Moscow calendar month. Manual resets change the baseline without deleting history. Keep provider quotas separate.

Preserve final traffic collection before stopping managed Xray.

## Xray configuration

`POST /api/templates` edits the library. `PUT /api/xray-config` saves the selected node's source.

Trace rendering and activation through `internal/config/render.go`, `internal/assignment/config.go` and `internal/xray/runtime.go`.

Keep configuration persistence, validation and process state separate. Check `/api/runtime` for startup failures after a successful save.

## Frontend

Reuse existing Vue components, PrimeVue controls and shared styles. Handle loading, empty, error and unsaved states. Preserve compatibility with non-root deployment paths.

In `frontend/src/`, `Workspace.vue` polls node state. Use `mergeDraft.ts` to preserve local edits and `drafts.ts` to guard navigation. Never move a draft between nodes.

Edit frontend sources, not generated `frontend/dist` or release artifacts.

## Build and verification

Go embeds `frontend/dist`. On fresh checkouts, install frontend dependencies and build before compiling or running the full Go test suite. Rebuild after UI changes.

Commands from the repository root:

- Install frontend dependencies: `npm --prefix frontend ci`
- Build frontend: `npm --prefix frontend run build`
- Frontend tests: `node --test frontend/tests/*.test.mjs`
- Backend tests: `go test ./...`
- Static analysis: `go vet ./...`

Use `go.mod` and `.github/workflows/build.yml` as the source of truth for toolchain versions and CI verification.

