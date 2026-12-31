---
name: a9s-orchestrate
description: Checklist for the main session that runs the a9s team loop - writing the spec, dispatching qa/dev/acceptance/facilitator, ruling, the external pass, and landing a task on main. Not for the role agents; they follow a9s-team-loop.
---

# Orchestrating the team loop

The roles' protocol is in `a9s-team-loop`. This file is the orchestrator's part.

## Decide each run from the situation

The items below are recorded cases, not a procedure to execute in order. Before anything that costs minutes or tokens (a gate, a full suite, a review, an acceptance pass, an agent dispatch, a rerun), answer these from the current state of the work and act on the answers:

1. What is in flight now, and what will it change? A result that the next commit, a sibling branch or a pending ruling will invalidate is not worth producing yet.
2. What does this run prove that is not already proven? A dev that ran the checks on its tree, a diff that touches no code, a claim tests already pin: each removes a reason to run.
3. Can it be done once for several things? Runs that cover the same ground (landings, reviews of overlapping ranges, acceptance of related tasks) are merged into one.
4. What is the cheapest run that gives the same answer? The task's tests in place of the suite, one step of the gate in place of the gate, reading the code in place of an agent.
5. What happens meanwhile? If the answer is "I wait", something is planned wrong: start what does not depend on the result, or do not start the run.

A rule in this file that the situation makes wasteful is not followed blindly; the reason it was written is what binds. When a run turns out to have been unnecessary, the lesson recorded is which of the five questions was skipped, not one more case.

## Fast path

The orchestrator dispatches, integrates, and writes nothing else — with one fast path. A change with no behaviour (a comment, a doc cell or sentence, a changelog line) or a one-line code change whose correctness is evident from reading and already covered by a gate is done by the orchestrator directly on `main`, gated by what covers it (`make mdlint`; the tests of what changed), and committed with a clear message. Anything that adds a symbol, changes a rendered value, moves a fixture count or golden, or needs a witness goes through the loop. When in doubt, the loop.

## Spec

