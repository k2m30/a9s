# Repository Guidelines

## Project Structure & Module Organization

- `cmd/` — `a9s` (main app) plus generators and gate tools: `readmegen`, `viewsgen`, `refgen`, `catalogen`, `readonlycheck`, `democount`, `snapshot`, `checklist`, `preview`.
- `core/` holds the renderer-free production code:
  - `core/aws/` read-only AWS fetchers and service clients.
  - `core/app/` headless controller shared by the TUI and web mode.
  - `core/runtime/` app core; `core/runtime/messages/` typed Cmd/Event messages.
  - `core/session/` session state, cleared by `Rotate()` on a profile or region change.
  - `core/web/` web mode lane.
  - `core/iampolicy/` IAM policy parsing and evaluation.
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
- Drive `./a9s --demo` only through the tmux smoke scripts (`make smoke`) or the scenario harness (`tests/integration/SCENARIO_HARNESS.md`), never interactively.

## Invariants

- Read-only: no mutating AWS operations in runtime code.
- One owner per fact. A fix that would compute a fact that is already computed elsewhere routes through the existing owner; a fix for one resource type is checked against the sibling types and the other lane (TUI vs web).
- Behaviour that varies by resource type is a field on `ResourceTypeDef`, not reflection or field-name matching.
- A failed, denied or throttled AWS read reaches the operator as an error with the partial results kept; it is never skipped with `continue`, `return nil` or `_ = err`.
- No real environment data in tracked files: use account `123456789012` and profile `example-readonly`. `scripts/check-no-real-data.sh` blocks leaks; run `make install-hooks` once per clone.

## Coding Style & Naming Conventions

- Go version: `1.26.x` (see `go.mod`).
- Formatting is enforced by `make lint` (`gofmt`).
- Tabs for `*.go`, 2-space indentation for YAML/Markdown/JSON (`.editorconfig`).
- AWS fetchers live in `core/aws/<service>.go`.
- Comments say what the code cannot: rationale, constraints, external facts. Incident history, task numbers and reviewer talk go in the commit message.
- Generated files are never edited by hand: `README.md` (`go run ./cmd/readmegen/ > README.md` from `docs/README.tmpl.md` and `docs/shared/`), `.a9s/views/*.yaml` (`go run ./cmd/viewsgen/`), and the generated blocks in `docs/` (`go run ./cmd/catalogen`; `make check-catalogen` verifies).

## Testing Guidelines

- A behaviour change starts with a test that fails for the stated reason; the test asserts what AWS or the documented contract makes true, not the current output.
- Add or update tests with every behaviour change.
- Integration tests run with `make integration`, which is part of `make ready-to-push`.

## Commit Guidelines

- Use Conventional Commits (`feat:`, `fix:`, `test:`, `docs:`), matching recent history.
- Work lands on `main`; one commit per concern, tests in the same commit.
- A user-visible change adds a line under `Unreleased` in `CHANGELOG.md`.
- Do not bypass hooks (`--no-verify`); diagnose a hook failure.
- Before a push: `make ready-to-push`.
