// catalogen is a go:generate–driven binary that reads the installed catalog
// and emits markdown documentation. It does NOT generate any Go code.
//
// Usage (via go generate):
//
//	go run ../../cmd/catalogen
//
// Or directly:
//
//	go run ./cmd/catalogen
//
// Output files (relative to the repo root):
//   - docs/attention-signals.md  — ONLY the marked signals section; the
//     "Not yet implemented" list and the surface prose are hand-maintained
//   - docs/related-resources.md  — ONLY the marked related-table section;
//     the per-type contract prose (mechanisms, citations, budget-excluded
//     annotations) is hand-maintained and NOT generated
//   - docs/resources/<short>.md  — per-resource markdown (section-marker mode)
//
// When the catalog is empty, no output files are written; the generator
// produces content once the catalog is populated.
//
// Verify flag: run with -verify to assert that every catalog entry has a
// corresponding docs/resources/<short>.md. Exits non-zero on violations.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
)

func main() {
	// Install the catalog before any catalog.All / catalog.Find call.
	aws.Install()

	verify := flag.Bool("verify", false, "verify every catalog entry has a matching docs/resources/<short>.md")
	flag.Parse()

	if *verify {
		if err := runVerify(); err != nil {
			log.Fatalf("catalogen -verify: %v", err)
		}
		return
	}

	if err := run(); err != nil {
		log.Fatalf("catalogen: %v", err)
	}
}

// run generates all markdown outputs from the installed catalog.
// When the catalog is empty it is a no-op.
func run() error {
	types := catalog.All()
	if len(types) == 0 {
		// Catalog not yet populated — nothing to generate.
		return nil
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		return fmt.Errorf("locate repo root: %w", err)
	}

	if err := generateSignalTables(repoRoot, types); err != nil {
		return fmt.Errorf("attention-signals.md: %w", err)
	}

	if err := generateRelatedResources(repoRoot, types); err != nil {
		return fmt.Errorf("related-resources.md: %w", err)
	}

	if err := generateDesignColors(repoRoot); err != nil {
		return fmt.Errorf("design colour rules: %w", err)
	}

	for _, rt := range types {
		if err := generateResourceDoc(repoRoot, rt); err != nil {
			return fmt.Errorf("docs/resources/%s.md: %w", rt.ShortName, err)
		}
	}

	return nil
}

