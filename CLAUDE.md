# a9s Development Guidelines

Process: `docs/development-process.md` (stages, gates). Team loop: `.claude/skills/a9s-team-loop/SKILL.md`. Read the section you need.

## Gates

- While working: only the tests of the resource type or the part you changed, by name. The whole suite is not run per change, per commit or per agent round.
- Before a push: `make ready-to-push` green, once for everything that is pushed together, read from its captured output.
- Before a tag: `make ready-to-release PROFILE=<readonly-profile> REGION=<region>` on top of a green `make ready-to-push`, plus the tag reviews below. The steps are in the `a9s-release` skill.
- Docs-only change (`*.md`, `docs/`, `website/`, `specs/`, `.claude/`): `make mdlint` only.
- Read a gate's result from its captured output and exit code (`make X > gate.txt 2>&1; echo EXIT=$? >> gate.txt`, with the file under the task folder). Read the whole log for a failure; do not truncate it.

## Bug protocol

Applies to every defect: one you found, one a review reported, one a test caught.

1. Before the red test or the fix, check whether the defect is structural: two places compute the same fact, an invariant nothing enforces, or the same mistake is possible at sites not yet visited. If so, the fix names one owner of the fact, routes every consumer through it, and adds a guard test that walks the catalog or tree and fails on the next instance. Design the shared mechanism from the inventory of all its consumers, not from a sample.
2. Decide architectural changes yourself; report what you chose and why.
3. When a structural fix will rewrite the lines a smaller fix touches, do the structural one first or fold both into one change.
4. Each review finding ends as one of: fixed (in this task, when it is in the concern the task changed), a backlog row (outside that concern), or disproved with `file:line` evidence. A finding becomes a fix or a row only with a witness: an operator-observable failure, or a documented AWS or contract sentence it violates. Without one it is disproved, not filed.
5. Before closing a fix, grep the same call shape in sibling types and in the other lane (TUI vs web) and fix or list each site in the commit message.
6. A test asserts what AWS or the documented contract makes true, never the current output. Its comment states that fact; history goes in the commit message.
7. Report only numbers and results you produced in this session; mark anything relayed from an agent or a prior report as unverified.

## External review

- A task whose production diff is at least 100 lines or touches 3 or more files gets the external pass (area review, Codex, CodeRabbit, `/ponytail-review`) before it lands on `main`. How: the `a9s-external-review` skill.
- A tag needs, on the tagged range: Codex, CodeRabbit and the area review resolved, and the live read-only walk (`TestFullRelatedViewValidation` over every `*readonly` profile) green.

## Architecture

- Design reference: `docs/architecture.md`; search it for the section you need.
- The related-panel contract is `docs/related-resources.md`. A pivot added or removed on a catalog literal cites the AWS API field or the operator workflow in the same commit.
- Read-only: no mutating AWS call (`make verify-readonly`).
- One owner per fact: keys `internal/tui/keys/keys.go`, resource types `core/catalog/` and `core/aws/catalog_*.go`, styles `internal/tui/styles/`. A fix that would compute an owned fact again routes through the owner.
- A failed, denied or throttled AWS read reaches the operator as an error with the partial results kept; it is never skipped with `continue`, `return nil` or `_ = err`.

## Skills, commands and agents

- Loop: `a9s-team-loop` (protocol every role follows), `a9s-orchestrate` (orchestrator and landing checklists), `a9s-external-review`, `a9s-release`.
- Resource work: `a9s-resource-spec`, `a9s-implement-resource`, `a9s-create-demo-fixture`.
- Verification: `a9s-smoke` (tmux demo smoke), `a9s-traverse` (live walk on a read-only profile), `/arch-review`.
- Other: `a9s-bt-v2` (Bubble Tea v2 patterns), `a9s-demo-gif`, `a9s-linkedin-post`.
- Agents: `a9s-qa`, `a9s-dev`, `a9s-acceptance`, `a9s-facilitator` (the loop roles); `a9s-devops` (AWS practitioner advice); `a9s-consistency-checker` (code and docs drift, before a tag).

Behaviour changes run as the team loop: `a9s-qa` writes red tests from the spec, blind to the code; `a9s-dev` makes them pass and runs the tests its change can break; `a9s-acceptance` checks the finished tree. Dev does not edit the tests QA wrote for the task. One agent works in a worktree at a time. One-liners, comments and docs are done directly in the main session. Use `Explore` for a read-only survey that would pull dozens of files into this session.

## Working rules

- Run `make build` before you hand `./a9s` to anyone; the smoke scripts build it themselves.
- Decide from the code, the spec and the owner's stated preferences, act, and report the decision. Ask only before an irreversible action outside the repo, or when two readings lead to materially different work, because the owner reads questions about work you can decide as stalling.
- A change to shared behaviour is tested across every catalog type (a table test over `catalog.All()` and `catalog.AllChildren()`), not on a sample.
- No real environment identifiers in tracked files: use `123456789012` and `example-readonly`. `scripts/check-no-real-data.sh` blocks them in the pre-commit and pre-push hooks (`make install-hooks` once per clone); add a new real term to the local, untracked `.githooks/sensitive_patterns.txt`.
