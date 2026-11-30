package unit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Each of these facts has one owner. A second production file that calls
// the needle computes the fact again, and the two copies drift.
func TestCxr_OneOwnerPerFact(t *testing.T) {
	root := projectRoot(t)
	for _, tc := range []struct {
		fact, needle, owner string
		dirs                []string
	}{
		{"the session's Wave-2 marks as a screen reads them", "EnrichmentTruncatedIDs(", "core/app/list_filter.go", []string{"core/app", "core/web"}},
		{"the first page a reader prefetches", "awsclient.FirstPage(", "core/runtime/probes.go", []string{"core/runtime"}},
		{"the Fields key a column stores its struct value under", "config.TitleFieldKey(", "core/semantics/projection/generic.go", []string{"core/app", "core/runtime", "core/semantics", "core/web"}},
	} {
		for _, dir := range tc.dirs {
			err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return err
				}
				rel, _ := filepath.Rel(root, path)
				if filepath.ToSlash(rel) == tc.owner {
					return nil
				}
				src, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if strings.Contains(string(src), tc.needle) {
					t.Errorf("%s calls %s; %s is owned by %s", rel, tc.needle, tc.fact, tc.owner)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("walk %s: %v", dir, err)
			}
		}
	}
}
