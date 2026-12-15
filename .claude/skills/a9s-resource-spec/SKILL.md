---
name: a9s-resource-spec
description: Write the spec `docs/resources/<shortName>.md` for one a9s resource type from the golden docs and the AWS API reference, without reading a9s code. Use when the user asks to spec, document or describe a resource type.
argument-hint: <shortName>
allowed-tools:
  - Read
  - Glob
  - Grep
  - Write
  - Edit
  - Bash(go doc *)
  - Bash(mkdir -p *)
  - WebFetch(domain:docs.aws.amazon.com)
  - Agent(a9s-devops)
---

# a9s Resource Spec Generator

Generate `docs/resources/<shortName>.md` — the **golden UX/UI document for one a9s resource type**, written from the operator's perspective. It describes *how the resource should appear and behave to a human using a9s*: what the row looks like in the list, what color it is, what the Status column says, what the detail view reveals, what related resources are one key press away. Not how the code is organized — how the UX is.

## What this doc is for

The spec is the contract for behaviour. Every AWS fact in it carries its AWS reference sentence; when the code and the spec disagree on AWS behaviour, the AWS reference decides.

Concretely, each generated doc drives three downstream activities:

1. **UX/UI review** — a reader (operator, designer, reviewer) can read it and immediately agree or disagree that this is how the resource should look and feel. Disagreement is a design conversation, not an engineering bug.
2. **Implementation verification** — tests, consistency checkers, and code reviews compare production behavior to this doc.
3. **Fixture and test generation** — the exact Status column strings and detail sentences in the doc become the assertions tests run.

## Sources

- **Behaviour:** `docs/attention-signals.md` (the signals per type, and § Visualization Surfaces, which defines S1–S5 and the wave-to-surface mapping) and `docs/related-resources.md` (the "Per-type contract" of related targets and the AWS API reference URL per type). `docs/architecture.md` is cited once, for the read-only invariant in §5 Out of Scope.
- **AWS:** `go doc` on the AWS Go SDK v2 types and the AWS API reference on `docs.aws.amazon.com`.

## Why implementation-blind

The skill never reads a9s source. If it did, the code would silently become the spec and drift would stop being detectable — the whole point is catching drift between should-be (this doc) and is (the code). Do not read a9s code or tests (`core/`, `internal/`, `cmd/`, `tests/`, `.a9s/`).

## Handling gaps

- **Does AWS expose it?** Answer this yourself from `go doc` and the API reference, and quote the sentence. This is an AWS fact, not an opinion.
- **Is it worth it for an operator?** Ask `a9s-devops` only when this is the open question. Batch the gaps of one type into one request (for example "how are `alarm`, `asg`, `backup`, `logs`, `ng`, `tg` discovered as related targets for ec2, and which are worth showing?").
- **Severity and the Status field.** Decide them yourself by the rules in `docs/attention-signals.md`. Do not ask the user; the owner reviews the decisions afterwards (see the summary line).
- A gap AWS does not expose goes to §5 Out of Scope with its sentence. A gap that is not worth it goes to §5 with the `a9s-devops` reason.

### Decision record

Every decision and every devops consultation goes into §6 Citations on its own bullet, with this format:

- `<claim>` — `decision (<date>): <choice>, <reason>.`
- `<claim>` — `a9s-devops agent (<date>): worth=yes|no. <rationale>.`

Remember decisions within a session so the skill doesn't re-decide them.

## Operator perspective — keep asking

Every sentence you write should answer one of these, in order:

- What does the operator **see** on the list row for this resource? (color, identity, status text)
- When they see something concerning, what does it **mean** — in their words, not AWS jargon?
- What's their **next step** — stay on the list, or press detail for the full story?
- Which **other resources** do they care about from here, and what does each pivot tell them?

If a sentence in the generated spec doesn't serve one of those questions, cut it.

## Inputs

- `<shortName>` — the a9s resource short name, e.g. `ec2`, `dbi`, `lambda`, `s3`, `ng`, `sg`, `elb`.

## AWS facts

Field names come from `go doc`. Request defaults, pagination, limits and semantics come from the SDK doc comments on the request types when they state them, otherwise from the AWS API reference; quote the sentence. Run `go doc` from the repository root, so module resolution works:

