# Vault Pulse Architecture

## Runtime Topology
- **Entrypoint (`cmd/server/main.go`)**: Binds `PORT` (default `8080`), installs a `SIGTERM` / `SIGINT` signal handler that marks the server draining and executes a 20-second `http.Server.Shutdown` grace period.
- **HTTP Router & Middleware (`internal/app/server.go`)**: Registers `/healthz` and `/readyz` first on `http.ServeMux`, followed by `/static/` and application routes (`/`, `/api/pulse`, `/chat`, `/mail`, `/app`, `/login`, `/logout`).
- **Embedded Frontend (`internal/app/web`)**: Embeds Go HTML templates and static assets (`Red Hat Display` and `Red Hat Text` font declarations/files under `/static/fonts/`, CSS with `@media (max-width: 1200px)` hiding `.secondary-nav`, and vanilla JS telemetry monitors/console).

## Container & Verification Workflow
- Multi-stage `Dockerfile` builds on `golang:1.26-alpine` and runs on `alpine:3.21` as non-root `65532:65532` with `EXPOSE 8080` and a `HEALTHCHECK` targeting `/healthz`.
- Before any platform action, run `go vet ./...` and `go test ./...`, verify `/healthz` and `/readyz` locally, and require explicit user approval before `commit`, `push`, `build`, or `deploy`.
