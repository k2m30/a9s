package unit_test

// The count of a related row is the number of rows Enter opens. A target its
// source names is counted when it has a row, in the target's list or from its
// by-ID read; it leaves the row silently when the read that would show it was
// whole and did not fail; anything else is a "+". These tests run the pivots
// through runtime.RunRelatedDef, the path of both lanes, and read the row's
// own deciders (FormatRelatedCount, IsRelatedActionable, RelatedEnter).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	mwaatypes "github.com/aws/aws-sdk-go-v2/service/mwaa/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/demo/fakes"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

var trefOpID atomic.Uint64

// trefWorld is one account: the demo clients behind a call log, and the
// target type's list as AWS answers it now.
type trefWorld struct {
	target  string
	clients *awsclient.ServiceClients
	inj     *t576Injector
	page    []resource.Resource
	cut     bool // page ends with a continuation token

	mu        sync.Mutex
	listErr   error
	listReads int
	regions   []string
}

// newTrefWorld lists target's demo rows whole. Every read of the list goes
// through the world, so a test sees how often and in which Region it is read.
func newTrefWorld(t *testing.T, target string) *trefWorld {
	t.Helper()
	w := &trefWorld{target: target, clients: refClients(), inj: &t576Injector{}}
	t576WrapClients(w.clients, w.inj)
	byType, _ := buildDemoTypeCache(t)
	for _, r := range byType[target] {
		if r.Fields[awsclient.DegradedFindingField] == "" {
			w.page = append(w.page, r)
		}
	}
	if len(w.page) < 2 {
		t.Fatalf("the demo account has %d readable %s rows, want at least 2", len(w.page), target)
	}
	resource.SetPaginatedForTest(target, func(_ context.Context, clients any, _ string) (resource.FetchResult, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.listReads++
		if c, ok := clients.(*awsclient.ServiceClients); ok && c != nil {
			w.regions = append(w.regions, c.Region)
		}
		if w.listErr != nil {
			return resource.FetchResult{}, w.listErr
		}
		return resource.FetchResult{Resources: slices.Clone(w.page), Pagination: w.pagination()}, nil
	})
	t.Cleanup(func() { resource.CleanupPaginatedForTest(target) })
	return w
}

func (w *trefWorld) pagination() *resource.PaginationMeta {
	if w.cut {
		return &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2", PageSize: len(w.page), TotalHint: -1}
	}
	return &resource.PaginationMeta{PageSize: len(w.page), TotalHint: len(w.page)}
}

func (w *trefWorld) reads() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.listReads
}

// without drops ids from the account's list.
func (w *trefWorld) without(ids ...string) {
	w.page = slices.DeleteFunc(slices.Clone(w.page), func(r resource.Resource) bool { return slices.Contains(ids, r.ID) })
}

// loaded is the session's cache after the target's list was opened: the page
// AWS answers now, less missing.
func (w *trefWorld) loaded(missing ...string) resource.ResourceCache {
	rows := slices.DeleteFunc(slices.Clone(w.page), func(r resource.Resource) bool { return slices.Contains(missing, r.ID) })
	return resource.ResourceCache{w.target: {Resources: rows, IsTruncated: w.cut, Pagination: w.pagination()}}
}

func (w *trefWorld) calls(op string) int {
	w.inj.mu.Lock()
	defer w.inj.mu.Unlock()
	n := 0
	for _, c := range w.inj.calls {
		if c.Op == op {
			n++
		}
	}
	return n
}

// trefRun opens src's detail and runs one of its pivots, as both lanes do.
func trefRun(clients *awsclient.ServiceClients, region string, src resource.Resource, def resource.RelatedDef, cache resource.ResourceCache) messages.RelatedCheckResult {
	keys := map[string]struct{}{}
	for k := range cache {
		keys[k] = struct{}{}
	}
	op := runtime.DetailOperation{
		ID: domain.Gen(1_000_000 + trefOpID.Add(1)), ResourceType: src.Type, Resource: src, Clients: clients, Region: region,
	}
	return runtime.RunRelatedDef(context.Background(), op, cache, keys, def)
}

func trefBadge(r resource.RelatedCheckResult) string {
	return resource.FormatRelatedCount(r.EffectiveState(), r.Count(), r.Truncated())
}

func trefActionable(r resource.RelatedCheckResult) bool {
	return resource.IsRelatedActionable(r.EffectiveState(), r.Count(), r.Truncated())
}

// trefReported is what the result hands to the flash and the "!" log.
func trefReported(m messages.RelatedCheckResult) error {
	return errors.Join(m.LazyAddError, m.Result.Err(), m.Result.Failure())
}

// trefWantRow asserts the row's badge and the rows Enter opens.
func trefWantRow(t *testing.T, m messages.RelatedCheckResult, badge string, ids ...string) {
	t.Helper()
	slices.Sort(ids)
	if got := trefBadge(m.Result); got != badge {
		t.Errorf("row reads %q, want %q (IDs %v, error %v)", got, badge, m.Result.ResourceIDs(), trefReported(m))
	}
	if got := sortedIDs(m.Result); !slices.Equal(got, ids) {
		t.Errorf("Enter opens %v, want %v", got, ids)
	}
}