```bash
go doc github.com/aws/aws-sdk-go-v2/service/<svc>/types.<Shape>
go doc github.com/aws/aws-sdk-go-v2/service/ec2/types.Instance
go doc github.com/aws/aws-sdk-go-v2/service/acm.ListCertificatesInput
```

Use `go doc` to:

- Confirm an AWS field name is spelled correctly and exists on the response shape.
- Find the field that carries a human cause for the S4 Status text — e.g. for a stopped EC2 instance the cause lives in `StateReason.Message` and `StateTransitionReason`; for a failed NAT gateway it is `FailureMessage`; for a certificate expiry the value is `NotAfter`.
- Decide whether a signal is list-response only (Wave 1) or needs a Describe call (Wave 2): compare the `List*` output type against the `Describe*` output type.

The response structs do not say which fields a call fills, which filter it applies by default, or how it pages. For each list and Wave 2 call, record in §1/§3, with the AWS sentence:

- the pagination token and the page limit;
- the default filters or subsets the call applies when the request leaves them empty (for example, for `ListCertificates`, `acm/types.Filters § KeyTypes` says "Default filtering returns only RSA_1024 and RSA_2048 certificates that have at least one domain");
- per-request limits on filter values or names;
- the fields the list call leaves empty (these become the catalog entry's `ListOmits`);
- the full status enum;
- the error codes for a refused call and for a not-found resource.

Citation format follows the source you used:

- SDK: `AWS SDK Go v2 — <package>/types.<Shape> § <Field>`
- API reference: `AWS API Reference: <API page name> § <field> (<URL>)` — "<quoted sentence>"

When the SDK and the golden doc contradict each other on a field name, prefer the SDK — it is what the code actually sees on the wire.

## Procedure

1. **Validate the shortName.** Confirm the shortName appears in both:
   - the "Per-type contract" table in `docs/related-resources.md`, and
   - one of the signal tables in `docs/attention-signals.md`.

   If either is missing, stop and report exactly which doc lacks the row. Do not proceed, do not fabricate. This is the single hard-stop in the procedure.

2. **Extract the raw material.** From each source, pull what you need for the shortName:
   - `related-resources.md`: the contract row (AWS API URL + expected related targets), plus any reasoning-column notes nearby.
   - `attention-signals.md`: `Name`, `Wave 1`, `Wave 2`, `Wave 3`, `Source` cells for the row.
   - `architecture.md`: the read-only invariant — cited once in Out of Scope.
   - AWS (see "AWS facts"): the field names that carry the cause text for S4 / S5, which fields are on the `List*` vs `Describe*` shape, and the call contract of each list and Wave 2 call.

3. **Fill the template** in `references/output-template.md` exactly. Keep every section heading and ordering. Keep AWS field names verbatim (`State.Name`, `health.issues[]`, `StorageEncrypted`, etc.) — paraphrasing loses the precision tests rely on.

4. **Handle gaps** as "Handling gaps" says. Never infer from a9s source, never invent a mechanism.

5. **Write the file.** `docs/resources/<shortName>.md`. Create the directory if it is missing. When a spec exists, keep its §6 decisions and AWS citations unless a newer AWS sentence contradicts one.

6. **Print a one-line summary** to the conversation (not into the file):

   ```text
   <shortName>: related=<N> wave1=<N> wave2=<N> premises=<N> decisions=<N> tbd=<N>
   ```

   `premises` = AWS call-contract facts recorded with their sentence. `decisions` = `decision (<date>)` bullets in §6, so the owner can review and overrule them. `tbd` = gaps still open.

## Generation quality rules

- **Every claim carries a citation.** A claim about AWS behaviour quotes the sentence it rests on.
- **One row per signal.** Do not collapse "status checks" or "encryption checks" into a single line — tests want to target each condition separately.
- **Each §2 pivot states the identifier form** the target's rows are keyed by (ID, name or ARN) and where the source carries it.
- **Each §3.2 signal states what the operator sees when its call fails** (`not inspected`, per `docs/attention-signals.md` S4/S5).
- **Uniformity beats eloquence.** The docs are consumed by diff tools and test generators. A boring, mechanical extraction that matches the template in every resource is the right output.

## What this skill does not do

- Does not edit source code.
- Does not read source code.
- Does not run tests or verify anything. It produces the contract that other tools verify against.
