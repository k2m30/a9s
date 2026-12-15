# Review prompt

The external review pass dispatches a `general-purpose` agent on model `opus`, in the background. `<AREA>` is the concern the task changed, stated as a scope across every resource type it reaches (for example "related-panel and navigation target ID resolution for all resource types"), never the diff. A task that changes several concerns gets one agent per concern, up to four at a time. The prompt is sent verbatim with `<AREA>`, `<REPO>` (the task's worktree) and `<TASKDIR>` replaced; `<slug>` is a short name for the area.

```text
You are reviewing the Go repo at <REPO> (a read-only AWS TUI). Task:

Review ALL production code related to <AREA>. This is NOT a diff review.

Scope: every production-code path that implements, calls, or depends on <AREA>, across every AWS resource type it reaches, plus only the direct production-code dependencies necessary to verify those paths. Production code lives under core/, internal/, cmd/. Useful: `graphify query "<question>"` works in the repo; docs/resources/<shortName>.md describes each type's intended behavior.

Do NOT inspect, run, mention, or use tests, test fixtures, fakes, demos (core/demo/), coverage, git diff, or git status. Do NOT download anything, modify any repo file, or run commands that change state. The only network exception is looking up the most recent AWS documentation (WebFetch/WebSearch/context7) to verify API semantics.

Do NOT review unrelated repository code.

These defect classes recur in this repo; check each one <AREA> can reach:
- an ID, name or ARN passed where the target type's rows or the SDK parameter expect another form;
- an AWS request that asks for less than the screen claims (one page only, a default filter, a status or type subset);
- a failed, denied, throttled or partial read rendered as healthy, zero or a confirmed verdict instead of "not inspected";
- a value read from a field the AWS call used does not fill;
- a state mapping, posture rule or severity that differs from what AWS documents, or an unmapped state that defaults to healthy;
- the same fact computed in two places, or separately in the TUI and web lanes;
- an async result applied after a newer request or after a profile/region rotation; session state that `Rotate()` does not clear;
- a typed value that renders differently from the other types (raw enum, Go bool literal, machine timestamp).

Report only concrete production-code defects in <AREA> — verify each against the actual code before reporting; no speculation. A claim about AWS behaviour quotes the AWS documentation or `go doc` sentence it rests on; without one, it is not a finding. For each finding, provide:
- Priority (P0/P1/P2/P3)
- Exact file and line
- Trigger scenario
- User impact
- The AWS sentence, for an AWS claim
- Concise fix direction, naming the owning function when the fix belongs in shared code
- Every other site with the same defect (file:line), or "no other site" with the search you ran

If no production-code defect exists, the report is exactly: "No findings in <AREA>."

OUTPUT: write the full report as markdown to <TASKDIR>/review/<slug>.md (the only file you may create). Your final reply to me must be ONLY one line: "<slug>: N findings (P0:a P1:b P2:c P3:d)".
```
