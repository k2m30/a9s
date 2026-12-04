# a9s Codebase Checklist

Tailored for a Go TUI application built with Bubble Tea v2, Lipgloss v2, and AWS SDK Go v2.

---

## Design Principles

### KISS (Keep It Simple, Stupid)

- [ ] No abstraction without a concrete second use case — three similar lines > a premature helper
- [ ] No configuration for things that have one correct value
- [ ] No generics unless the type constraint eliminates real duplication across 3+ call sites
- [ ] Control flow is linear and obvious — no clever tricks, no callback chains
- [ ] A new contributor can understand any file in under 5 minutes

### DRY (Don't Repeat Yourself)

- [ ] Shared logic extracted only when identical code appears in 3+ places (not 2)
- [ ] Extracted helpers live as close to their callers as possible (same package > utility package)
- [ ] Test helpers live in `tests/unit/helpers_*.go` — not duplicated across test files
- [ ] SDK fakes follow the one-configurable-fake-per-SDK-interface convention in service-named files (`tests/unit/fakes_athena_test.go`, `fakes_s3_test.go` are the pattern) — never wave/batch-named fake files
- [ ] AWS fetchers follow a consistent pattern but are NOT generated or abstracted into a framework — each is a straightforward function
- [ ] Style constants defined once in `styles/palette.go` — never inline hex strings

### YAGNI (You Aren't Gonna Need It)

- [ ] No feature flags, plugin systems, or extension points that aren't actively used
- [ ] No interfaces defined before they have 2+ implementations or a mock requirement
- [ ] No backward-compatibility shims for removed features — delete cleanly
- [ ] No configuration options for behavior nobody has asked to customize
- [ ] Per-type view files (`~/.a9s/views/<type>.yaml`) exist because users need them — not because they might someday

### TDA (Tell, Don't Ask)

- [ ] Views receive messages and act — they don't query the root model for state
- [ ] `Update()` returns commands — callers don't inspect model fields to decide what to do next
- [ ] AWS fetchers receive clients and return resources — they don't reach into global state
- [ ] `messages.Navigate` tells the root where to go — views don't ask "what view am I?"
- [ ] `messages.Flash` tells the root what to display — views don't read flash state directly

### SOLID

**Single Responsibility:**
- [ ] Each view model in `internal/tui/views/` renders one screen kind (menu, list, detail, text, help, identity, selector, reveal, costs)
- [ ] Each fetcher handles one AWS resource type
- [ ] Logical screen state lives only in `app.Controller` (`core/app`); the TUI stack (`stack []*rendererState`, `internal/tui/app_stack.go`) holds only renderer state
- [ ] `core/runtime/messages/` is data definitions only — no behavior beyond the `Cmd`/`Event` marker and generation-stamp methods

**Open/Closed:**
- [ ] New resource types added by creating a fetcher file + a catalog literal in `core/aws/catalog_*.go` — no existing code modified
- [ ] New screens added as a controller screen (`runtime.ScreenID` + its state in `core/app`) + an `rsKind` and a free render function in `internal/tui/renderer.go`
- [ ] Columns and detail fields extensible via per-type view files (`~/.a9s/views/<type>.yaml`) without touching Go code

**Liskov Substitution:**
- [ ] Every screen is a `rendererState` on one stack — the root model treats them uniformly and dispatches on `rs.kind`
- [ ] All AWS fetchers satisfy the `domain.PaginatedFetcher` signature — the catalog dispatches without type knowledge

**Interface Segregation:**
- [ ] Fetchers take the narrowest AWS interface they call — mocks implement exactly what they test
- [ ] No shared view interface — view models are concrete types with no forced methods

**Dependency Inversion:**
- [ ] Views depend on `messages`, `keys` and the controller's `core/app` body types — not on the root `internal/tui` package
- [ ] Fetchers depend on SDK interfaces — not on concrete SDK clients
- [ ] Root model reads screen state through `Controller.Snapshot()` — it does not hold view model instances

---

## Package Design

- [ ] Package name describes what it provides, not what it does (`resource` not `resourceutils`)
- [ ] No circular imports between packages
- [ ] `core/` is the importable, renderer-agnostic domain surface (dual-licensed by design); `internal/` holds only the `tui/` Bubble Tea adapter — the compiler's import boundary applies to `internal/tui` only
- [ ] Package paths are flat over deep (`internal/tui/views` not `internal/tui/components/views/models`)
- [ ] Dependency direction is strictly enforced:
  - `views` -> `keys`, `layout`, `styles`, `text` (within `internal/tui`) and `core/app`, `core/runtime`, `core/runtime/messages`, `core/config`, `core/domain`, `core/fieldpath`, `core/resource`
  - `messages` -> `core/domain`, `core/resource`, `core/costs` only
  - `layout` -> `styles`, `text` (within `internal/tui`)
  - `text` -> stdlib + `charmbracelet/x/ansi` + `core/domain` only
  - `styles` -> stdlib + lipgloss + `core/domain` only