// trefWantFailed asserts a row that found nothing because its read failed: it
// names no target, is a "(0+)" or the error state and never a (0), and the
// failure is reported.
func trefWantFailed(t *testing.T, m messages.RelatedCheckResult, failure error) {
	t.Helper()
	if badge := trefBadge(m.Result); badge != "(0+)" && m.Result.EffectiveState() != domain.RelatedError {
		t.Errorf("row reads %q (state %v), want (0+) or the error state", badge, m.Result.EffectiveState())
	}
	if ids := m.Result.ResourceIDs(); len(ids) != 0 {
		t.Errorf("row names %v, want nothing: no read showed it", ids)
	}
	trefWantReported(t, m, failure)
}

// trefWantReported asserts failure reaches the error log, raw or in the words
// a9s gives its cause.
func trefWantReported(t *testing.T, m messages.RelatedCheckResult, failure error) {
	t.Helper()
	err := trefReported(m)
	if err == nil || !errors.Is(err, failure) && !strings.Contains(err.Error(), awsclient.CauseOf(failure)) {
		t.Errorf("reported error = %v, want the failed read: %v", err, failure)
	}
}

// ─── sources ───────────────────────────────────────────────────────────────

func trefLambda(edit func(*lambdatypes.FunctionConfiguration)) resource.Resource {
	fn := lambdatypes.FunctionConfiguration{
		FunctionName: aws.String("acme-billing"),
		FunctionArn:  aws.String("arn:aws:lambda:us-east-1:123456789012:function:acme-billing"),
		Role:         aws.String("arn:aws:iam::123456789012:role/acme-billing-role"),
		Runtime:      lambdatypes.RuntimePython313,
	}
	edit(&fn)
	return resource.Resource{ID: "acme-billing", Name: "acme-billing", Type: "lambda", Fields: map[string]string{"function_name": "acme-billing"}, RawStruct: fn}
}

func trefQueueARN(name string) string { return "arn:aws:sqs:us-east-1:123456789012:" + name }
func trefRoleARN(name string) string  { return "arn:aws:iam::123456789012:role/" + name }
func trefGroupARN(name string) string {
	return "arn:aws:logs:us-east-1:123456789012:log-group:" + name + ":*"
}

func trefInstance(image string) resource.Resource {
	inst := ec2types.Instance{InstanceId: aws.String("i-0a1b2c3d4e5f6a7b8"), ImageId: aws.String(image),
		State: &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning}}
	return resource.Resource{ID: "i-0a1b2c3d4e5f6a7b8", Name: "acme-web-01", Type: "ec2", Fields: map[string]string{"state": "running"}, RawStruct: inst}
}

func trefCluster(group string) resource.Resource {
	return resource.Resource{ID: "acme-events", Name: "acme-events", Type: "msk", Fields: map[string]string{},
		RawStruct: kafkatypes.Cluster{ClusterName: aws.String("acme-events"), Provisioned: &kafkatypes.Provisioned{
			LoggingInfo: &kafkatypes.LoggingInfo{BrokerLogs: &kafkatypes.BrokerLogs{
				CloudWatchLogs: &kafkatypes.CloudWatchLogs{Enabled: aws.Bool(true), LogGroup: aws.String(group)},
			}},
		}}}
}

func trefAirflow(groups ...string) resource.Resource {
	env := mwaatypes.Environment{Name: aws.String("acme-airflow"), LoggingConfiguration: &mwaatypes.LoggingConfiguration{}}
	slots := []**mwaatypes.ModuleLoggingConfiguration{
		&env.LoggingConfiguration.DagProcessingLogs, &env.LoggingConfiguration.SchedulerLogs, &env.LoggingConfiguration.TaskLogs,
	}
	for i, g := range groups {
		*slots[i] = &mwaatypes.ModuleLoggingConfiguration{Enabled: aws.Bool(true), CloudWatchLogGroupArn: aws.String(trefGroupARN(g))}
	}
	return resource.Resource{ID: "acme-airflow", Name: "acme-airflow", Type: "mwaa", Fields: map[string]string{}, RawStruct: env}
}

func trefDatabase(roles ...string) resource.Resource {
	db := rdstypes.DBInstance{DBInstanceIdentifier: aws.String("acme-orders")}
	for _, r := range roles {
		db.AssociatedRoles = append(db.AssociatedRoles, rdstypes.DBInstanceRole{RoleArn: aws.String(r), Status: aws.String("ACTIVE")})
	}
	return resource.Resource{ID: "acme-orders", Name: "acme-orders", Type: "dbi", Fields: map[string]string{}, RawStruct: db}
}

// trefCase is one pivot whose source names one target; byID says the target's
// type has a by-ID read; its list decides when it has none.
type trefCase struct {
	name, target, gone string
	src                func(id string) resource.Resource
	byID               bool
	readsList          bool // the pivot reads the target's list when none is held
}

// blind reports whether no read shows the target's row: no list is held, the
// type has no by-ID read, and the pivot reads no list.
func (c trefCase) blind(list bool) bool { return !list && !c.byID && !c.readsList }

func (c trefCase) def(t *testing.T) resource.RelatedDef {
	return refRelatedDef(t, c.src(c.gone).Type, c.target)
}

