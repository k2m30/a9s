package unit_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func t7bRefusing(op string) func() *awsclient.ServiceClients {
	return func() *awsclient.ServiceClients {
		c := demo.NewServiceClients()
		t576WrapClients(c, &t576Injector{fail: t576DenyOp(op)})
		return c
	}
}

// A finding raised by an earlier answer clears once the read that decides it
// answers without it, even while another read of the same row is refused:
// the read that answered speaks for its own codes. A finding only the refused
// read decides stays as it was.
func TestT7b_AnsweredReadClearsItsFindingBesideARefusedRead(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	for _, tc := range []struct {
		short   string
		cleared domain.FindingCode
		kept    domain.FindingCode
		refuse  string
	}{
		{"s3", "s3.versioning-off", "s3.access-logging-off", "GetBucketLogging"},
		{"kms", "kms.rotation-disabled", "kms.public-policy", "GetKeyPolicy"},
		{"sns", "sns.no-subscribers", "sns.no-kms", "GetTopicAttributes"},
		{"elb", "elb.desync-mitigation-off", "elb.plain-http-listener", "DescribeListeners"},
		{"trail", "trail.not-logging", "trail.log-bucket-no-access-logging", "GetBucketLogging"},
		{"iam-user", "iam-user.no-mfa", "iam-user.admin-attached", "ListAttachedUserPolicies"},
		{"iam-user", "iam-user.old-key", "iam-user.privilege-escalation", "GetPolicyVersion"},
		{"iam-group", "iam-group.admin-attached", "iam-group.orphan-or-noop", "GetGroup"},
	} {
		t.Run(tc.short, func(t *testing.T) {
			rows := byType[tc.short]
			clean := t6NewApp(t, tc.short, demo.NewServiceClients(), rows, cache, false).wave2(t)
			refused := t6NewApp(t, tc.short, t7bRefusing(tc.refuse)(), rows, cache, false).wave2(t)
			target := ""
			for _, r := range rows {
				_, cleanMarked := clean.TruncatedIDs[r.ID]
				if !cleanMarked && !t7aHas(clean.Findings[r.ID], tc.cleared) && !t7aHas(clean.Findings[r.ID], tc.kept) &&
					strings.Contains(refused.TruncatedIDs[r.ID], tc.refuse) {
					target = r.ID
					break
				}
			}
			if target == "" {
				t.Fatalf("no demo %s row answers clean, carries neither %s nor %s, and is marked by a refused %s", tc.short, tc.cleared, tc.kept, tc.refuse)
			}

			seeded := slices.Clone(rows)
			for i := range seeded {
				if seeded[i].ID == target {
					seeded[i].Findings = append(slices.Clone(seeded[i].Findings), t7aWave2(tc.cleared, tc.short), t7aWave2(tc.kept, tc.short))
				}
			}
			a := t6NewApp(t, tc.short, t7bRefusing(tc.refuse)(), seeded, cache, true)
			a.wave2(t)
			stored, _ := a.storedRow(target)
			listed, _ := a.listRow(target)
			for surface, r := range map[string]resource.Resource{"row store": stored, "list": listed} {
				if t7aHas(r.Findings, tc.cleared) {
					t.Errorf("%s: %s still carries %s after the read deciding it answered without it (%s refused)", surface, target, tc.cleared, tc.refuse)
				}
				if !t7aHas(r.Findings, tc.kept) {
					t.Errorf("%s: %s lost %s, which only the refused %s decides", surface, target, tc.kept, tc.refuse)
				}
			}
		})
	}
}

