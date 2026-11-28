# Development

Use Go 1.27.4 (see `backend/go.mod`), Node.js 24, npm, and Git. Install the frontend and product-UI workspace together from the repository root; do not symlink `node_modules` between checkouts. The daemon ACP runtime in `runtime/acp` has its own deployment lockfile.

```sh
npm ci
npm --prefix frontend run thin:dev
```

The thin client needs a separately running, paired daemon. It never starts one. Its state defaults to `~/.ao/thin-client`; use a scratch `AO_DATA_DIR` for testing. Do not use production daemon data for tests.

```sh
npm --prefix frontend run thin:build
npm --prefix frontend test
npm --prefix frontend run thin:audit
npm --prefix frontend run thin:package
npm --prefix packages/product-ui run typecheck
npm --prefix packages/product-ui test
cd backend
go build ./...
go test ./...
go test -race ./...
go vet ./...
```

Run focused tests first, then complete suites for changed areas and the applicable commands in `.github/workflows`. Packaging on a different OS requires that OS's runner. Record unavailable checks explicitly; do not count a build as a typecheck or a focused suite as full validation. The full frontend suite includes retained shared views and transport tests; `thin:test` alone covers only the thin-client directory.

On Linux the thin launcher prepares Electron's sandbox helper. Keep sandboxing enabled. Use a separate checkout and scratch state for real desktop verification; install that checkout's dependencies independently.

## Generated contracts

The daemon API is code-first. Edit `backend/internal/httpd/controllers/dto.go` and the operation registry in `backend/internal/httpd/apispec/specgen/build.go`, including schema registration, then run:

```sh
npm run api
```

Commit both `backend/internal/httpd/apispec/openapi.yaml` and `frontend/src/api/schema.ts`. Run `go test ./internal/httpd/...` from `backend` for route/spec checks.

Edit SQLite queries or add a migration, then run `npm run sqlc`; never hand-edit `backend/internal/storage/sqlite/gen`. Create migrations with `npm run migration:create -- <snake_case_name>`. The fork has one canonical baseline and an atomic transition from current pre-fork databases. Older schemas and future versions are rejected; no upstream migration history is retained. Add subsequent migrations rather than editing the baseline.

Use feature branches, conventional commits, and the repository PR template. Never deploy or publish release artifacts as a test.

Draft PRs targeting `main` run the same selected CI lanes as ready PRs. Stacked PRs targeting another branch wait until they target `main`; the `ci:full` label runs every lane on a PR to `main`.

## Desktop artwork

`assets/brand/ruto.svg` and `assets/brand/AO.icon` are the source artwork for the desktop icons and mascot. On macOS with Xcode/Icon Composer, `swift scripts/generate-brand-assets.swift` regenerates the artwork, icon catalog and raster formats. Keep generated `frontend/assets/icon.*` and `Assets.car` with their sources when changing the brand.
