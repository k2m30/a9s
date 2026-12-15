---
paths:
  - "core/**/*.go"
  - "internal/**/*.go"
  - "cmd/**/*.go"
  - "tests/**/*.go"
---

# Project layout

Where each package sits and what it is allowed to know. Loaded when Go source is in play. `tests/unit/` holds about 1,400 files and `core/aws/` about 450: find files by name with grep or a narrow glob, do not list the directories.

```text
cmd/
  a9s/           # main binary (TUI, --demo, --web)
  readmegen/     # README.md generator from docs/README.tmpl.md + docs/shared/
  refgen/        # views_reference.yaml generator
  viewsgen/      # .a9s/views/*.yaml generator from core/config defaults
  preview/       # static TUI design mockups (no AWS)
  catalogen/     # catalog codegen
  democount/     # fixture-store counts the demo smokes expect
  readonlycheck/ # AST read-only gate (make verify-readonly)
  snapshot/      # web-e2e snapshot collector
  checklist/     # web-e2e checklist oracle
core/            # platform-agnostic core — importable by external modules; dual-licensed (GPL-3.0-or-later OR commercial)
  app/           # headless controller — shared list/detail/menu/cost state+render for tui/ and web/
  aws/           # AWS service clients, fetchers, related checkers, enrichers, catalog_<category>.go type defs
  buildinfo/     # version resolution from ldflags / go install
  cache/         # per-type on-disk availability cache (TypeFile schema v4, no TTL)
  catalog/       # canonical resource catalog (ResourceTypeDef, installed via aws.Install)
  config/        # YAML config loading, per-category view defaults (defaults_<category>.go)
  consolelink/   # console deep-link URLs for the o / O keys
  costs/         # Cost Explorer domain state machine
  demo/          # synthetic data for demo mode (fixtures/ + fakes/)
  domain/        # leaf types: Resource, Finding, AttentionDetail, Severity, Color
  fieldpath/     # struct field extraction via reflection
  iampolicy/     # IAM/resource policy parsing and evaluation; single owner of policy posture
  jsonyaml/      # renderer-free JSON→YAML helpers
  logging/       # opt-in JSON debug log
  resource/      # backward-compat alias layer over domain/ + catalog/
  runtime/       # platform-agnostic app core (Core) + messages/ Cmd/Event taxonomy
  secretscan/    # plaintext-credential detection, single owner
  semantics/     # projection, ctevent, selector helpers
  session/       # session.Session — session-scoped state, RowStore, Rotate()
  trace/         # opt-in detail-operation event stream
  web/           # web mode HTTP server
internal/
  tui/           # Bubble Tea adapter shell — GPL-3.0-or-later only
    keys/        # key bindings (including child-view triggers: e, L, r, s)
    layout/      # frame rendering
    styles/      # Tokyo Night Dark palette + themes/*.yaml
    views/       # view models (menu, list, detail, yaml, help, etc.)
tests/
  unit/          # unit tests
  integration/   # integration tests
docs/
  design/        # visual design spec (incl. child-views/, one spec per child view)
  qa/            # QA user stories
specs/           # feature specifications
```