- [ ] `layout` never imports `views` (views -> layout is the allowed direction)
- [ ] `views` never imports the root `internal/tui` package (communicate via messages only)
- [ ] `messages` never imports anything in `internal/tui/`
- [ ] Nothing in `core/` imports Bubble Tea, Lipgloss or `internal/` (`make verify-renderer-free`)

---

## Interfaces

- [ ] AWS service interfaces are defined in the per-service file `core/aws/<service>_interfaces.go` (one file per AWS service; `interfaces.go` itself holds only the package doc)
- [ ] Base interfaces wrap one SDK operation (e.g., `EC2DescribeInstancesAPI`); a fetcher that needs several takes a composite (e.g., `EC2FetchInstancesAPI`) or the service's test-seam interface (e.g., `ASGAPI`) — the arch review reports multi-method ones as WARN, not FAIL
- [ ] Functions return concrete types, accept interfaces
- [ ] No view-level interface exists — the arch review fails if `type View interface` reappears in `internal/tui/`
- [ ] No preemptive interfaces — created only when mocking is needed or 2+ implementations exist

---

## Error Handling

- [ ] Errors wrapped with context: `fmt.Errorf("doing X: %w", err)`
- [ ] AWS errors classified via `ClassifyAWSError()` before display
- [ ] API errors surfaced to the user via `messages.APIError` -> flash message
- [ ] No ignored errors — every `_ =` has a justifying comment
- [ ] Config loading returns `(nil, nil)` for "not found" vs `(nil, error)` for parse failures

---

## Dependency Injection

- [ ] Constructor injection via `New*()` functions — keys, config, and clients passed in
- [ ] Composition root is `cmd/a9s/main.go` -> `tui.New()` -> `runtime.Bootstrap` + `app.New(core)`
- [ ] AWS clients created once per profile/region by `(*Model).connectAWS` (`internal/tui/fetch_adapter.go`) and stored on `session.Session` (`Clients`), not on the root model
- [ ] No service locators or runtime dependency lookup

---

## Bubble Tea v2 Architecture

- [ ] `Init() tea.Cmd` (not `(tea.Model, tea.Cmd)` — that was BT v1)
- [ ] Root `View() tea.View` via `tea.NewView(string)` — view models return `string`
- [ ] Root `Update() (tea.Model, tea.Cmd)` — view models `Update() (ConcreteType, tea.Cmd)`
- [ ] ALL I/O in `tea.Cmd` — never block `Update()`
- [ ] `View()` is pure — no side effects, no I/O, no sorting, no data mutation
- [ ] `tea.Tick()` used for timed operations (flash clear)
- [ ] `tea.Batch()` used to combine multiple commands
- [ ] Alt screen set on all `tea.View` returns: `v.AltScreen = true`
- [ ] Minimum terminal size guarded (60 cols, 7 rows) before rendering

---

## View Stack

- [ ] The TUI stack is `stack []*rendererState` with `pushRS` / `popRS` / `activeRS` (`internal/tui/app_stack.go`), not a flat enum or router
- [ ] A `rendererState` holds only renderer state (viewport, search, right column, scroll, reveal payload, help context, size) — never a view model or screen data
- [ ] The controller screen stack (`app.Controller`, `core/app`) and the TUI stack move together; `popRS` pops the TUI entry only when the controller stack got shorter
- [ ] Only the root model satisfies `tea.Model`; view models are plain structs built per render
- [ ] `propagateSize()` sets the size on every `rendererState` in the stack, not just the active one
- [ ] `popRS()` returns `false` when only one entry remains (prevents empty stack)
- [ ] The frame title comes from `ViewState.FrameTitle` (`Controller.Snapshot()`)
- [ ] Clipboard content and label come from `Controller.CopyContent()`

---

## Message Contracts

- [ ] Messages are data-only structs — no behavior beyond the marker and generation-stamp methods
- [ ] Messages defined in `core/runtime/messages/` (`cmd.go` + `event.go`) as suffixless types (`Navigate`, `PopView`, `ResourcesLoaded`, …) with zero upward imports
- [ ] `messages.Navigate` carries a `ViewTarget` enum (`Target`) + optional resource/type data
- [ ] `messages.PopView` is an empty struct — the root model handles stack manipulation
- [ ] `messages.ClearFlash` carries a generation (`Gen`) to prevent stale clears
- [ ] `messages.ClientsReady.Clients` is `any` to avoid importing `core/aws` from messages

---

## Key Bindings

