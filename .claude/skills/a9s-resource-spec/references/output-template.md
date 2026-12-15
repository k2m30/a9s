# Output Template — `docs/resources/<shortName>.md`

Use this template verbatim. Every generated spec must have these seven sections in this order.

---

````markdown
---
shortName: <shortName>
name: <Display Name from attention-signals.md>
awsApiRef: <URL from related-resources.md>
generatedFrom:
  - docs/architecture.md
  - docs/related-resources.md
  - docs/attention-signals.md
---

# <shortName> — Resource Spec

Golden UX/UI doc for this resource, written from the operator's perspective. Describes what the list row, Status column and detail view should look like. The spec is the contract for behaviour; every AWS fact in it carries its AWS reference sentence, and when the code and the spec disagree on AWS behaviour, the AWS reference decides.

## 1. Identity

- **shortName**: `<shortName>`
- **Display name**: <name>
- **AWS API reference**: <url>
- **List API**: <list operation as named in attention-signals.md "Source" column, e.g. `DescribeInstances`>
- **Describe API (if any)**: <per-resource Describe used in Wave 2, or "not used">
- **List call contract**: <pagination token and page limit; default filters or subsets; per-request limits; fields the list call leaves empty; full status enum; error codes for a refused call and a not-found resource> — each with its quoted AWS sentence.

## 2. Related Resources Panel (detail view, right column)

Expected targets from `docs/related-resources.md` Per-type contract: `<t1>`, `<t2>`, … .

### `<target-shortName>`

- **Why related**: <one-sentence DevOps pivot or AWS API field citation from related-resources.md>.
- **How discovered**: <"read field X on the resource" | "cross-reference the already-loaded `<type>` list by <field>" | "call <AWS API>"> — or `TBD — not specified in related-resources.md` if the doc is silent.
- **Identifier**: <the form the target's rows are keyed by — ID, name or ARN — and the source field that carries it>.
- **Count shown**: yes | unknown.

<Repeat the subsection for every target in the contract row. Put `ct-events` last and flag it as:
"universal pivot — applies to every registered type; see related-resources.md §Policy.">

## 3. Attention / Issues Algorithm

Transcribed from `docs/attention-signals.md`.

### 3.1 Wave 1 — zero extra API calls

One bullet per distinct signal. Keep AWS field names verbatim.

- **Signal**: `<condition from Wave 1 cell>`.
  - **State bucket**: Healthy | Warning | Broken | Dim.
  - **How obtained**: <which list-response field, or which cross-referenced sibling list>.

If the Wave 1 cell is `None`, write a single line: `No Wave 1 signals — the list API does not return fields usable for attention.`

### 3.2 Wave 2 — bounded extra API calls

One bullet per distinct signal.

- **Signal**: `<condition from Wave 2 cell>`.
  - **State bucket**: Healthy | Warning | Broken | Dim.
  - **API call**: <exact API name + scope: "one account-wide call" | "one per resource" | "one per N resources">.
  - **Cost shape**: account-wide | per-resource | hybrid.
  - **On failure**: <what the operator sees when the call is refused or fails — `not inspected`, per `docs/attention-signals.md` S4/S5>.

If Wave 2 is `None`, write: `No Wave 2 signals.`

### 3.3 Wave 3 — OUT OF SCOPE

Copy the Wave 3 cell verbatim. Prefix every bullet with `OUT OF SCOPE:`. These are documented so the reader knows what is intentionally excluded from a9s; they are not to be implemented.

## 4. Issue Visualization

Every signal from §3.1 and §3.2 lands on the surfaces S1–S5 that `docs/attention-signals.md § Visualization Surfaces` defines; that section is where the wave→surface mapping lives. Do not restate the table or the mapping here; the §4 table names the surfaces per signal.

One row per signal from §3:

| Signal (short) | Wave | State bucket | Severity | Surfaces reached | List text (S4) | Detail text (S5) |
|---|---|---|---|---|---|---|
| `<condition>` | 1 \| 2 | Healthy \| Warning \| Broken \| Dim | `!` \| `~` \| n/a | <surfaces, e.g. S1 S2 S3 S4 S5> | `<exact short cause for the status column, e.g. "stopped: Server.SpotInstanceShutdown" — never a bare state keyword>` | `<full one-line operator-readable sentence, e.g. "Instance stopped by AWS spot reclamation on 2026-04-12.">` |

Rules for filling list and detail text:

- Banned words (internal jargon must never appear here): `Wave 1`, `Wave 2`, `Wave 3`, `finding`, `enrichment`, `probe`, `truncated`, `lower bound`, `bucket`, `severity`.
- A bare state keyword (`DORMANT`, `stopped`, `available`, `failed`) in the List text column is not acceptable. Pair it with the cause, or put the cause in the adjacent description column. Tests will assert the cause is present.
- A Warning or Broken row has List text; `n/a (row color only)` is not acceptable.
- For signals that legitimately have no operator-actionable cause (e.g. pure `Healthy`), you may omit the row from this table entirely; §3 still describes it.
- Keep both columns short enough to fit: List text ≤ 40 chars, Detail text ≤ 100 chars.

## 4.1 UX review (two sentences)

At 3am, glancing at the list, can the operator tell what's wrong with a problem row without opening detail? If any §4 row fails that test, name the gap here and the fix (e.g. "add `age` to the Status column", "show `LastAccessedDate` on the list"). Otherwise write: "All problem rows are self-explanatory in the list — operator can triage without opening detail."

## 5. Out of Scope

- All §3.3 Wave 3 signals (copied above).
- Any UI element not listed in §4 — e.g. new columns, new icons, new views, new key bindings.
- Any write operation. a9s is read-only by design (`architecture.md` §"What is a9s?").

## 6. Citations

One bullet per claim in §§2–4.1. Citation sources, in order of authority:

- a9s golden doc — `<short claim>` — `docs/<file>.md` § `<heading or table row>`.
- AWS Go SDK v2 — `<short claim>` — `AWS SDK Go v2 — <package>/types.<Shape> § <Field>`.
- AWS API Reference — `<short claim>` — `AWS API Reference: <page>` § `<field>` (`<URL>`) — "<quoted sentence>".
- a9s-devops consultation — `<short claim>` — `a9s-devops (<YYYY-MM-DD>): worth=yes|no. <rationale>`.
- decision — `<short claim>` — `decision (<YYYY-MM-DD>): <choice>, <reason>`.

Golden docs describe a9s *behavior*. The SDK gives field names; the AWS API reference gives request defaults, pagination, limits and semantics — quote its sentence. `a9s-devops` answers whether a gap is worth filling for an operator. A severity or Status-field choice is a `decision` bullet the owner can overrule.
````
