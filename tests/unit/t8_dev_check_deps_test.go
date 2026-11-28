package unit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A date AWS moved, a runtime AWS added with a date, and a runtime the table
// dates while AWS has scheduled nothing are each drift the gate reports.
func TestT8Dev_CheckDepsLambdaRuntimeDriftExitsOne(t *testing.T) {
	f := newDepsFixture(t, "1.26.5")
	f.workflow(t, "ci.yml", depsWorkflowCurrent)
	f.goStub(t, depsModulesCurrent, depsGoVersionsCurrent)
	f.ghStub(t, map[string]string{"actions/checkout": "v7.0.0"})
	page := strings.Replace(depsRuntimePageCurrent, "Dec 15, 2025", "Mar 31, 2026", 1)
	page = strings.Replace(page, "</table>", `<tr>
  <td><p>Node.js 26</p></td>
  <td><p><code class="code">nodejs26.x</code></p></td>
  <td><p>Amazon Linux 2023</p></td>
  <td><p>Apr 30, 2029</p></td>
</tr>
</table>`, 1)
	table := strings.Replace(depsRuntimeTableCurrent, "}\n", "\t\"provided.al2023\": lambdaRuntimeDate(2029, 6, 30),\n}\n", 1)
	f.lambdaRuntimes(t, table, page)

	res := f.run(t)
	res.requireCode(t, depsExitOutdated)
	res.requireLine(t, "lambda runtime", "python3.9", "2025-12-15", "->", "2026-03-31")
	res.requireLine(t, "lambda runtime", "nodejs26.x", "missing", "->", "2029-04-30")
	res.requireLine(t, "lambda runtime", "provided.al2023", "2029-06-30", "->", "not scheduled")
	res.requireNoLine(t, "nodejs24.x", "->")
}

// A page that answers but carries no runtime rows is a page the section
// cannot read: the gate does not pass on it.
func TestT8Dev_CheckDepsLambdaPageWithoutRowsExitsTwo(t *testing.T) {
	f := newDepsFixture(t, "1.26.5")
	f.workflow(t, "ci.yml", depsWorkflowCurrent)
	f.goStub(t, depsModulesCurrent, depsGoVersionsCurrent)
	f.ghStub(t, map[string]string{"actions/checkout": "v7.0.0"})
	f.lambdaRuntimes(t, depsRuntimeTableCurrent, "<html><body>moved</body></html>\n")

	res := f.run(t)
	res.requireCode(t, depsExitSkipped)
	res.requireLine(t, "SKIP", "lambda")
}

// The table core/aws holds today matches the shape the section reads.
func TestT8Dev_CheckDepsReadsTheRepositoryRuntimeTable(t *testing.T) {
	f := newDepsFixture(t, "1.26.5")
	f.workflow(t, "ci.yml", depsWorkflowCurrent)
	f.goStub(t, depsModulesCurrent, depsGoVersionsCurrent)
	f.ghStub(t, map[string]string{"actions/checkout": "v7.0.0"})
	table, err := os.ReadFile(filepath.Join("..", "..", "core", "aws", "lambda_runtimes.go"))
	if err != nil {
		t.Fatal(err)
	}
	f.lambdaRuntimes(t, string(table), depsRuntimePageCurrent)

	res := f.run(t)
	res.requireCode(t, depsExitOutdated)
	res.requireLine(t, "lambda runtime", "provided.al2023", "2029-06-30", "->", "not scheduled")
	res.requireNoLine(t, "python3.9", "->")
	res.requireNoLine(t, "nodejs24.x", "->")
}