// runVerify checks that every catalog entry has a matching docs/resources/<short>.md.
func runVerify() error {
	types := catalog.All()
	if len(types) == 0 {
		return nil
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		return fmt.Errorf("locate repo root: %w", err)
	}

	var missing []string
	for _, rt := range types {
		path := filepath.Join(repoRoot, "docs", "resources", rt.ShortName+".md")
		if _, err := os.Stat(path); os.IsNotExist(err) {
			missing = append(missing, rt.ShortName)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing docs/resources/<short>.md for: %s", strings.Join(missing, ", "))
	}
	return nil
}

// generateRelatedResources writes docs/related-resources.md between its markers.
func generateRelatedResources(repoRoot string, types []catalog.ResourceTypeDef) error {
	path := filepath.Join(repoRoot, "docs", "related-resources.md")

	var rows strings.Builder
	rows.WriteString("| Source Type | Target Type | Display Name | Needs Target Cache |\n")
	rows.WriteString("| --- | --- | --- | --- |\n")
	for _, rt := range types {
		for _, rel := range rt.Related {
			needsCache := "no"
			if rel.NeedsTargetCache {
				needsCache = "yes"
			}
			fmt.Fprintf(&rows, "| %s | %s | %s | %s |\n",
				escapeMarkdownCell(rt.ShortName), escapeMarkdownCell(rel.TargetType),
				escapeMarkdownCell(rel.DisplayName), needsCache)
		}
	}

	return updateGeneratedSection(path, "related-table", rows.String())
}

// designColorDocs are the design pages that state which colour a row takes.
// They are prose pages a person writes; the colour rules inside them are
// generated from the catalog's severities rather than typed a second time.
var designColorDocs = []string{
	filepath.Join("docs", "design", "design.md"),
	filepath.Join("docs", "design", "ec2-status-checks.md"),
}

// designColorCodes are the lifecycle findings whose colour these pages
// illustrate. The list names which rows the block explains; the severity of
// each is read from the catalog.
var designColorCodes = []domain.FindingCode{
	"ec2.state.pending",
	"ec2.state.stopping",
	"ec2.state.stopped",
	"ec2.state.stopped.server",
	"ec2.state.terminated",
}

// severityColor is the row colour a severity paints, which is what these pages
// are describing when they say a row is red.
func severityColor(s domain.Severity) (name, hex string) {
	switch s {
	case domain.SevBroken:
		return "RED", "#f7768e"
	case domain.SevWarn:
		return "YELLOW", "#e0af68"
	case domain.SevDim:
		return "DIM", "#565f89"
	case domain.SevOK:
		return "GREEN", "#9ece6a"
	default:
		return "PLAIN", "#c0caf5"
	}
}

// generateDesignColors writes the colour-rule block into each design page that
// carries the markers. The pages opt in, so a design page that says nothing
// about colour is left alone.
func generateDesignColors(repoRoot string) error {
	var b strings.Builder
	b.WriteString("\nA row takes the colour of the finding it carries, and the catalog\n")
	b.WriteString("decides that. An instance an operator stopped and one AWS stopped\n")
	b.WriteString("itself are two findings at two severities, so they are two colours.\n\n")
	b.WriteString("| Finding | Phrase on the row | Severity | Row colour | Hex |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, code := range designColorCodes {
		sev := catalog.Severity(code)
		name, hex := severityColor(sev)
		fmt.Fprintf(&b, "| `%s` | %s | %s | %s | `%s` |\n",
			code, phraseCell(catalog.Phrase(code)), severityLabel(sev), name, hex)
	}
	b.WriteString("\nEvery other row is GREEN `#9ece6a` when its type reports it healthy and\nPLAIN `#c0caf5` when the type has nothing to say about it.\n\n")

	for _, rel := range designColorDocs {
		if err := updateOptionalSection(filepath.Join(repoRoot, rel), "colors", b.String()); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
	}
	return nil
}

// generateResourceDoc updates the per-resource docs/resources/<short>.md using
// section markers. If the file does not exist, a stub is created.
func generateResourceDoc(repoRoot string, rt catalog.ResourceTypeDef) error {
	path := filepath.Join(repoRoot, "docs", "resources", rt.ShortName+".md")

	header := fmt.Sprintf("%s — %s. %s\n",
		rt.ShortName, rt.Category, statusKeyFragment(rt))

	var findingsContent strings.Builder
	if len(rt.Findings) > 0 {
		if rt.Kind != nil {
			findingsContent.WriteString("| Code | Phrase | Severity | Source | Applies to | Detail |\n")
			findingsContent.WriteString("| --- | --- | --- | --- | --- | --- |\n")
		} else {
			findingsContent.WriteString("| Code | Phrase | Severity | Source | Detail |\n")
			findingsContent.WriteString("| --- | --- | --- | --- | --- |\n")
		}
		for _, f := range rt.Findings {
			applies := ""
			if rt.Kind != nil {
				applies = " " + appliesToCell(rt.Kinds, f) + " |"
			}
			// The code is written as itself, so a search of the docs for it finds
			// it: codes are lower-case words joined by dots, hyphens and
			// underscores, and an underscore inside a word starts no emphasis.
			fmt.Fprintf(&findingsContent, "| %s | %s | %s | %s |%s %s |\n",
				string(f.Code), escapeMarkdownCell(f.Phrase),
				severityLabel(f.Severity), escapeMarkdownCell(f.Source), applies, detailCell(f))
		}
	}

	var relatedContent strings.Builder
	if len(rt.Related) > 0 {
		relatedContent.WriteString("| Target Type | Display Name | Truncated? |\n")
		relatedContent.WriteString("| --- | --- | --- |\n")
		for _, rel := range rt.Related {
			truncated := "no"
			if rel.Truncated {
				truncated = "yes"
			}
			fmt.Fprintf(&relatedContent, "| %s | %s | %s |\n",
				escapeMarkdownCell(rel.TargetType), escapeMarkdownCell(rel.DisplayName), truncated)
		}
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		stub := buildStub(rt, header, findingsContent.String(), relatedContent.String())
		return os.WriteFile(path, []byte(stub), 0o600)
	}

	if err := updateGeneratedSection(path, "header", header); err != nil {
		return err
	}
	if err := updateGeneratedSection(path, "findings", findingsContent.String()); err != nil {
		return err
	}
	if err := updateOptionalSection(path, "badge", badgeNote(rt)+"\n"); err != nil {
		return err
	}
	return updateGeneratedSection(path, "related", relatedContent.String())
}

// badgeNote is the note saying which waves feed this type's issue
// badge: only a type that registers a Wave 2 enricher can have Wave 2
// findings counted.
func badgeNote(rt catalog.ResourceTypeDef) string {
	if _, ok := aws.Wave2EnricherFor(rt.ShortName); ok {
		return "Badge aggregation for `" + rt.ShortName + "`: Wave 1 issue-colored rows plus Wave 2 `!`-severity findings — this type registers a Wave 2 enricher."
	}
	return "Badge aggregation for `" + rt.ShortName + "`: Wave 1 issue-colored rows only — this type registers no Wave 2 enricher, so nothing else bumps the count."
}

// buildStub returns the full content of a new per-resource markdown stub.
func buildStub(rt catalog.ResourceTypeDef, header, findings, related string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", rt.Name)
	fmt.Fprintf(&b, "<!-- BEGIN GENERATED: header -->\n%s<!-- END GENERATED: header -->\n\n", header)
	b.WriteString("## Why this matters\n\n_Narrative pending._\n\n")
	fmt.Fprintf(&b, "## Findings\n\n<!-- BEGIN GENERATED: findings -->\n%s<!-- END GENERATED: findings -->\n\n", findings)
	b.WriteString("## Workflow\n\n_Narrative pending._\n\n")
	fmt.Fprintf(&b, "## Related Resources\n\n<!-- BEGIN GENERATED: related -->\n%s<!-- END GENERATED: related -->\n", related)
	return b.String()
}

// updateGeneratedSection replaces the content between
// <!-- BEGIN GENERATED: <section> --> and <!-- END GENERATED: <section> -->
// in the file at path. If neither marker exists, the section is appended.
// If the file does not exist, it is created with only the generated section.
func updateGeneratedSection(path, section, content string) error {
	begin := fmt.Sprintf("<!-- BEGIN GENERATED: %s -->", section)
	end := fmt.Sprintf("<!-- END GENERATED: %s -->", section)

	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			body := fmt.Sprintf("%s\n%s%s\n", begin, content, end)
			return os.WriteFile(path, []byte(body), 0o600)
		}
		return err
	}

	existing := string(raw)

	beginIdx := strings.Index(existing, begin)
	endIdx := strings.Index(existing, end)

	if beginIdx == -1 || endIdx == -1 {
		appended := existing + "\n" + begin + "\n" + content + end + "\n"
		return os.WriteFile(path, []byte(appended), 0o600) //nolint:gosec // path is derived from repoRoot+catalog short names, not user input
	}

	before := existing[:beginIdx+len(begin)]
	after := existing[endIdx:]
	updated := before + "\n" + content + after
	return os.WriteFile(path, []byte(updated), 0o600) //nolint:gosec // path is derived from repoRoot+catalog short names, not user input
}