func trefCases() []trefCase {
	return []trefCase{
		{name: "function names its role", target: "role", gone: "acme-billing-role", byID: true,
			src: func(id string) resource.Resource {
				return trefLambda(func(f *lambdatypes.FunctionConfiguration) { f.Role = aws.String(trefRoleARN(id)) })
			}},
		{name: "instance names its image", target: "ami", gone: "ami-0dead00000000beef", byID: true,
			src: func(id string) resource.Resource { return trefInstance(id) }},
		{name: "function names its dead-letter queue", target: "sqs", gone: "acme-billing-dlq", readsList: true,
			src: func(id string) resource.Resource {
				fn := trefLambda(func(f *lambdatypes.FunctionConfiguration) {
					f.DeadLetterConfig = &lambdatypes.DeadLetterConfig{TargetArn: aws.String(trefQueueARN(id))}
				})
				fn.Fields["dlq_target_arn"] = trefQueueARN(id)
				return fn
			}},
		{name: "snapshot names its volume", target: "ebs", gone: "vol-0dead00000000beef",
			src: func(id string) resource.Resource {
				return resource.Resource{ID: "snap-0a1b2c3d4e5f6a7b8", Name: "acme-data-backup", Type: "ebs-snap",
					Fields: map[string]string{"volume_id": id},
					RawStruct: ec2types.Snapshot{SnapshotId: aws.String("snap-0a1b2c3d4e5f6a7b8"), VolumeId: aws.String(id),
						State: ec2types.SnapshotStateCompleted, OwnerId: aws.String(refAccount)}}
			}},
		{name: "snapshot names its database", target: "dbi", gone: "acme-orders-old", readsList: true,
			src: func(id string) resource.Resource {
				return resource.Resource{ID: "acme-orders-final", Name: "acme-orders-final", Type: "dbi-snap", Fields: map[string]string{},
					RawStruct: rdstypes.DBSnapshot{DBSnapshotIdentifier: aws.String("acme-orders-final"), DBInstanceIdentifier: aws.String(id),
						SnapshotType: aws.String("manual"), Status: aws.String("available")}}
			}},
		{name: "cluster names its broker log group", target: "logs", gone: "/acme/events/broker", src: trefCluster},
	}
}

// eachTrefOrder runs fn for every case only accepts, with the target's list
// not loaded and with it loaded.
func eachTrefOrder(t *testing.T, only func(tc trefCase, list bool) bool, fn func(t *testing.T, tc trefCase, list bool)) {
	t.Helper()
	for _, tc := range trefCases() {
		for name, list := range map[string]bool{"list not loaded": false, "list loaded": true} {
			if only(tc, list) {
				t.Run(tc.target+"/"+tc.name+"/"+name, func(t *testing.T) { fn(t, tc, list) })
			}
		}
	}
}

func trefShown(tc trefCase, list bool) bool { return !tc.blind(list) }

func (w *trefWorld) cache(list bool, missing ...string) resource.ResourceCache {
	if list {
		return w.loaded(missing...)
	}
	return resource.ResourceCache{}
}

// ─── not-found and failed answers, as each service words them ──────────────

// trefByIDGone answers a by-ID read of a gone target as AWS does, and nil for
// any other call. An EC2 describe given several IDs fails whole and names the
// missing ones
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/errors-overview.html).
func trefByIDGone(gone func(id string) bool) func(service, op string, in any) error {
	ec2Missing := func(service, op, code, noun string, ids []string) error {
		missing := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !gone(id) })
		if len(missing) == 0 {
			return nil
		}
		return t576APIError(service, op, code, fmt.Sprintf("The %s '[%s]' does not exist", noun, strings.Join(missing, ", ")))
	}
	return func(service, op string, in any) error {
		switch in := in.(type) {
		case *iam.GetRoleInput:
			if gone(aws.ToString(in.RoleName)) {
				return t576APIError(service, op, "NoSuchEntity", "The role with name "+aws.ToString(in.RoleName)+" cannot be found.")
			}
		case *kms.DescribeKeyInput:
			if id := lastRefSegment(aws.ToString(in.KeyId)); gone(id) {
				return t576APIError(service, op, "NotFoundException", "Key 'arn:aws:kms:us-east-1:123456789012:key/"+id+"' does not exist")
			}
		case *ec2.DescribeImagesInput:
			return ec2Missing(service, op, "InvalidAMIID.NotFound", "image id", in.ImageIds)
		case *ec2.DescribeInstancesInput:
			return ec2Missing(service, op, "InvalidInstanceID.NotFound", "instance ID", in.InstanceIds)
		case *ec2.DescribeSnapshotsInput:
			return ec2Missing(service, op, "InvalidSnapshot.NotFound", "snapshot", in.SnapshotIds)
		case *ec2.DescribeNetworkInterfacesInput:
			return ec2Missing(service, op, "InvalidNetworkInterfaceID.NotFound", "networkInterface ID", in.NetworkInterfaceIds)
		}
		return nil
	}
}

func lastRefSegment(ref string) string {
	return ref[strings.LastIndex(ref, "/")+1:]
}

// fail refuses the read that would show the target, and returns the refusal.
func (w *trefWorld) fail(byID bool) error {
	if !byID {
		w.listErr = t576Denied("AWS", "List "+w.target)
		return w.listErr
	}
	op := map[string]string{"role": "GetRole", "ami": "DescribeImages"}[w.target]
	w.inj.fail = t576DenyOp(op)
	return t576Denied("AWS", op)
}

// deleted makes the by-ID read of id answer that it does not exist.
func (w *trefWorld) deleted(ids ...string) {
	w.inj.fail = trefByIDGone(func(id string) bool { return slices.Contains(ids, id) })
}

// ─── a target that is gone ─────────────────────────────────────────────────

