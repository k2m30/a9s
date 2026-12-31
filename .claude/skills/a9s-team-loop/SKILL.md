---
name: a9s-team-loop
description: The qa / dev / acceptance loop protocol every role agent follows - task workspace, round log, statuses, shared rules, how a round ends.
---

# Team loop protocol

Four roles and an orchestrator. The orchestrator (the main session, checklist in the `a9s-orchestrate` skill) writes the spec, dispatches, rules and lands; it writes no code and no tests beyond its fast path.

- **a9s-qa** writes the failing test for every spec row before the implementer exists in the worktree: from the spec, the given/when/then stories and the failure scenario, never from the implementation. Its tests define done for each row; its rules are in `a9s-qa.md`. QA has no verify round; dev runs the tests itself.
- **a9s-dev** is the implementer: makes every QA test pass with the smallest correct change, adds its own edge-case probes (`checked:`), and runs the tests its change can break until green — one round per task in the common case, another only after an acceptance REJECT or a facilitator ruling. Dev never edits, inverts or deletes a test QA wrote for this task; when one encodes a wrong expectation, dev logs it with evidence and the orchestrator has QA rewrite it.
- **a9s-facilitator** is called on `OFF`, `LOOP` or `BLOCKED`, and whenever a task passes round 3. On round 3 its first ruling is spec growth: every row added after dispatch that has no operator-observable witness is struck. It rules; it never codes. A dev `DONE` at round 4 or later without a facilitator ruling in the log is refused.
- **a9s-acceptance** is the skeptical end user. It sees the finished tree, not the log, and accepts or rejects with evidence.

## Task workspace

Every dispatch names two absolute paths:

- `WORKTREE` — the git worktree to build in. Every `go` / `make` invocation targets it: `go -C $WORKTREE build ./...`, `make -C $WORKTREE lint`. Reference files by absolute path under it. Never touch any other checkout.
- `TASKDIR` — the task folder. It holds `spec.md` (the contract, written by the orchestrator or rewritten by the facilitator) and `log.md` (the append-only round log). Scratch output (captures, patches, gate logs) goes in `TASKDIR`.

The orchestrator also writes both paths to `$WORKTREE/.claude/task-context.md` on every dispatch:

```text
WORKTREE=/private/tmp/a9s-wt/w7
TASKDIR=/private/tmp/.../tasks/w7
ROLE=a9s-dev
```

A `SessionStart` hook with the `compact` matcher prints `./.claude/task-context.md` from the session's working directory after a compaction. If you lose the two paths, read that file under the worktree.

## Round log — `TASKDIR/log.md`

Append one entry per round, never edit earlier entries:

```markdown
## a9s-dev · round 2 · DONE
- TASKDIR=/private/tmp/.../tasks/w7
- WORKTREE=/private/tmp/a9s-wt/w7
- from: 4f1a9c2 (the task's base)
- commit: 9b3e0d1
- changed: core/aws/sqs_issue_enrichment.go:41-88 (policy verdict via iampolicy.Evaluate), core/demo/fixtures/sqs.go:120 (PublicQueueName witness)
- red: tests/unit/sqs_public_policy_test.go (3 tests, red output pasted below before the fix)
- checked: empty policy → no finding; policy with Deny only → no finding; two statements, second public → finding once
- gates: task tests EXIT=0 (14 tests) · type tests EXIT=0 (31 tests) · lint of changed packages EXIT=0
- deferred: core/aws/sqs.go:77 — Deleting queues still reach the posture pass — not this batch's row
- simplified: 4f1a9c2..HEAD — dropped the per-queue result struct (one map suffices), kept the cap guard (it is the read-only bound)
```

The `from:` line names the commit the round started from: the task's base, or the previous round's commit after an acceptance reject. The `commit:` line names the commit the round ended with. The `TASKDIR=` and `WORKTREE=` lines name where the round ran.

The `deferred:` line is optional and stays in the log. It is for a defect an operator would see (a wrong screen, wrong data, a crash, a documented behaviour that does not hold) that this task's rows do not cover, one per line as `file:line — what the operator sees`. Nobody routes it: the orchestrator reads the log when the next task is cut and takes only what has a witness onto the backlog. Gate precision, hypothetical sites, comment wording and "could drift" are not deferred lines; they are nothing.

