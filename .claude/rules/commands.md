# Commands

- `make build` — build `./a9s`
- `make test` — unit suite (`go test ./...`, no race detector)
- `make test-race` — `-race -shuffle=on`, timeout `RACE_TIMEOUT`; not in the pre-push gate. Run it when a change adds a goroutine, a shared cache or a fake that parallel reads call
- `go test ./tests/unit/ -run TestResourceList -count=1 -v` — run one test by name
- `make lint` — golangci-lint incl. gofmt
- `make security` — govulncheck
- `make check-deps` — outdated direct modules, a newer Go patch, newer pinned GitHub Actions; bump before a push
- `make gofix` — fails on unfixed `//go:fix inline` directives; apply with `go fix -inline ./...` only on a tree that compiles, because it discards edits on one that does not
- `make mdlint` — markdown lint
- `go run ./cmd/viewsgen/` — regenerate `.a9s/views/*.yaml` after a change to `core/config/defaults_*.go`
- `go run ./cmd/refgen/ > core/config/views_reference.yaml` — regenerate the views reference from AWS SDK struct reflection (no credentials needed); re-run after an AWS SDK version update
- `./a9s --demo` — fixture data, no credentials. Drive it only through the tmux smoke scripts (`make smoke`) or the scenario harness, never interactively