- [ ] All bindings defined in `internal/tui/keys/keys.go` — no inline `key.NewBinding`
- [ ] `key.NewBinding(key.WithKeys(...), key.WithHelp(...))` pattern used consistently
- [ ] `key.Matches(msg, binding)` used for dispatch — never raw string comparison
- [ ] Single `keys.Map` struct passed to all views via constructor

---

## AWS Resource Types

- [ ] Each resource type has a `ResourceTypeDef` (defined in `core/catalog/types.go`; `core/resource/types.go` re-exports it as an alias); child types are declared in the per-category child-type slices and installed by `catalog.SetChildTypes`
- [ ] Production wiring is declarative: a catalog literal in `core/aws/catalog_*.go`, installed via `aws.Install` — no `init()` registration; tests swap fetchers via the `Set*ForTest`/`Cleanup*ForTest` seams in `core/resource/accessors.go`
- [ ] Fetcher signature is `domain.PaginatedFetcher`: `func(ctx context.Context, clients any, continuationToken string) (FetchResult, error)`
- [ ] A catalog literal wraps a typed fetcher with `fetcherWithClients` (`core/aws/client.go`), which type-asserts `clients` to `*awsclient.ServiceClients`
- [ ] Column keys in `ResourceTypeDef` match the field keys populated by the fetcher
- [ ] List columns come from the catalog literal's `Columns`; default detail fields live in `core/config/defaults_<category>.go` for every resource type
- [ ] Per-type view files are optional overrides — defaults always work standalone
- [ ] `refgen` tool can regenerate `views_reference.yaml` from SDK struct reflection

---

## Resource Model

- [ ] `resource.Resource` (`domain.Resource`, `core/domain/resource.go`) has `ID`, `Name`, `Type`, `Fields map[string]string`, `RawStruct any`, `Findings []Finding`, `AttentionDetails`, `Parent` — no `Status` field; health is the `Findings` list
- [ ] `Fields` is the primary data source for list columns — populated by fetchers
- [ ] `RawStruct` holds the original AWS SDK struct for detail/YAML views
- [ ] `fieldpath` extracts nested fields from `RawStruct` via reflection paths
- [ ] `FindResourceType()` matches by `ShortName` or any alias (case-insensitive)

---

## Reflection (fieldpath)

- [ ] `fieldpath` package is FROZEN — never modify
- [ ] Handles nil pointers, slices, maps, and nested structs gracefully
- [ ] Returns empty string for missing/nil fields — never panics
- [ ] All reflection paths validated against actual SDK structs (via `refgen`)

---

## Config / YAML

- [ ] Per-resource YAML files use ordered YAML maps for column definitions (parsed via `yaml.Node`)
- [ ] Config lookup chain: `$A9S_CONFIG_FOLDER/views/*.yaml` (or `~/.a9s/views/*.yaml`) -> `.a9s/views/*.yaml` (per-resource overlays)
- [ ] `GetViewDef()` merges user config with defaults — partial overrides supported
- [ ] Missing config file is not an error — defaults are always sufficient

---

## Rendering

- [ ] `lipgloss.Width(s)` for ANSI-aware string width — NEVER `len(s)` or `utf8.RuneCountInString(s)`
- [ ] Frame constructed manually (not via `lipgloss.Border()`) per design spec
- [ ] Header and frame composed by root `View()` — views only return inner content
- [ ] Row colour comes from the findings' `domain.Color`, rendered through `styles.ColorStyle(domain.Color)`
- [ ] Truncation uses ANSI-aware functions, never naive string slicing

---

## Concurrency

- [ ] All AWS API calls run in `tea.Cmd` closures (goroutines managed by Bubble Tea)
- [ ] No manual goroutines in `internal/tui/` (the arch review fails on `go func`); bounded fan-out inside one task lives in `core/` (`core/runtime/executor.go`, `core/aws/parallel.go`)
- [ ] `tea.Cmd` closures use the app-lifetime contexts the root model holds (`appCtx`, `pairCtx`), never a context stored on any other struct
- [ ] State shared between `tea.Cmd` closures and the model lives on `session.Session` behind its own locks

---

## Project Structure

- [ ] `/cmd` contains only binary entrypoints with thin `main()`
- [ ] `/cmd/refgen` is a dev-time code generation tool (no AWS credentials needed)
- [ ] `/core` holds the platform-agnostic domain packages; `/internal` holds only the `tui/` adapter
- [ ] `/tests/unit/` holds the black-box unit tests (packages `unit` and `unit_test`); white-box tests live in-package next to the code
- [ ] `/tests/integration/` is behind build tags
- [ ] `/docs/design/` holds the visual design spec (architectural truth)

---

## init() Functions

