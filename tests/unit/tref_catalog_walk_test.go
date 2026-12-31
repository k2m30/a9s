package unit_test

// Every pivot of every catalog type settles the targets it names by the one
// rule. The walk takes a demo row whose pivot names a target the account
// holds, removes that target from the account, and opens the row again.

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/session"
)

// trefUnnamed lists the pivots whose demo source rows hold no reference to
// their targets: they scan the target's list or ask AWS. The walk deletes
// nothing for them, and asserts that both load orders agree and that a target
// on an unread page is no zero. It may shrink; a pivot that joins it is one
// the rule is not proven for.
var trefUnnamed = map[string]string{ // source: targets
	"ec2":          "alarm asg backup ebs-snap eip kms logs ng role tg",
	"ecs-svc":      "alarm eb-rule ecr ecs-task elb logs role secrets sfn vpc",
	"ecs":          "alarm asg ec2 ecs-svc ecs-task",
	"ecs-task":     "alarm ec2 ecs-svc secrets sg",
	"lambda":       "alarm apigw cf cfn ddb eb-rule ecr efs eni kinesis msk s3 secrets sns sns-sub tg",
	"asg":          "alarm ami elb ng role sg sns vpc",
	"ebs":          "alarm backup ebs-snap",
	"ebs-snap":     "ami backup ec2",
	"ami":          "asg ec2 kms ng",
	"lt":           "asg ec2 ng",
	"eks":          "alarm ami asg ec2 logs ng",
	"ng":           "ebs ec2 sg",
	"elb":          "acm alarm cf cfn eni s3 tg waf",
	"tg":           "alarm asg cfn ec2 ecs-svc lambda",
	"sg":           "ec2 elb eni lambda",
	"vpc":          "ec2 elb eni igw nat rtb sg tgw vpce",
	"subnet":       "asg ec2 efs eks elb eni nat rtb vpce",
	"rtb":          "subnet vpce",
	"nat":          "alarm rtb",
	"igw":          "rtb",
	"eip":          "asg ecs ecs-svc ecs-task nat",
	"vpce":         "alarm logs r53",
	"tgw":          "role rtb subnet vpc",
	"eni":          "elb lambda nat vpce",
	"vpc-peer":     "rtb",
	"dbi":          "alarm dbi-snap eni logs secrets",
	"s3":           "athena backup cf cfn eb-rule glue kms r53 role s3 trail",
	"redis":        "alarm cfn secrets sg sns subnet vpc",
	"dbc":          "alarm dbc-snap logs secrets subnet vpc",
	"ddb":          "alarm backup kinesis lambda vpce",
	"opensearch":   "alarm cfn",
	"redshift":     "alarm logs s3 secrets subnet",
	"efs":          "alarm backup ecs-task eni lambda sg subnet vpc",
	"dbi-snap":     "backup",
	"dbc-snap":     "backup",
	"alarm":        "apigw logs waf",
	"logs":         "alarm apigw ecs-task kinesis lambda s3",
	"sqs":          "alarm eb-rule lambda sns sns-sub sqs",
	"sns":          "alarm kms role sns-sub",
	"eb":           "alarm asg cfn ec2 elb logs role s3 sg tg",
	"eb-rule":      "kinesis lambda logs sfn sns sqs",
	"kinesis":      "alarm cfn ddb kms lambda",
	"msk":          "alarm lambda secrets vpc",
	"sfn":          "alarm eb-rule kms lambda logs role",
	"ses":          "eb-rule lambda r53 s3 sns",
	"secrets":      "cb codeartifact eb ecs-task logs role sns",
	"ssm":          "kms",
	"kms":          "dbi ebs role secrets",
	"r53":          "acm apigw cf elb logs vpc",
	"cf":           "alarm elb r53 s3",
	"acm":          "apigw cf elb r53",
	"apigw":        "acm alarm cf elb kms lambda logs role",
	"role":         "ec2 eks glue iam-group iam-user lambda ng policy",
	"policy":       "iam-group iam-user role",
	"iam-user":     "iam-group policy",
	"iam-group":    "iam-user policy",
	"waf":          "alarm apigw cf elb logs",
	"cfn":          "cfn eb-rule s3",
	"pipeline":     "cb cfn eb-rule ecr ecs-svc kms lambda role s3 sns",
	"cb":           "alarm pipeline secrets",
	"ecr":          "cb cfn eb-rule ecs-task lambda pipeline role",
	"codeartifact": "kms",
	"glue":         "alarm cfn kms logs secrets",
	"mwaa":         "alarm",
	"backup":       "kms sns",
}