// Nothing has a row for the target: a dimmed (0) Enter does not open, for
// every target type and whichever lists were loaded. That is an answer, not a
// failure, so nothing is reported, and a list the session holds is not read
// again for it.
func TestTrefGone_TargetWithoutARowInEitherLoadOrder(t *testing.T) {
	eachTrefOrder(t, trefShown, func(t *testing.T, tc trefCase, list bool) {
		w := newTrefWorld(t, tc.target)
		w.deleted(tc.gone)
		got := trefRun(w.clients, "", tc.src(tc.gone), tc.def(t), w.cache(list))
		trefWantRow(t, got, "(0)")
		if err := trefReported(got); err != nil {
			t.Errorf("reported %v, want nothing: every read answered", err)
		}
		if list && w.reads() != 0 {
			t.Errorf("the loaded %s list was read %d more time(s), want 0", tc.target, w.reads())
		}
	})
}

// The by-ID read answers for a target however little of its list was read.
func TestTrefGone_ByIDReadSettlesOverATruncatedList(t *testing.T) {
	w := newTrefWorld(t, "role")
	w.cut = true
	trefWantRow(t, trefRun(w.clients, "", trefTask("acme-retired-role"), refRelatedDef(t, "ecs-task", "role"), w.loaded()), "(0)")
}

// trefImage is an image built from snapshots, which EC2 describes by ID in one
// call.
func trefImage(snapshots ...string) resource.Resource {
	img := ec2types.Image{ImageId: aws.String("ami-0a1b2c3d4e5f6a7b8"), OwnerId: aws.String(refAccount), State: ec2types.ImageStateAvailable}
	for i, s := range snapshots {
		img.BlockDeviceMappings = append(img.BlockDeviceMappings, ec2types.BlockDeviceMapping{
			DeviceName: aws.String(fmt.Sprintf("/dev/sd%c", 'a'+i)), Ebs: &ec2types.EbsBlockDevice{SnapshotId: aws.String(s)},
		})
	}
	return resource.Resource{ID: "ami-0a1b2c3d4e5f6a7b8", Name: "acme-base", Type: "ami", Fields: map[string]string{}, RawStruct: img}
}

// One describe of several IDs names some as missing and may leave others out:
// "Recently deregistered images appear in the returned results for a short
// interval and then return empty results"
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeImages.html).
// Neither has a row, and no read failed.
func TestTrefMixed_Batch(t *testing.T) {
	const gone, omitted = "snap-0dead00000000beef", "snap-0quiet0000000beef"
	w := newTrefWorld(t, "ebs-snap")
	w.deleted(gone)
	w.clients = refClients()
	w.clients.EC2 = trefEC2{demo.NewServiceClients().EC2.(*fakes.EC2Fake)}
	t576WrapClients(w.clients, w.inj)
	held, def := w.page[0].ID, refRelatedDef(t, "ami", "ebs-snap")
	for _, tc := range []struct {
		want  string
		named []string
		ids   []string
	}{
		{"(0)", []string{gone, omitted}, nil},
		{"(1)", []string{gone, omitted, held}, []string{held}},
	} {
		got := trefRun(w.clients, "", trefImage(tc.named...), def, resource.ResourceCache{})
		trefWantRow(t, got, tc.want, tc.ids...)
		if err := trefReported(got); err != nil {
			t.Errorf("reported %v, want nothing", err)
		}
	}
}

// Control: a target the account holds is counted, and a list that already
// holds it is not read again.
func TestTrefControl_ExistingTargetIsCounted(t *testing.T) {
	eachTrefOrder(t, trefShown, func(t *testing.T, tc trefCase, list bool) {
		w := newTrefWorld(t, tc.target)
		id := w.page[0].ID
		got := trefRun(w.clients, "", tc.src(id), tc.def(t), w.cache(list))
		trefWantRow(t, got, "(1)", id)
		if err := trefReported(got); err != nil {
			t.Errorf("reported %v, want nothing", err)
		}
		if list && (w.reads() != 0 || w.calls("GetRole")+w.calls("DescribeImages") != 0) {
			t.Errorf("the loaded %s list holds %s and AWS was asked for it again", tc.target, id)
		}
	})
}

func trefTask(role string) resource.Resource {
	row := onceECSTaskRow()
	row.Type = "ecs-task"
	row.Fields["task_role"], row.Fields["execution_role"] = trefRoleARN(role), ""
	return row
}

// A caller refused iam:ListRoles and allowed iam:GetRole still learns whether
// the task's role is there.
func TestTrefExists_DeniedListDoesNotStopTheByIDRead(t *testing.T) {
	w := newTrefWorld(t, "role")
	w.listErr = t576APIError("IAM", "ListRoles", "AccessDenied", "not authorized to perform: iam:ListRoles")
	held, def := w.page[0].ID, refRelatedDef(t, "ecs-task", "role")
	trefWantRow(t, trefRun(w.clients, "", trefTask(held), def, resource.ResourceCache{}), "(1)", held)
}

// A state machine's role is in DescribeStateMachine's answer, not in its row.
func TestTrefGone_StateMachineRole(t *testing.T) {
	b := newRefBench(t)
	def := refRelatedDef(t, "sfn", "role")
	for _, src := range b.byType["sfn"] {
		src.Type = "sfn"
		ids := def.Checker(context.Background(), refClients(), src, b.cache).ResourceIDs()
		if len(ids) != 1 {
			continue
		}
		w := newTrefWorld(t, "role")
		w.without(ids[0])
		w.deleted(ids[0])
		trefWantRow(t, trefRun(w.clients, "", src, def, w.loaded()), "(0)")
		return
	}
	t.Fatal("no demo state machine names a role")
}

