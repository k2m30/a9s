package unit_test

// A list that WAS read and
// came back cut short has one answer in this package, and it is not Unknown.
//
// The rule has three cases. Nothing fetched (a nil list) is Unknown, because a
// count from a list nobody read is a guess. A list that was read and cut short
// is a resolved lower bound carrying the truncation flag, rendered "(0+)":
// "none among the pages read, more unread" is true, and the flag is where the
// domain type keeps the uncertainty. A failed call is an Error.
//
// A checker that answers Unknown in the second case throws away a real zero
// and renders a question mark the user cannot act on. The shape is pinned
// rather than the sites: every Unknown returned under a condition that
// mentions truncation must be on the list below, and every entry on that list
// has to say why its truncated list is not the target list.

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// truncatedUnknownAllowed maps "file:function" of an Unknown return under a
// truncation test to the reason it is case 1 rather than case 2. The key is the
// enclosing function, not a line, so an edit elsewhere in the file leaves it
// valid; every such guard in that function shares the exemption. In every one
// of these the truncated list is a JOIN LIST — a lookup that produces the key
// for the real target — and the target list has not been read at that point, so
// there are no pages to be a lower bound over.
var truncatedUnknownAllowed = map[string]string{
	"dbc_snap_related.go:checkDbcSnapBackup":   "dbc is the join list; the backup target is unread until the parent ARN resolves",
	"dbi_snap_related.go:checkDBISnapBackup":   "dbi is the join list; the backup target is unread until the parent ARN resolves",
	"ecs_svc_related.go:checkECSSvcELB":        "tg is the join list; the elb target is unread until the load balancer ARNs resolve",
	"ecs_task_related_extra.go:checkECSTaskSG": "eni is the join list; the sg target is unread until the group ids resolve",
	"msk_related.go:checkMSKVPC":               "subnet is the join list; the VPC is read off the cluster's subnet rows",
	"eip_related.go:checkEIPASG":               "ec2 is the join list; asg is never fetched, the name comes off an instance tag",
}

var (
	unknownReturnRe  = regexp.MustCompile(`\b(NotRead|UnknownRelated)\(|\.place\(\)`)
	ifHeaderRe       = regexp.MustCompile(`^\s*(\}\s*else\s+)?if\b`)
	truncationWordRe = regexp.MustCompile(`(?i)truncat`)
	funcDeclRe       = regexp.MustCompile(`^func (?:\([^)]*\) )?(\w+)`)
)

// enclosingFunc names the top-level function declared above line i.
func enclosingFunc(lines []string, i int) string {
	for ; i >= 0; i-- {
		if m := funcDeclRe.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
	}
	return "?"
}

// TestRelatedTruncatedList_IsALowerBoundNotUnknown fails on any Unknown return
// whose enclosing condition mentions truncation and which is not allowlisted.
func TestRelatedTruncatedList_IsALowerBoundNotUnknown(t *testing.T) {
	files, err := filepath.Glob("../../core/aws/*_related*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no related-checker files found: %v", err)
	}

	found := map[string]bool{}
	var offenders []string
	unknowns := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		lines := strings.Split(string(src), "\n")
		for i, line := range lines {
			if !unknownReturnRe.MatchString(line) {
				continue
			}
			unknowns++
			// Walk back to the enclosing condition. Eight lines covers every
			// guard in this package, including the multi-line ones.
			for j := i; j >= 0 && j > i-8; j-- {
				if !ifHeaderRe.MatchString(lines[j]) {
					continue
				}
				if truncationWordRe.MatchString(strings.Join(lines[j:i+1], "\n")) {
					// The site is the CONDITION, not the return: that is the
					// line the exemption reasons about, and one guard may hold
					// more than one Unknown.
					site := filepath.Base(path) + ":" + enclosingFunc(lines, j)
					found[site] = true
					if _, ok := truncatedUnknownAllowed[site]; !ok {
						offenders = append(offenders, site)
					}
				}
				break
			}
		}
	}

	if unknowns == 0 {
		t.Fatal("the scan found no NotRead or UnknownRelated call at all — the pattern has stopped reaching the code")
	}
	if len(offenders) > 0 {
		sort.Strings(offenders)
		t.Errorf("%d checker(s) answer Unknown for a list that WAS read and came back truncated. "+
			"That throws away a real zero: return the resolved lower bound through relatedResultTrunc so the row "+
			"renders \"(0+)\". If the truncated list is a join list and the target was never fetched, it is case 1 "+
			"— add it to truncatedUnknownAllowed with the reason:\n  %s",
			len(offenders), strings.Join(offenders, "\n  "))
	}

	var stale []string
	for site := range truncatedUnknownAllowed {
		if !found[site] {
			stale = append(stale, site)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		t.Errorf("%d allowlist entr(ies) no longer name an Unknown return under a truncation test. "+
			"A function that no longer guards that way leaves a stale entry the next survivor would "+
			"inherit; re-derive the key or delete these:\n  %s",
			len(stale), strings.Join(stale, "\n  "))
	}
}