// A read many rows share is made once per key in a pass. Refused, it is one
// refused call, and every row on the key is marked with it: rows added on an
// existing key add no call and carry the same mark.
func TestT7b_RefusedSharedReadIsOneCallAndMarksEveryRowOnTheKey(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	for _, tc := range []struct {
		short, op string
		copies    bool
	}{
		{"elb", "DescribeSSLPolicies", true},
		{"transfer", "DescribeSecurityPolicy", true},
		{"asg", "DescribeLaunchConfigurations", true},
		// A copied task carries a task ID DescribeTasks does not know; the
		// demo runs several tasks on one definition instead.
		{"ecs-task", "DescribeTaskDefinition", false},
	} {
		t.Run(tc.short, func(t *testing.T) {
			w, ok := awsclient.Wave2EnricherFor(tc.short)
			if !ok {
				t.Fatalf("%s has no Wave 2 enricher", tc.short)
			}
			reads := t576ReadsOf(cache, w.Reads)
			refuse := t576DenyOp(tc.op)
			rows := byType[tc.short]
			before := t7bRun(t, w, rows, reads, refuse)
			var keyed []resource.Resource
			for _, r := range rows {
				if strings.Contains(before.res.TruncatedIDs[r.ID], tc.op) {
					keyed = append(keyed, r)
				}
			}
			if len(keyed) == 0 {
				t.Fatalf("no demo %s row is marked by a refused %s", tc.short, tc.op)
			}
			if tc.copies {
				for i := range 3 {
					r := keyed[0]
					r.ID = fmt.Sprintf("%s-copy-%d", r.ID, i)
					r.Name = r.ID
					r.Fields = maps.Clone(r.Fields)
					rows = append(slices.Clone(rows), r)
					keyed = append(keyed, r)
				}
			}
			got := t7bRun(t, w, rows, reads, refuse)

			requests := map[string]int{}
			for _, c := range got.calls {
				if c.Op == tc.op {
					requests[t576CallKey(c)]++
				}
			}
			for key, n := range requests {
				if n > 1 {
					t.Errorf("%s was made %d times in one pass", key, n)
				}
			}
			if n, m := t7bOpCalls(got.calls, tc.op), t7bOpCalls(before.calls, tc.op); n != m {
				t.Errorf("%d %s calls with rows on existing keys added, %d without", n, tc.op, m)
			}
			for _, r := range keyed {
				if check := got.res.TruncatedIDs[r.ID]; !strings.Contains(check, tc.op) {
					t.Errorf("%s on a refused %s key reads %q, want the refused call", r.ID, tc.op, check)
				}
			}
			if !tc.copies {
				perKey := map[string]int{}
				for _, r := range keyed {
					perKey[r.Fields["task_definition"]]++
				}
				if !slices.ContainsFunc(slices.Collect(maps.Values(perKey)), func(n int) bool { return n > 1 }) {
					t.Fatalf("no refused definition holds more than one demo task: %v", perKey)
				}
			}
		})
	}
}

func t7bOpCalls(calls []t576Call, op string) int {
	n := 0
	for _, c := range calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// The stream read fills Last Event and decides no finding. Refused for every
// group, it leaves the column blank where an earlier answer filled it, and no
// group reads not inspected for it.
func TestT7b_FieldOnlyReadFailureBlanksTheColumnWithoutAMark(t *testing.T) {
	byType, cache := buildVisibilityTypeCache(t)
	const op = "DescribeLogStreams"
	clean := t6NewApp(t, "logs", demo.NewServiceClients(), byType["logs"], cache, false).wave2(t)
	rows := slices.Clone(byType["logs"])
	var read []string
	for i, r := range rows {
		_, marked := clean.TruncatedIDs[r.ID]
		if marked || clean.FieldUpdates[r.ID]["last_event_at"] == "" {
			continue
		}
		read = append(read, r.ID)
		rows[i].Fields = maps.Clone(r.Fields)
		rows[i].Fields["last_event_at"] = clean.FieldUpdates[r.ID]["last_event_at"]
	}
	if len(read) == 0 {
		t.Fatal("the demo logs pass fills last_event_at on no unmarked group; the test has no witness")
	}

	a := t6NewApp(t, "logs", t7bRefusing(op)(), rows, cache, true)
	ev := a.wave2(t)
	if ev.Err == nil {
		t.Errorf("%s was refused for every group and the pass reports no error", op)
	}
	for _, id := range read {
		if v, _ := t6DevStoredField(t, a, id, "last_event_at"); v != "" {
			t.Errorf("%s last_event_at = %q after a refused %s, want blank", id, v, op)
		}
		if check, marked := ev.TruncatedIDs[id]; marked {
			t.Errorf("%s is marked %q by a refused read that decides no finding", id, check)
		}
		if cell := a.statusCell(t, id); cell == domain.NotInspectedPhrase {
			t.Errorf("%s Status cell = %q after a refused read that decides no finding", id, cell)
		}
	}
}