// The by-ID read shows a row the loaded list does not, and the session gets it.
// The task pivot reads the role list too, which may not rule the role out.
func TestTrefExists_RowOnlyTheByIDReadShowsIsCounted(t *testing.T) {
	cases := append(trefCases(), trefCase{name: "task names its role", target: "role", byID: true, src: trefTask})
	for _, tc := range cases {
		if !tc.byID {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			w := newTrefWorld(t, tc.target)
			id := w.page[0].ID
			got := trefRun(w.clients, "", tc.src(id), tc.def(t), w.loaded(id))
			trefWantRow(t, got, "(1)", id)
			if added := got.LazyAddedResources[tc.target]; !slices.ContainsFunc(added, func(r resource.Resource) bool { return r.ID == id }) {
				t.Errorf("the session gets %d %s row(s) from the by-ID read, want %s for Enter to open", len(added), tc.target, id)
			}
		})
	}
}

// ─── some gone, some present ───────────────────────────────────────────────

// The targets without a row leave the count and add no "+"; Enter opens the
// rest.
func TestTrefMixed_OnlyThePresentTargetsAreCounted(t *testing.T) {
	t.Run("by ID", func(t *testing.T) {
		w := newTrefWorld(t, "role")
		held := w.page[0].ID
		src := trefDatabase(trefRoleARN("acme-retired-role"), trefRoleARN(held))
		trefWantRow(t, trefRun(w.clients, "", src, refRelatedDef(t, "dbi", "role"), w.loaded()), "(1)", held)
	})
	t.Run("by list", func(t *testing.T) {
		w := newTrefWorld(t, "logs")
		held := w.page[0].ID
		trefWantRow(t, trefRun(w.clients, "", trefAirflow("/acme/retired", held), refRelatedDef(t, "mwaa", "logs"), w.loaded()), "(1)", held)
	})
}

// ─── nothing settles it ────────────────────────────────────────────────────

// The first page lacks the target, more pages follow, and there is no by-ID
// read: the target is a "+", never counted, in both load orders.
func TestTrefUnresolved_TruncatedListIsAPlus(t *testing.T) {
	eachTrefOrder(t, func(tc trefCase, _ bool) bool { return !tc.byID }, func(t *testing.T, tc trefCase, list bool) {
		w := newTrefWorld(t, tc.target)
		w.cut = true
		trefWantRow(t, trefRun(w.clients, "", tc.src(tc.gone), tc.def(t), w.cache(list)), "(0+)")
	})
}

// With no list held, no by-ID read and a pivot that reads no list, nothing
// shows whether the target has a row: a "+", and still no read is made.
func TestTrefUnresolved_NoListHeldIsAPlus(t *testing.T) {
	for _, tc := range trefCases() {
		if !tc.blind(false) {
			continue
		}
		t.Run(tc.target+"/"+tc.name, func(t *testing.T) {
			w := newTrefWorld(t, tc.target)
			for _, id := range []string{tc.gone, w.page[0].ID} {
				trefWantRow(t, trefRun(w.clients, "", tc.src(id), tc.def(t), resource.ResourceCache{}), "(0+)")
			}
			if w.reads() != 0 {
				t.Errorf("the %s list was read %d time(s), want 0", tc.target, w.reads())
			}
		})
	}
}

// A refused read shows no row and rules none out.
func TestTrefUnresolved_FailedReadIsNeverZero(t *testing.T) {
	for _, tc := range trefCases() {
		if tc.blind(false) {
			continue
		}
		t.Run(tc.target+"/"+tc.name, func(t *testing.T) {
			w := newTrefWorld(t, tc.target)
			failure := w.fail(tc.byID)
			trefWantFailed(t, trefRun(w.clients, "", tc.src(tc.gone), tc.def(t), resource.ResourceCache{}), failure)
		})
	}
}

// Roles are read one by one: a throttled read beside a row is a "+", and
// beside a role that has none it is still no (0). Either way it is reported.
func TestTrefUnresolved_FailedReadBesideAnAnswer(t *testing.T) {
	w := newTrefWorld(t, "role")
	throttled := t576APIError("IAM", "GetRole", "Throttling", "Rate exceeded")
	w.inj.fail = func(_, _ string, in any) error {
		if r, ok := in.(*iam.GetRoleInput); ok && aws.ToString(r.RoleName) == "acme-busy-role" {
			return throttled
		}
		return nil
	}
	held, def := w.page[0].ID, refRelatedDef(t, "dbi", "role")
	beside := func(role string) messages.RelatedCheckResult {
		return trefRun(w.clients, "", trefDatabase(trefRoleARN(role), trefRoleARN("acme-busy-role")), def, w.loaded())
	}
	t.Run("a row", func(t *testing.T) {
		got := beside(held)
		trefWantRow(t, got, "(1+)", held)
		trefWantReported(t, got, throttled)
	})
	t.Run("no row", func(t *testing.T) { trefWantFailed(t, beside("acme-retired-role"), throttled) })
}