// TestRelated_EFS_ENI_ColdCacheIsUnknown pins case 1 where the nil list
// IS the target list. The EFS mount-target pivot scans the eni list for
// interfaces whose description carries the file system id; with no eni cache
// and nothing to call, that scan never happened. Reporting "(0)" says the file
// system has no mount targets, which is a count about a list nobody read —
// exactly what related_fetch.go tells callers not to do.
func TestRelated_EFS_ENI_ColdCacheIsUnknown(t *testing.T) {
	fs := resource.Resource{ID: "fs-0a1b2c3d4e5f67890", Name: "acme-shared-efs"}

	result := checkerByTarget(t, "efs", "eni")(context.Background(), nil, fs, resource.ResourceCache{})

	if result.State() != domain.RelatedUnknown {
		t.Errorf("cold cache: state = %v (Count=%d), want Unknown — nothing read the eni list, so \"no mount targets\" is a guess",
			result.State(), result.Count())
	}
}

// TestFetchRelatedTarget_NeverReportsTruncationForAListItDidNotReturn pins the
// invariant every "nil list" branch rests on: nil and truncated are mutually
// exclusive coming out of the fetch layer. A page that was read is normalised
// to a non-nil slice even when it holds nothing, so a nil list always means
// nobody read it and the truncation flag beside it is always false.
//
// A checker that guards on "nil AND truncated" is therefore guarding on a state
// the fetch layer cannot produce, and the branch is dead.
func TestFetchRelatedTarget_NeverReportsTruncationForAListItDidNotReturn(t *testing.T) {
	const target = "role"
	restore := resource.GetPaginatedFetcher(target)
	t.Cleanup(func() { resource.SetPaginatedForTest(target, restore) })

	for _, tc := range []struct {
		what string
		page domain.FetchResult
	}{
		{"a first page with nothing on it and more pages behind", domain.FetchResult{
			Resources:  nil,
			Pagination: &domain.PaginationMeta{IsTruncated: true},
		}},
		{"a first page with nothing on it and nothing behind", domain.FetchResult{
			Resources:  nil,
			Pagination: &domain.PaginationMeta{IsTruncated: false},
		}},
	} {
		t.Run(tc.what, func(t *testing.T) {
			resource.SetPaginatedForTest(target, func(context.Context, any, string) (domain.FetchResult, error) {
				return tc.page, nil
			})

			list, truncated, err := aws.FetchRelatedTarget(context.Background(), nil, resource.ResourceCache{}, target)

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if list == nil {
				t.Error("list is nil for a page that was read; a read page must be an empty slice, not nil")
			}
			if list == nil && truncated.Any() {
				t.Error("nil list reported as truncated — the two must never be true together")
			}
		})
	}
}