// updateOptionalSection is updateGeneratedSection for a section a page
// opts into by carrying its markers; a page without them is left alone
// rather than having the block appended.
func updateOptionalSection(path, section, content string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !strings.Contains(string(raw), fmt.Sprintf("<!-- BEGIN GENERATED: %s -->", section)) {
		return nil
	}
	return updateGeneratedSection(path, section, content)
}

// findRepoRoot walks up from the current working directory to find the repo
// root (directory containing go.mod).
func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("go.mod not found in any parent directory")
}

// escapeMarkdownCell escapes characters that are special inside a markdown
// table cell: backslash (escape prefix), pipe (cell delimiter), and the
// emphasis markers asterisk/underscore/backtick, which markdownlint's MD037
// flags when they appear unbalanced (e.g. literal "*" in a catalog phrase).
func escapeMarkdownCell(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`|`, `\|`,
		`*`, `\*`,
		`_`, `\_`,
		"`", "\\`",
	)
	return replacer.Replace(s)
}

// appliesToCell names the kinds of the type's value set a finding stands on,
// read from its OnlyKinds and NotKinds, the declaration catalog.Applies reads.
// Kinds are AWS enum values and words, written as themselves like codes.
func appliesToCell(kinds []string, f catalog.FindingDef) string {
	if len(f.OnlyKinds)+len(f.NotKinds) == 0 {
		return "all"
	}
	var out []string
	for _, k := range kinds {
		if (len(f.OnlyKinds) == 0 || slices.Contains(f.OnlyKinds, k)) && !slices.Contains(f.NotKinds, k) {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, ", ")
}

// detailCell is the Detail column of a findings table: the declared operator
// sentence, or an em dash for a finding that renders none. The sentence is
// authored prose — its backticks are code spans it means to render — so only
// the pipe, which would end the cell, is escaped.
func detailCell(f catalog.FindingDef) string {
	if f.Detail == "" {
		return "—"
	}
	return strings.ReplaceAll(f.Detail, `|`, `\|`)
}

// severityLabel returns the human-readable label for a domain.Severity value.
func severityLabel(s domain.Severity) string {
	switch s {
	case domain.SevOK:
		return "ok"
	case domain.SevWarn:
		return "warn"
	case domain.SevBroken:
		return "broken"
	case domain.SevDim:
		return "dim"
	default:
		return fmt.Sprintf("severity(%d)", int(s))
	}
}

// statusKeyFragment returns the "Status key: …" header sentence. The key does
// two things and the sentence says both: it is the Fields key the status
// column sorts by, and the column naming it IS the type's status column.
//
// When the Wave 1 fetcher declares its field keys and this key is not among
// them, no fetcher writes it — the cell is the type's finding phrase, and the
// sentence says so rather than sending a reader hunting for the field.
func statusKeyFragment(rt catalog.ResourceTypeDef) string {
	key := rt.StatusKey()
	written := slices.Contains(rt.FieldKeys, key) || slices.Contains(rt.IssueEnricherFieldKeys, key)
	if len(rt.FieldKeys) > 0 && !written {
		return fmt.Sprintf("Status key: `%s` — the column naming it is the status column, and no "+
			"fetcher writes it, so the cell is the finding phrase.", key)
	}
	return fmt.Sprintf("Status key: `%s` — the stored value the column sorts by and the detail shows; "+
		"the column naming it is the status column, whose cell is the finding phrase or blank.", key)
}

// generateSignalTables writes the per-category signal tables of
// docs/attention-signals.md from the registered FindingDefs — the page's whole
// signal inventory, so nothing outside the block states a signal.
func generateSignalTables(repoRoot string, types []catalog.ResourceTypeDef) error {
	path := filepath.Join(repoRoot, "docs", "attention-signals.md")

	// Child types carry FindingDefs of their own and are stored in a map, so
	// they arrive in no particular order.
	children := catalog.AllChildren()
	slices.SortFunc(children, func(a, b catalog.ResourceTypeDef) int {
		return strings.Compare(a.ShortName, b.ShortName)
	})
	types = append(slices.Clone(types), children...)

	var categories []string
	for _, rt := range types {
		if len(rt.Findings) > 0 && !slices.Contains(categories, rt.Category) {
			categories = append(categories, rt.Category)
		}
	}

	var b strings.Builder
	for _, category := range categories {
		heading := category
		if heading == "" {
			heading = "Other"
		}
		fmt.Fprintf(&b, "\n### %s\n\n", heading)
		b.WriteString("| shortName | Name | Wave | Code | Phrase | Severity | Detail |\n")
		b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
		for _, rt := range types {
			if rt.Category != category {
				continue
			}
			for _, f := range rt.Findings {
				fmt.Fprintf(&b, "| `%s` | %s | %s | `%s` | %s | %s | %s |\n",
					rt.ShortName, escapeMarkdownCell(rt.Name),
					escapeMarkdownCell(f.Source), f.Code,
					phraseCell(f.Phrase), severityLabel(f.Severity), detailCell(f))
			}
		}
	}
	b.WriteString("\n")

	return updateGeneratedSection(path, "signals", b.String())
}

// phraseCell renders a finding's operator-facing phrase verbatim, so a reader
// can search the page for the words the row shows. Only the pipe is escaped,
// which would otherwise end the cell; a phrase carrying an asterisk or an
// underscore goes in a code span, where markdown reads neither as emphasis.
func phraseCell(phrase string) string {
	cell := strings.ReplaceAll(phrase, `|`, `\|`)
	if !strings.ContainsAny(phrase, "*_") {
		return cell
	}
	// The fence must be longer than any backtick run the phrase carries, and
	// a phrase that begins or ends with one needs a space to sit off it.
	fence := "`"
	for strings.Contains(cell, fence) {
		fence += "`"
	}
	pad := ""
	if strings.HasPrefix(cell, "`") || strings.HasSuffix(cell, "`") {
		pad = " "
	}
	return fence + pad + cell + pad + fence
}