// A function names an EFS access point, and the file system's row says which
// are its own. With that read refused the list is whole and still does not
// say whose the access point is.
func TestTrefUnresolved_FileSystemListWithoutItsAccessPoints(t *testing.T) {
	src := trefLambda(func(f *lambdatypes.FunctionConfiguration) {
		f.FileSystemConfigs = []lambdatypes.FileSystemConfig{{
			Arn:            aws.String("arn:aws:elasticfilesystem:us-east-1:123456789012:access-point/fsap-0dead00000000beef"),
			LocalMountPath: aws.String("/mnt/data"),
		}}
	})
	clients, inj := refClients(), &t576Injector{fail: t576DenyOp("DescribeAccessPoints")}
	t576WrapClients(clients, inj)
	page, err := resource.GetPaginatedFetcher("efs")(context.Background(), clients, "")
	if err == nil || len(page.Resources) == 0 {
		t.Fatalf("efs list = %d rows, error %v; want its rows beside the refused read", len(page.Resources), err)
	}
	loaded := resource.ResourceCache{"efs": {Resources: page.Resources, Pagination: page.Pagination}}
	trefWantRow(t, trefRun(clients, "", src, refRelatedDef(t, "lambda", "efs"), loaded), "(0+)")
}

// DescribeKey is not a pure read for a predefined AWS alias with no key ID:
// KMS then associates the alias with an AWS managed key
// (https://docs.aws.amazon.com/kms/latest/APIReference/API_DescribeKey.html).
// a9s only reads, so it never asks about one.
func TestTrefKMS_PredefinedAliasIsNeverDescribed(t *testing.T) {
	for _, alias := range []string{"alias/aws/sqs", "arn:aws:kms:us-east-1:123456789012:alias/aws/sqs"} {
		w := newTrefWorld(t, "kms")
		queue := resource.Resource{ID: "acme-ingest", Name: "acme-ingest", Type: "sqs", Fields: map[string]string{"kms_key_id": alias}}
		trefRun(w.clients, "", queue, refRelatedDef(t, "sqs", "kms"), w.loaded())
		for _, c := range w.inj.calls {
			if in, ok := c.In.(*kms.DescribeKeyInput); ok && strings.Contains(aws.ToString(in.KeyId), "alias/aws/") {
				t.Errorf("DescribeKey was called for %s", aws.ToString(in.KeyId))
			}
		}
	}
}

// The list a (0+) row opens matches each further page by itself: a page
// without the target proves nothing, a page with it shows the row, and
// neither asks AWS anything.
func TestTrefReapply_PageIsMatchedWithoutACall(t *testing.T) {
	w := newTrefWorld(t, "ebs")
	held := w.page[0]
	c := newBlessedController(t, t567Core(t, w.clients))
	c.Apply(app.Action{Kind: app.ActionCommand, Arg: "ebs"})
	snapshot := resource.Resource{ID: "snap-0a1b2c3d4e5f6a7b8", Type: "ebs-snap", Fields: map[string]string{"volume_id": held.ID}}
	c.PatchListReapplyChecker(refRelatedDef(t, "ebs-snap", "ebs").Checker, snapshot)
	calls, reads := len(w.inj.calls), w.reads()

	more := &resource.PaginationMeta{IsTruncated: true, NextToken: "page-2"}
	handlePage(c, messages.ResourcesLoaded{ResourceType: "ebs", Resources: w.page[1:2], Pagination: more, Provenance: messages.FetchProvenanceCanonicalList})
	if rows := c.Snapshot().Body.List.Rows; len(rows) != 0 {
		t.Errorf("a page without the target shows %d row(s), want 0", len(rows))
	}
	handlePage(c, messages.ResourcesLoaded{ResourceType: "ebs", Resources: []resource.Resource{held}, Append: true, Provenance: messages.FetchProvenanceCanonicalList})
	if rows := c.Snapshot().Body.List.Rows; len(rows) != 1 || rows[0].ResourceID != held.ID {
		t.Errorf("the page with the target shows %d row(s), want %s alone", len(rows), held.ID)
	}
	if len(w.inj.calls) != calls || w.reads() != reads {
		t.Error("matching two pages asked AWS, want no call")
	}
}

// ─── another account ───────────────────────────────────────────────────────

// A reference to another account's resource is no row and keeps its "+",
// alone, or beside targets of this account that have a row or none.
func TestTrefForeign_ReferenceKeepsItsPlus(t *testing.T) {
	const foreign = "arn:aws:iam::210987654321:role/acme-partner-role"
	w := newTrefWorld(t, "role")
	held, def := w.page[0].ID, refRelatedDef(t, "dbi", "role")
	run := func(refs ...string) messages.RelatedCheckResult {
		return trefRun(w.clients, "", trefDatabase(refs...), def, w.loaded())
	}
	t.Run("control: alone", func(t *testing.T) { trefWantRow(t, run(foreign), "(0+)") })
	t.Run("beside one present and one gone", func(t *testing.T) {
		trefWantRow(t, run(foreign, trefRoleARN("acme-retired-role"), trefRoleARN(held)), "(1+)", held)
	})
}

// trefAttachedEC2 is a transit gateway whose one VPC attachment belongs to
// another account.
type trefAttachedEC2 struct{ awsclient.EC2API }