// trefIAM is the demo IAM once the gone policies are deleted: a customer
// policy is read by listing the account's, so it leaves the list as well.
type trefIAM struct {
	*fakes.IAMFake
	gone func(id string) bool
}

func (f trefIAM) ListPolicies(ctx context.Context, in *iam.ListPoliciesInput, opts ...func(*iam.Options)) (*iam.ListPoliciesOutput, error) {
	out, err := f.IAMFake.ListPolicies(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	out.Policies = slices.DeleteFunc(slices.Clone(out.Policies), func(p iamtypes.Policy) bool { return f.gone(aws.ToString(p.Arn)) })
	return out, nil
}

func (f trefIAM) GetPolicy(ctx context.Context, in *iam.GetPolicyInput, opts ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	if f.gone(aws.ToString(in.PolicyArn)) {
		return nil, t576APIError("IAM", "GetPolicy", "NoSuchEntity", "Policy "+aws.ToString(in.PolicyArn)+" was not found.")
	}
	return f.IAMFake.GetPolicy(ctx, in, opts...)
}

// trefKMS answers for no name of a gone key: DescribeKey takes an alias too,
// and the alias of a deleted key names none.
type trefKMS struct {
	*fakes.KMSFake
	gone func(id string) bool
}

func (f trefKMS) DescribeKey(ctx context.Context, in *kms.DescribeKeyInput, opts ...func(*kms.Options)) (*kms.DescribeKeyOutput, error) {
	out, err := f.KMSFake.DescribeKey(ctx, in, opts...)
	if err == nil && f.gone(aws.ToString(out.KeyMetadata.KeyId)) {
		return nil, t576APIError("KMS", "DescribeKey", "NotFoundException", "Key '"+aws.ToString(in.KeyId)+"' does not exist")
	}
	return out, err
}

// trefEC2 answers a describe that names IDs with those resources alone, as EC2
// does; the demo fake answers these three with every resource it has. A gone
// resource is in no answer.
type trefEC2 struct {
	*fakes.EC2Fake
	gone func(id string) bool
}

func (f trefEC2) isGone(id *string) bool { return f.gone != nil && f.gone(aws.ToString(id)) }

func trefKeep[T any](rows []T, asked []string, id func(T) *string) []T {
	if len(asked) == 0 {
		return rows
	}
	return slices.DeleteFunc(slices.Clone(rows), func(r T) bool { return !slices.Contains(asked, aws.ToString(id(r))) })
}

func (f trefEC2) DescribeInstances(ctx context.Context, in *ec2.DescribeInstancesInput, opts ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	out, err := f.EC2Fake.DescribeInstances(ctx, in, opts...)
	if err != nil {
		return nil, err
	}
	kept := &ec2.DescribeInstancesOutput{NextToken: out.NextToken}
	for _, r := range out.Reservations {
		r.Instances = trefKeep(r.Instances, in.InstanceIds, func(i ec2types.Instance) *string { return i.InstanceId })
		r.Instances = slices.DeleteFunc(slices.Clone(r.Instances), func(i ec2types.Instance) bool { return f.isGone(i.InstanceId) })
		if len(r.Instances) > 0 {
			kept.Reservations = append(kept.Reservations, r)
		}
	}
	return kept, nil
}

func (f trefEC2) DescribeSnapshots(ctx context.Context, in *ec2.DescribeSnapshotsInput, opts ...func(*ec2.Options)) (*ec2.DescribeSnapshotsOutput, error) {
	out, err := f.EC2Fake.DescribeSnapshots(ctx, in, opts...)
	if err == nil {
		out.Snapshots = trefKeep(out.Snapshots, in.SnapshotIds, func(s ec2types.Snapshot) *string { return s.SnapshotId })
	}
	return out, err
}

func (f trefEC2) DescribeNetworkInterfaces(ctx context.Context, in *ec2.DescribeNetworkInterfacesInput, opts ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	out, err := f.EC2Fake.DescribeNetworkInterfaces(ctx, in, opts...)
	if err == nil {
		out.NetworkInterfaces = trefKeep(out.NetworkInterfaces, in.NetworkInterfaceIds, func(e ec2types.NetworkInterface) *string { return e.NetworkInterfaceId })
		out.NetworkInterfaces = slices.DeleteFunc(slices.Clone(out.NetworkInterfaces), func(e ec2types.NetworkInterface) bool { return f.isGone(e.NetworkInterfaceId) })
	}
	return out, err
}

// trefAccount is the demo account without the targets in gone.
func trefAccount(t *testing.T, gone func(id string) bool) *awsclient.ServiceClients {
	t.Helper()
	clients := refClients()
	clients.SetIAMPolicies(session.NewPolicyStore())
	iamFake, ok := clients.IAM.(*fakes.IAMFake)
	ec2Fake, ok2 := clients.EC2.(*fakes.EC2Fake)
	kmsFake, ok3 := clients.KMS.(*fakes.KMSFake)
	if !ok || !ok2 || !ok3 {
		t.Fatalf("demo IAM is a %T, EC2 a %T and KMS a %T, want the demo fakes", clients.IAM, clients.EC2, clients.KMS)
	}
	clients.IAM, clients.EC2, clients.KMS = trefIAM{iamFake, gone}, trefEC2{ec2Fake, gone}, trefKMS{kmsFake, gone}
	t576WrapClients(clients, &t576Injector{fail: trefByIDGone(gone)})
	return clients
}

// trefWitness is a demo row whose pivot names targets the account holds. held
// are those that can be deleted on their own; own are the inline policies a
// group holds, which exist as long as it does. exact says the row counts
// those and nothing else.
type trefWitness struct {
	src       resource.Resource
	held, own []string
	exact     bool
}

func TestTrefWalk_EveryPivotSettlesItsNamedTargets(t *testing.T) {
	byType, whole := buildDemoTypeCache(t)
	account := refClients()
	types := append(catalog.All(), catalog.AllChildren()...)

	// A row whose details could not be read may be the one a scan looks for,
	// which makes that scan a lower bound whatever else is gone.
	readable := func(target string) []resource.Resource {
		return slices.DeleteFunc(slices.Clone(byType[target]), func(r resource.Resource) bool { return r.Fields[awsclient.DegradedFindingField] != "" })
	}
	holds := func(target, id string) bool {
		if slices.ContainsFunc(readable(target), func(r resource.Resource) bool { return r.ID == id }) {
			return true
		}
		read := resource.GetFetchByIDs(target)
		if read == nil {
			return false
		}
		rows, _ := read(context.Background(), account, []string{id}) //nolint:errcheck // an ID no row answers is not held
		return slices.ContainsFunc(rows, func(r resource.Resource) bool { return r.ID == id })
	}

	// witness prefers a row that names two held targets, so that one can go
	// and the other stay.
	witness := func(source string, def resource.RelatedDef) (best trefWitness) {
		for _, src := range byType[source] {
			src.Type = source
			base := def.Checker(context.Background(), account, src, whole)
			var held, own []string
			for _, id := range base.ResourceIDs() {
				switch {
				case strings.HasPrefix(id, "inline/"):
					own = append(own, id)
				case base.Region() == "" && holds(def.TargetType, id):
					held = append(held, id)
				}
			}
			if len(held) <= len(best.held) {
				continue
			}
			best = trefWitness{src: src, held: held, own: own,
				exact: base.EffectiveState() == domain.RelatedResolved && !base.Truncated() && len(held)+len(own) == base.Count()}
			if len(held) >= 2 && best.exact {
				return best
			}
		}
		return best
	}

	walked, strict, searches, unnamed := 0, 0, 0, []string{}
	for _, td := range types {
		if td.ShortName == "ct-events" { // its pivots read nothing at open
			continue
		}
		for _, def := range td.Related {
			name := td.ShortName + " → " + def.TargetType + " (" + def.DisplayName + ")"
			// Every type's CloudTrail pivot is a search AWS runs by filter:
			// it names no target.
			if def.TargetType == "ct-events" {
				searches++
				continue
			}
			w := witness(td.ShortName, def)
			if len(w.held) == 0 {
				t.Errorf("%s: no demo row names a target the account holds, so nothing proves what the pivot reads without it", name)
				continue
			}
			named := trefNamedBy(w.src, def.TargetType, w.held)
			if named {
				strict++
			} else {
				if !slices.Contains(strings.Fields(trefUnnamed[td.ShortName]), def.TargetType) {
					t.Errorf("%s: no demo source row holds its target's reference and trefUnnamed does not list the pivot, so nothing proves what it reads without its target", name)
				}
				unnamed = append(unnamed, name)
			}
			walked++
			t.Run(name, func(t *testing.T) {
				rows := readable(def.TargetType)
				open := func(t *testing.T, gone func(string) bool, cut, loaded bool) (result resource.RelatedCheckResult, unread bool) {
					t.Helper()
					reads := 0
					var mu sync.Mutex
					page := slices.DeleteFunc(slices.Clone(rows), func(r resource.Resource) bool {
						return gone(r.ID) || cut && slices.Contains(w.held, r.ID)
					})
					meta := &resource.PaginationMeta{PageSize: len(page), TotalHint: len(page)}
					if cut {
						meta = &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", PageSize: len(page), TotalHint: -1}
					}
					resource.SetPaginatedForTest(def.TargetType, func(context.Context, any, string) (resource.FetchResult, error) {
						mu.Lock()
						defer mu.Unlock()
						reads++
						return resource.FetchResult{Resources: page, Pagination: meta}, nil
					})
					defer resource.CleanupPaginatedForTest(def.TargetType)
					cache := maps.Clone(whole)
					delete(cache, def.TargetType)
					if loaded {
						cache[def.TargetType] = resource.ResourceCacheEntry{Resources: page, IsTruncated: cut, Pagination: meta}
					}
					result = trefRun(trefAccount(t, gone), "", w.src, def, cache).Result
					return result, !loaded && reads == 0 && resource.GetFetchByIDs(def.TargetType) == nil
				}

				for _, loaded := range []bool{false, true} {
					if !named {
						break
					}
					order := fmt.Sprintf("%s, %s list loaded %v", w.src.ID, def.TargetType, loaded)
					all, unread := open(t, func(id string) bool { return slices.Contains(w.held, id) }, false, loaded)
					trefWalkCheck(t, order+", every target gone", w, all, unread, nil)
					if len(w.held) > 1 {
						one, unread := open(t, func(id string) bool { return id == w.held[0] }, false, loaded)
						trefWalkCheck(t, order+", "+w.held[0]+" gone", w, one, unread, w.held[1:])
					}
				}

				none := func(string) bool { return false }
				cold, _ := open(t, none, true, false)
				loaded, _ := open(t, none, true, true)
				if a, b := trefBadge(cold), trefBadge(loaded); a != b && cold.EffectiveState() != domain.RelatedUnknown {
					t.Errorf("%s: its targets on an unread page read %q with the list not loaded and %q with it loaded, want one answer", w.src.ID, a, b)
				}
				if w.exact && (trefBadge(cold) == "(0)" || trefBadge(loaded) == "(0)") {
					t.Errorf("%s: its targets on an unread page read a proven (0)", w.src.ID)
				}
			})
		}
	}
	if walked == 0 {
		t.Fatal("no pivot was walked")
	}
	t.Logf("walked %d pivots, %d of them with a target deleted; %d search CloudTrail by filter; %d name none in their row: %s", walked, strict, searches, len(unnamed), strings.Join(unnamed, ", "))
}

// trefNamedBy reports whether the source row itself holds a reference to every
// one of ids, rather than a scan having matched them.
func trefNamedBy(src resource.Resource, target string, ids []string) bool {
	named := map[string]bool{}
	for _, leaf := range t576Leaves([]any{src.RawStruct, slices.Collect(maps.Values(src.Fields))}) {
		for ref := range strings.SplitSeq(leaf, ",") {
			if ref == src.ID || ref == src.Name {
				continue
			}
			if id, ok := resource.ResolveRef(target, ref, domain.RefContext{AccountID: refAccount, Region: refRegion}); ok {
				named[id] = true
			}
		}
	}
	return !slices.ContainsFunc(ids, func(id string) bool { return !named[id] })
}

// trefWalkCheck asserts got names the kept targets of w and none of its gone
// ones, and counts them exactly. A pivot that had no room for the list read
// left its targets unread: it names none and says so with a "+" or no count.
func trefWalkCheck(t *testing.T, when string, w trefWitness, got resource.RelatedCheckResult, unread bool, kept []string) {
	t.Helper()
	if badge := trefBadge(got); unread && len(got.ResourceIDs()) == 0 && badge != "(0)" {
		return
	}
	for _, id := range w.held {
		if named := slices.Contains(got.ResourceIDs(), id); named != slices.Contains(kept, id) {
			t.Errorf("%s: row %q names %s: %v, want %v", when, trefBadge(got), id, named, !named)
		}
	}
	if !w.exact {
		return
	}
	n := len(kept) + len(w.own)
	if want := fmt.Sprintf("(%d)", n); trefBadge(got) != want || trefActionable(got) != (n > 0) {
		t.Errorf("%s: row reads %q (opens: %v), want %q", when, trefBadge(got), trefActionable(got), want)
	}
}
