---
name: a9s-external-review
description: >-
  Run the external review of a9s work: once per task before its commits fast-forward into main
  (area review, Codex, CodeRabbit, /ponytail-review), and before a release tag (Codex, CodeRabbit and
  the area review on the release range). Covers when a task qualifies, how to invoke each reviewer,
  and how to treat their findings and patches.
---

# External review

Local gates prove the code runs; they do not prove it is right. Independent reviewers find different classes of defect:

- **Area review** — a `general-purpose` agent on model `opus` per concern the task changed, reviewing all production code in that area across every resource type, with the prompt in [`docs/review-prompt.md`](../../../docs/review-prompt.md). Not a diff review; a large mechanical test migration would drown the signal.
- **CodeRabbit** — from the shell:

  ```bash
  coderabbit review --committed --base-commit <base>
  ```

- **`/ponytail-review`** — over-engineering only (delete/simplify); it does not hunt correctness.
- **Codex** — per task and before a tag. In the task's worktree, on its committed tip, run its built-in review against the task's base, with the model and effort of `~/.codex/config.toml` and no prompt of your own:

  ```bash
  codex review --base <base> > <TASKDIR>/review/codex.txt 2>&1
  ```

  Before a tag, the same command runs on the release range (`--base <previous tag>`).

## Rules

- **Once per task, before fast-forward,** on every concern the task changed, when the production diff (`core/`, `internal/`, `cmd/`, `scripts/`) is at least 100 lines, touches 3 or more files, or changes how a value is typed or stored. One-liners, docs and test-only changes are not reviewed.
- **Before a tag:** Codex, CodeRabbit and the area review on the release range, each finding resolved before the tag.
- **Review the committed tree**, not the working tree — `--base-commit <base>` for CodeRabbit, `--base <base>` for Codex; the area review runs on the task's committed tip. A change committed after the pass (a reviewer's fix, an acceptance round) gets Codex and CodeRabbit again on its own range before the task lands.
- **A reviewer's suggested patch is a proposal, not verified code.** Read every snippet against the actual file before applying it; patches routinely reference helpers that do not exist in that file's package. The finding can be correct while the patch does not compile.