func (trefAttachedEC2) DescribeTransitGatewayVpcAttachments(context.Context, *ec2.DescribeTransitGatewayVpcAttachmentsInput, ...func(*ec2.Options)) (*ec2.DescribeTransitGatewayVpcAttachmentsOutput, error) {
	return &ec2.DescribeTransitGatewayVpcAttachmentsOutput{TransitGatewayVpcAttachments: []ec2types.TransitGatewayVpcAttachment{{
		TransitGatewayId: aws.String("tgw-0a1b2c3d4e5f6a7b8"), VpcId: aws.String("vpc-0partner00000000a"),
		VpcOwnerId: aws.String(refForeignAccount), State: ec2types.TransitGatewayAttachmentStateAvailable,
	}}}, nil
}

// An attachment names its VPC by a bare ID and that VPC's account beside it,
// VpcOwnerId
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_TransitGatewayVpcAttachment.html):
// this account's VPC list lacks another account's VPC and does not rule it out.
func TestTrefForeign_AttachedVPCOfAnotherAccountIsNotGone(t *testing.T) {
	w := newTrefWorld(t, "vpc")
	w.clients.EC2 = trefAttachedEC2{w.clients.EC2}
	tgw := resource.Resource{ID: "tgw-0a1b2c3d4e5f6a7b8", Name: "acme-hub", Type: "tgw", Fields: map[string]string{},
		RawStruct: ec2types.TransitGateway{TransitGatewayId: aws.String("tgw-0a1b2c3d4e5f6a7b8"), OwnerId: aws.String(refAccount)}}
	got := trefRun(w.clients, "", tgw, refRelatedDef(t, "tgw", "vpc"), w.loaded())
	if !trefActionable(got.Result) {
		t.Errorf("row reads %q, a dead end; want it open", trefBadge(got.Result))
	}
}

// ─── another Region ────────────────────────────────────────────────────────

// trefRegions is a session in us-east-1 whose list of target holds id, and an
// eu-west-1 whose account answers through the same world without it.
func trefRegions(t *testing.T, target string) (w *trefWorld, home, away *awsclient.ServiceClients) {
	t.Helper()
	w = newTrefWorld(t, target)
	home = newRegionWorld().clients(refRegion)
	store := session.NewIdentityStore()
	store.Set(refAccount, nil)
	home.SetIdentityStore(store)
	away = home.InRegion("eu-west-1")
	home.EC2, away.EC2 = w.clients.EC2, w.clients.EC2
	return w, home, away
}

// An instance opened from a list of another Region is settled there: the
// session's lists and by-ID reads speak for the session's Region only, and
// nothing read there enters them.
func TestTrefRegion_DetailOfAnotherRegionIsSettledThere(t *testing.T) {
	for _, tc := range trefCases() {
		if tc.target != "ami" {
			continue
		}
		for _, exists := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/exists there %v", tc.target, exists), func(t *testing.T) {
				w, _, away := trefRegions(t, tc.target)
				row := w.page[0]
				sessionList := w.loaded()
				want, ids := "(1)", []string{row.ID}
				if exists {
					sessionList = w.loaded(row.ID)
				} else {
					w.without(row.ID)
					w.deleted(row.ID)
					want, ids = "(0)", nil
				}
				got := trefRun(away, "eu-west-1", tc.src(row.ID), tc.def(t), sessionList)
				trefWantRow(t, got, want, ids...)
				if err := trefReported(got); err != nil {
					t.Errorf("reported %v, want nothing", err)
				}
				if len(got.CachedPages) > 0 || len(got.LazyAddedResources) > 0 {
					t.Errorf("rows of eu-west-1 enter the session's lists: pages %d, rows %d", len(got.CachedPages), len(got.LazyAddedResources))
				}
				for _, r := range w.regions {
					if r != "eu-west-1" {
						t.Errorf("the %s list was read in %s, want eu-west-1", tc.target, r)
					}
				}
			})
		}
	}
}

// A trail's log group is in the trail's home Region, whichever Region the
// session reads: it is settled there.
func TestTrefRegion_TargetElsewhereIsSettledThere(t *testing.T) {
	for _, exists := range []bool{false, true} {
		t.Run(fmt.Sprintf("exists there %v", exists), func(t *testing.T) {
			w, home, _ := trefRegions(t, "logs")
			group := w.page[0].ID
			trail := resource.Resource{ID: "acme-org-trail", Name: "acme-org-trail", Type: "trail", Fields: map[string]string{},
				RawStruct: cloudtrailtypes.Trail{Name: aws.String("acme-org-trail"), HomeRegion: aws.String("eu-west-1"), IsMultiRegionTrail: aws.Bool(true),
					TrailARN:                  aws.String("arn:aws:cloudtrail:eu-west-1:123456789012:trail/acme-org-trail"),
					CloudWatchLogsLogGroupArn: aws.String("arn:aws:logs:eu-west-1:123456789012:log-group:" + group + ":*")}}
			sessionList := w.loaded()
			want, ids := "(1)", []string{group}
			if exists {
				sessionList = w.loaded(group)
			} else {
				w.without(group)
				want, ids = "(0)", nil
			}
			got := trefRun(home, "", trail, refRelatedDef(t, "trail", "logs"), sessionList)
			trefWantRow(t, got, want, ids...)
			if len(got.CachedPages) > 0 || len(got.LazyAddedResources) > 0 {
				t.Errorf("rows of eu-west-1 enter the session's lists: pages %d, rows %d", len(got.CachedPages), len(got.LazyAddedResources))
			}
			for _, r := range w.regions {
				if r != "eu-west-1" {
					t.Errorf("the log group list was read in %s, want eu-west-1", r)
				}
			}
		})
	}
}