- [ ] Zero `init()` bodies in `core/aws/` and `core/catalog/` — enforced by `make verify-zero-init`; wiring is migrated catalog literals, not package `init()`
- [ ] `init()` in `core/demo/` is acceptable — demo transport wiring (`transport.go`) and fixture pin registration (`fixtures/*.go`)
- [ ] `init()` in `internal/tui/styles/` is acceptable — initializes computed style values
- [ ] `init()` in `core/web/render.go` is acceptable — parses the embedded templates
- [ ] No other `init()` functions exist outside these three locations
- [ ] Each `init()` contains only simple registrations — no complex logic

---

## Code Style

- [ ] `context.Context` is always a function parameter — never stored in structs (the root `tui.Model`'s `appCtx` / `pairCtx` are the one documented exception)
- [ ] Tests use table-driven `[]struct{ name, input, expected }` pattern
- [ ] No naked returns
- [ ] Every `//nolint` has an explanatory comment

---

## Module / Dependency Management

- [ ] One `go.mod` at the project root
- [ ] stdlib preferred — every external dependency is justified
- [ ] AWS SDK service imports are per-service (not the monolithic SDK)
- [ ] Bubble Tea v2 / Lipgloss v2 / Bubbles v2 are the `charm.land/` imports (not `github.com/charmbracelet/`)

---

## Testing

- [ ] TDD: failing tests written BEFORE implementation code
- [ ] All resource types tested — never just one representative type
- [ ] Subtests use `t.Run(tc.name, ...)` for parallel-safe isolation
- [ ] AWS mocks implement the narrow interfaces from `<service>_interfaces.go`
- [ ] Mocks return canned data — no real AWS calls in unit tests
- [ ] `resource.Set*ForTest()` / `resource.Cleanup*ForTest()` seams (`core/resource/accessors.go`) used for test isolation
- [ ] View tests build the root model with `tui.New` and drive it with messages (`rootApplyMsg`) — no `tea.Program`
- [ ] Integration tests behind `//go:build integration` tag
- [ ] `go test -race ./...` should pass (no data races in unit tests)
- [ ] Version is resolved at build time via `core/buildinfo` + ldflags (`make build`) — never hand-bumped in source

---

## Size Constraints

### File

- [ ] No file exceeds 500 lines — reported as a WARN by `.claude/scripts/arch-review.sh` (it scans `internal/` and `cmd/` only), not a hard gate; views and test files may push this — flag for review
- [ ] Excluded from the 500-line budget (declarative data files, inherently large): demo fixtures (`core/demo/fixtures/*.go`) and catalog literals (`core/aws/catalog_*.go`)
- [ ] Each file has one primary type; file is named after it
- [ ] Test files may be larger than source (table-driven tests with fixtures are verbose)

### Function / Method

- [ ] No function exceeds 50 lines (Update/View handlers may need more — flag for review)
- [ ] No more than 3 levels of nesting — early returns used over else chains
- [ ] No more than 5 parameters — options struct introduced beyond that
- [ ] Cyclomatic complexity kept low — the `rs.kind` switch in `updateActiveRS` is an accepted exception

### Struct

- [ ] No god structs — `Model` (root) is the known exception; its field count is monitored
- [ ] View models hold only their own state — no references to other views; a `rendererState` holds no view model
- [ ] `ServiceClients` grows with resource types but each field is a typed SDK client

### Package

- [ ] No package exports more than ~15 symbols (except `resource` and `messages`)
- [ ] No package contains more than 10 source files (except `aws/` fetchers)

### Interface

- [ ] No interface has more than 5 methods (per-service AWS test-seam interfaces excepted; the arch review reports them as WARN)
- [ ] Base AWS interfaces wrap one SDK operation

### Test

- [ ] No table test has more than 20 cases — split into logical groups otherwise
- [ ] No more than 3 levels of `t.Run` nesting

---

## Linting

- [ ] `.golangci.yml` configured at project root
- [ ] `govet` enabled (`enable-all`, with `fieldalignment` disabled)
- [ ] `errcheck` enabled
- [ ] `staticcheck` enabled (it includes the `gosimple` checks in golangci-lint v2)
- [ ] `unused` enabled
- [ ] `make lint` passes locally before every push — it is part of `make ready-to-push`
- [ ] CI (`.github/workflows/ci.yml`) runs only the `coverage` job on a push to `main` (unit tests with `-race`); lint, build and the other jobs run only on `pull_request`

---

## Meta

- [ ] No pattern requires a comment to explain why it exists — abstraction is self-evident
- [ ] Size limit violations are treated as domain model problems, not limit problems
- [ ] Design spec (`docs/design/design.md`) is the visual truth — code conforms to it, not the other way around
- [ ] `.a9s/views/<type>.yaml` is regenerated from the built-in defaults (`go run ./cmd/viewsgen/`) after any change to them — every resource type has a file
