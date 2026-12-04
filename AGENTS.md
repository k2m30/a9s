# Repository Guidelines

## Project Structure & Module Organization

- `cmd/` contains entrypoints and helper binaries: `cmd/a9s` (main app), `cmd/refgen`, and preview tools.
- `core/` holds the renderer-free production code:
  - `core/aws/` read-only AWS fetchers and service clients.
  - `core/app/` headless controller shared by the TUI and web mode.
  - `core/runtime/` app core; `core/runtime/messages/` typed Cmd/Event messages.
  - `core/catalog/` + per-category `core/aws/catalog_*.go` the resource registry (`ResourceTypeDef` literals).
  - `core/resource/` backward-compat alias layer over `core/catalog` (types + pagination metadata).
  - `core/config/` default and user view configuration loading.
  - `core/demo/` synthetic fixtures used by `--demo` mode.
- `internal/tui/` holds the Bubble Tea UI (views, layout, keys, styles).
- `tests/unit/` is the primary regression suite; `tests/integration/` covers integration-tagged flows.
- `docs/`, `website/`, and `releases/` hold product docs and release notes.

## Build, Test, and Development Commands

- `make build` builds `./a9s` with version metadata.
- `make run` builds then starts the binary locally.
- `make test` runs the unit suite (`go test ./... -count=1`, no race); `make test-race` adds `-race -shuffle=on`.
- `make integration` runs integration tests (`-tags integration`).
- `make lint` runs `golangci-lint` with repo config.
- `make security` runs `govulncheck ./...`.
- `make verify-readonly` fails if write-style AWS API calls are introduced.
- `make coverage` generates `coverage.out` and prints function coverage.

## Coding Style & Naming Conventions

- Go version: `1.26.x` (see `go.mod`).
- Formatting is enforced with `gofmt` (`make fmt`); do not hand-format.
- `.editorconfig`: tabs for `*.go`, 2-space indentation for YAML/Markdown/JSON.
- Keep naming aligned with existing patterns:
  - AWS fetchers in `core/aws/<service>.go`.
  - Tests as `*_test.go`, often scoped by feature (example: `qa_pagination_view_test.go`).
- Follow read-only architecture: no mutating AWS operations in runtime code.

## Testing Guidelines

- Add/update tests with every behavior change; prefer TDD (failing test first).
- Run at minimum: `make test lint verify-readonly` before opening a PR.
- For cross-package confidence, run `make coverage`.
- Integration tests are opt-in and should be run when touching end-to-end behavior.

## Commit & Pull Request Guidelines

- Use Conventional Commits (`feat:`, `fix:`, `test:`, `docs:`), matching recent history.
- Keep commits focused and atomic; include tests in the same PR when applicable.
- PRs should follow `.github/pull_request_template.md`:
  - clear summary and linked issues (`Fixes #123`)
  - change type checked
  - checklist completed (`make test`, `make lint`, docs updates if needed)
- If UI behavior changes, include a screenshot/GIF or terminal capture for reviewers.