- **A spec states** the problem in one sentence, numbered criteria each with its demo row or test name, the exact symbols (signatures, codes, phrases, severities), and what is out of scope.
- **A spec is at most eight rows at dispatch**, each a backlog row with a witness, and the header names the count. A row that states AWS behaviour (which call fills a field, pagination, defaults, a state's meaning, a posture rule) quotes the AWS documentation or `go doc` sentence it rests on, or names the AWS CLI call that shows the value; QA checks that sentence before writing the test. More than eight, or an estimate above size `L` in `docs/development-process.md`, splits into two tasks before QA starts.
- **Rule in the spec, not by message.** A deviation dev names is ruled by the orchestrator as a bullet under the spec table before the next dispatch, with the file and the behaviour; only `OFF`, `BLOCKED`, `LOOP` and the round-3 threshold go to the facilitator. A ruling given only by message is not a ruling. The orchestrator never adds a row after dispatch: a found item without a witness stays a `deferred:` line in the log, and one with a witness is a backlog row for a later task.
- **A ruling is checked against the tests before it is sent.** For every ruling that changes what an operator sees, grep the tests for the behaviour it removes (`grep -rln "<phrase or code>" tests/ cmd/`) and read what they say: a test named for the opposite decision ("in progress is not an issue") is a decision already made, and the ruling needs evidence that it was wrong, not a reviewer's preference. A ruling that removes a demo witness names the replacement witness.

## Dispatch

- **One task per stage, several issues per task, grouped by area.** The stages overlap as a pipeline: while task N is in dev or review, the orchestrator writes the spec of task N+1 and QA writes its tests in a worktree of its own; the dev of N+1 starts when N has landed, or on N's tip when N is past its review fixes, and is rebased by the orchestrator at landing. One dev per task, a facilitator on `OFF`/`BLOCKED`/`LOOP` and at round 3.
- **Roles run as background subagents (Agent tool), not as Agent Teams teammates.** A subagent reports once, when it finishes, and the harness wakes the orchestrator with that report; a teammate sends an idle notification every time it stops, and each one re-reads the orchestrator's whole context. No watcher is needed for a subagent or a background gate. When a finished agent's round is not in the log, look at the worktree (`git status`, `git log`) and finish the round's mechanical tail yourself or resume the agent with `SendMessage`.
- **One orchestrator session per batch.** When the batch has landed, the orchestrator writes the next batch's backlog rows and ends; the next batch starts in a fresh session. Every orchestrator call re-reads the session's whole context, so a session that outlives its batch pays for every earlier batch on every call.
- **A turn does not end idle.** Before a turn ends, something on the task list is running. A report names what is running now. The landing turn dispatches the next task.
- **A dispatch brief does not tighten the protocol.** It names the paths, the branch state, the round's scope and the rulings; the roles' rules are in `a9s-team-loop` and in the agent definitions. A brief that restates them drifts from them.
- **No two live tasks touch the same file.** Before dispatching a second task, run `scripts/task-file-overlap.sh task/<a> task/<b>`; on FAIL the second task waits or is cut from the first's tip. A task that finds it needs a file another live task holds logs `BLOCKED`.
- **Worktrees are cut from committed HEAD.** Never with uncommitted work applied; a worktree that carries someone's WIP leaks it into commits. Every new worktree gets the local, git-ignored `.githooks/sensitive_patterns.txt` copied from the primary checkout before its first commit (the commit hook refuses without it), and a landing worktree also gets `npm --prefix tests/e2e ci` (`make ready-to-push` runs the e2e suite). `/private/tmp` is cleaned by the OS after about three days: a task that outlives that loses its worktree and its `TASKDIR` (the branch survives).
- **Dispatch the next role only after the previous role's completion notification and its log entry.** Name the branch tip in the dispatch, and write `$WORKTREE/.claude/task-context.md` (`WORKTREE=`, `TASKDIR=`, `ROLE=`).
- **After a usage-limit reset, resume by name.** The agent keeps its transcript; `git status` in its worktree and the log say where it stopped. Never re-dispatch a fresh agent into a tree with half a round in it.
- **A round runs only what its diff can break.** The task's tests, the tests of the types and functions it changed, and `golangci-lint run` on the changed packages; plus `make mdlint` when a `.md` moved and `make check-catalogen` when a doc or catalog literal moved. `make test`, `make lint`, `make test-race`, `make integration`, `make snapshot` and the smokes are not run in a round. They run once, in `make ready-to-push` on the landing tree, for everything that lands together; `make test-race` beside it only for a new goroutine, shared cache or fake read in parallel. Acceptance proves a rendered claim with the scoped test and a demo capture of that row. A dispatch never lists the long gates.

## Review and acceptance

- **The external pass** (`a9s-external-review`) runs once per task that meets its threshold, after dev's first `DONE`. Each finding is fixed in this task when in the concern the task changed, a backlog row with its witness when outside it, or disproved with `file:line`. In-concern findings go to dev in one message. A mechanism added after the pass gets CodeRabbit on its own diff.
- **Acceptance once per task**, after the last dev `DONE`, on a clean detached checkout of dev's commit, with the spec and its rulings as criteria, in parallel with the landing gate; nothing runs acceptance again after the fast-forward. Every criterion that is read on screen names the demo row that shows it, and the orchestrator confirms that row exists in `core/demo/fixtures/` before the dispatch (`grep -n "<id>" core/demo/fixtures/<service>.go`); a criterion the demo cannot show is written as "by test `<TestName>`". A criterion nobody checked against the demo is the orchestrator's defect. After a reject, the orchestrator re-checks the rejected criteria on the rendered pins dev added; a second acceptance agent runs only when the fix changed behaviour outside those criteria. A wording note from acceptance is fixed by the orchestrator on the task branch.

## Landing

Tasks in flight together land together: merge every finished branch into one landing tree and run `make ready-to-push` once. A follow-up fix reruns only its task tests.

1. The accepted commit is the branch tip (`git log <accepted>..<branch>` is empty); triage anything above it first.
2. No agent of the task is still running (its completion notification has arrived).
3. Cherry-pick the branch onto a landing branch cut from `main` in a clean worktree; resolve conflicts there.
4. On the landing tree run `make ready-to-push` and read its exit code. CI runs the race detector on push; run `make test-race` locally only when the change adds a goroutine, a shared cache or a fake read in parallel. After a failure, rerun the failed step and the steps after it.
5. Fast-forward `main`. Uncommitted work in the primary checkout is committed first.
6. Delete the task branch, worktree and task binaries.