// trefTwoStores is a cross-Region pipeline: one artifact store, and one key,
// per Region.
type trefTwoStores struct {
	awsclient.CodePipelineAPI
	keys map[string]string
}

func (f trefTwoStores) GetPipeline(_ context.Context, in *codepipeline.GetPipelineInput, _ ...func(*codepipeline.Options)) (*codepipeline.GetPipelineOutput, error) {
	p := &cptypes.PipelineDeclaration{Name: in.Name, RoleArn: aws.String(trefRoleARN("acme-pipeline")), ArtifactStores: map[string]cptypes.ArtifactStore{}}
	for region, key := range f.keys {
		p.ArtifactStores[region] = cptypes.ArtifactStore{Type: cptypes.ArtifactStoreTypeS3, Location: aws.String("acme-artifacts-" + region),
			EncryptionKey: &cptypes.EncryptionKey{Type: cptypes.EncryptionKeyTypeKms, Id: aws.String("arn:aws:kms:" + region + ":123456789012:key/" + key)}}
	}
	return &codepipeline.GetPipelineOutput{Pipeline: p}, nil
}

// A row drills into one Region, and it is one that holds a target: a key
// deleted in the first Region does not hide the one that exists in the second,
// and adds no "+" to it.
func TestTrefRegion_GoneInTheFirstRegionPresentInTheSecond(t *testing.T) {
	const gone, goneToo = "0dead000-0000-4000-8000-00000000beef", "1dead000-0000-4000-8000-00000000beef"
	for _, tc := range []struct {
		name, home, away, want, region string
	}{
		{"gone here, present there", gone, "held", "(1)", "eu-west-1"},
		{"gone in both", gone, goneToo, "(0)", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, home, away := trefRegions(t, "kms")
			w.deleted(gone, goneToo)
			home.KMS, away.KMS = w.clients.KMS, w.clients.KMS
			held := w.page[0].ID
			var ids []string
			key := func(id string) string {
				if id == "held" {
					ids = []string{held}
					return held
				}
				return id
			}
			home.CodePipeline = trefTwoStores{home.CodePipeline, map[string]string{refRegion: key(tc.home), "eu-west-1": key(tc.away)}}
			src := resource.Resource{ID: "acme-release", Name: "acme-release", Type: "pipeline", Fields: map[string]string{}}
			got := trefRun(home, "", src, refRelatedDef(t, "pipeline", "kms"), resource.ResourceCache{})
			trefWantRow(t, got, tc.want, ids...)
			if len(ids) > 0 && got.Result.Region() != tc.region {
				t.Errorf("Enter opens Region %q, want %q", got.Result.Region(), tc.region)
			}
		})
	}
}

// Control: an event names its targets, and opening it reads none of them,
// whether their lists are loaded, loaded without them, or not loaded.
func TestTrefControl_EventPivotsMakeNoRead(t *testing.T) {
	byType, whole := buildDemoTypeCache(t)
	emptied := resource.ResourceCache{}
	for k := range whole {
		emptied[k] = resource.ResourceCacheEntry{Resources: []resource.Resource{}}
	}
	clients, inj := refClients(), &t576Injector{}
	t576WrapClients(clients, inj)
	named := 0
	for name, cache := range map[string]resource.ResourceCache{"not loaded": {}, "loaded": whole, "loaded without them": emptied} {
		for _, def := range resource.GetRelated("ct-events") {
			for _, event := range byType["ct-events"] {
				event.Type = "ct-events"
				answer := def.Checker(context.Background(), clients, event, cache)
				got := trefRun(clients, "", event, def, cache)
				if trefBadge(got.Result) != trefBadge(answer) || !slices.Equal(sortedIDs(got.Result), sortedIDs(answer)) {
					t.Errorf("lists %s: %s → %s reads %q %v, want the event's own %q %v", name, event.ID, def.DisplayName,
						trefBadge(got.Result), sortedIDs(got.Result), trefBadge(answer), sortedIDs(answer))
				}
				named += len(answer.ResourceIDs())
			}
		}
	}
	if len(inj.calls) > 0 {
		t.Errorf("event pivots make %d call(s), first %s", len(inj.calls), inj.calls[0].Op)
	}
	if named == 0 {
		t.Fatal("no demo event names a target; the control reads nothing")
	}
}

// ─── demo ──────────────────────────────────────────────────────────────────

// The demo shows the rule: a snapshot whose volume was deleted, and a function
// whose role was deleted.
func TestTrefDemo_GoneTargetsReadDimmedZero(t *testing.T) {
	for _, tc := range []struct{ source, id, target, row string }{
		{"ebs-snap", "snap-orphan00000000c", "ebs", "EBS Volume"},
		{"lambda", "acme-legacy-report", "role", "IAM Roles"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			b := newRefBench(t)
			src := t567Typed(b.row(t, tc.source, tc.id), tc.source)
			got := trefRun(refClients(), "", src, refRelatedDef(t, tc.source, tc.target), resource.ResourceCache{tc.target: b.cache[tc.target]})
			blocks, rendered := renderRelatedPanel(t, src, map[string]resource.RelatedCheckResult{tc.row: got.Result})
			assertRelatedRow(t, blocks, rendered, tc.row, "(0)", false)
		})
	}
}