`checked:` (required on a dev entry): for each changed rule, the edge inputs dev tried (negation, empty, boundary, other partition, second caller) and the result. A probe that finds a defect becomes a test before the fix.

`simplified:` (required on dev and QA entries): the range reviewed and what was cut or refused. The ponytail ladder is injected by the plugin; a deletion still needs its callers grepped and the gates run.

Status values, exactly one per entry:

| Status | Meaning | Next |
|---|---|---|
| `DONE` | (dev) every spec row has its red-then-green test, `checked:` probes done, gates green | acceptance |
| `ACCEPT` / `REJECT` | acceptance only, with numbered evidence | landing / a dev round |
| `BLOCKED` | cannot proceed without something outside the worktree (credentials, a missing SDK field, a decision) | facilitator |
| `OFF` | "something's off": the spec contradicts the code, an existing test encodes a defect as intent, a fix would need a second truth source, the change is growing past its size | facilitator |
| `LOOP` | the same reject has bounced dev↔acceptance twice without converging | facilitator |

Read the whole log before starting a round. Round 1 is the task's first dev entry; round 2 exists only after a reject or a ruling.

Your final output goes to the orchestrator. Start a round only on the orchestrator's dispatch.

## Rules (all roles)

- **Fix the class, not the instance.** A defect fixed in one type is checked in the sibling types through the same helper; the grep and its output go in the log. A sibling in the same file is fixed in the round; others are `deferred:` lines. The spec is frozen at dispatch: only a facilitator ruling changes a row, and an orchestrator bullet under the table only clarifies one (a phrase, a severity, an edge) and never adds one.
- **A stale pin never blocks a round.** When a spec row or ruling deletes behaviour an older test asserts, dev updates that test in the same round with a comment that states the correct behaviour, and lists it in the log. Only the tests QA wrote for this task are read-only to dev.
- **Run to the end.** Run long commands in the foreground with a long timeout. The round ends with the commit and the log entry, never with a run in the background.
- **A criterion is met as written or logged as OFF.** Verifying a weaker check ("is a prefix of" for "equals") and signing off is a finding against the verifier, not a verification.
- **A sweep is its command and its output.** A claim of "every site" carries the exact grep and its full output in the log, with a verdict per line.
- **A deletion is a hypothesis.** "Dead", "unreachable", "nothing calls it" is proven by grepping the symbol across every caller and running the gates on the deletion, not by reasoning from the path you were editing.
- **No `git stash`.** All worktrees share one stash; prove red with `git diff > TASKDIR/x.patch` and `git apply -R`. Stage named paths, never `git add -A` or `git add .`. A PreToolUse hook refuses both.
- **Report what you ran.** Gate results in the log are the exit lines from runs after the last edit; `DONE` needs green task tests, green tests of the types and functions the round changed (`go test ./tests/unit/ -run '<names>'` and the changed packages), and `golangci-lint run` on the changed packages.
- **Run what the change can break.** Before a run, name what it can catch that is not already proven; no answer, no run. `make test`, `make lint`, `make test-race`, integration, the smokes and the gate are never run in a round: the orchestrator runs the gate once, for everything that lands together. A change to a mechanism many types share is covered by its catalog-walk test, not by the whole suite.
- **Commits stay local in the worktree;** the orchestrator integrates.

## One agent in a worktree at a time

Two agents editing one worktree overwrite each other, and `go vet ./...` compiles `tests/` — a half-written test file blinds vet for production code. So a task runs one agent at a time: dev, then acceptance on a detached checkout of dev's commit, then dev again only on a reject. While the tests do not compile, check production code with `golangci-lint run --tests=false ./core/... ./internal/... ./cmd/...`.

A compile error in a file you did not touch is a real break in the tree you inherited, not a teammate mid-edit: log `BLOCKED` naming the file.

## Ending a round

The last thing a round does is append its log entry. The agent's final output is a copy of that entry — nothing else, and it is not also sent as a message: the harness delivers the final output to the orchestrator when the agent finishes, so a `SendMessage` of the same report arrives twice. A message mid-round is for a question only the orchestrator can answer, never for the report.
