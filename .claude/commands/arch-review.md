---
description: Run the architecture review script and report each FAIL with file:line
---

Run the architecture checks and save the output:

```bash
bash .claude/scripts/arch-review.sh > /tmp/arch-review.txt 2>&1
```

Read `/tmp/arch-review.txt`. Report each FAIL with file:line, and either fix it or state why it is acceptable. Give no score.

Judgment notes for WARN lines:

- `internal/tui/views/resourcelist.go` is over 500 lines: one view with filtering, sorting and pagination.
- `ResourceListModel.Update()` is over 50 lines: the Bubble Tea type-switch pattern.
- `internal/tui/views` exports more than 15 symbols: each view is an exported type.
- AWS fetcher functions of 60-130 lines are multi-step paginated calls; review each on its merits.

`make lint`, `make test`, `make security` and `make gofix` run in `make ready-to-push`; do not repeat them here.
