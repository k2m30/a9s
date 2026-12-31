package unit_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	unit "github.com/k2m30/a9s/v3/tests/unit"
)

// t7aGenericSentence is the Attention sentence that names no cause; a row
// whose cause is known must say which one instead.
const t7aGenericSentence = "a cap or an API error"

func (a *t6App) attention(t *testing.T, id string) []string {
	t.Helper()
	row, ok := a.storedRow(id)
	if !ok {
		t.Fatalf("%s %s is not in the row store", a.short, id)
	}
	a.c.ApplyIntents([]runtime.UIIntent{runtime.PushScreen{
		ID:      runtime.ScreenDetail,
		Context: runtime.ScreenContext{ResourceType: a.short, ResourceID: id},
	}})
	a.c.EnsureDetailState(row, a.short)
	entries := topAttentionEntries(t, a.c)
	a.c.Apply(app.Action{Kind: app.ActionBack})
	return entries
}

func (a *t6App) storedRow(id string) (resource.Resource, bool) {
	rows, _ := a.core.ProbeResources(a.short)
	for _, r := range rows {
		if r.ID == id {
			return r, true
		}
	}
	return resource.Resource{}, false
}

func (a *t6App) listRow(id string) (resource.Resource, bool) {
	for _, r := range a.c.GetListAllResources() {
		if r.ID == id {
			return r, true
		}
	}
	return resource.Resource{}, false
}

func t7aWave2(code domain.FindingCode, short string) domain.Finding {
	return domain.Finding{Code: code, Phrase: catalog.Phrase(code), Detail: catalog.Detail(code), Severity: catalog.Severity(code), Source: "wave2:" + short}
}

func t7aHas(fs []domain.Finding, code domain.FindingCode) bool {
	return slices.ContainsFunc(fs, func(f domain.Finding) bool { return f.Code == code })
}

// A Lambda whose GetFunction answers Active carries no pending finding, even
// when an earlier answer raised one and ListFunctionUrlConfigs is refused on
// the same row: the lifecycle read answered for itself. The
// function-URL finding, which the refused read decides, stays as it was, and
// the row's not-inspected cause names the refused call and no other.
func TestT7a_LambdaAnsweredStateClearsBesideARefusedURLRead(t *testing.T) {
	td := resource.FindResourceType("lambda")
	if td == nil {
		t.Fatal("lambda not registered")
	}
	demoRows, ok := unit.DrainFixtures(t, *td, demo.NewServiceClients())
	if !ok || len(demoRows) < 2 {
		t.Fatalf("lambda: %d demo rows", len(demoRows))
	}
	clean := t6NewApp(t, "lambda", demo.NewServiceClients(), demoRows, nil, false)
	ev := clean.wave2(t)
	var target, neighbour string
	for _, r := range demoRows {
		if ev.FieldUpdates[r.ID]["state"] != "Active" || len(ev.Findings[r.ID]) != 0 {
			continue
		}
		if target == "" {
			target = r.ID
		} else if neighbour == "" {
			neighbour = r.ID
		}
	}
	if target == "" || neighbour == "" {
		t.Fatal("the demo lambda list has fewer than two Active functions with no Wave 2 finding")
	}

	pending := t7aWave2(awsclient.CodeLambdaStatePending, "lambda")
	urlPublic := t7aWave2("lambda.function-url-public", "lambda")
	rows := slices.Clone(demoRows)
	for i := range rows {
		if rows[i].ID == target {
			rows[i].Findings = append(slices.Clone(rows[i].Findings), pending, urlPublic)
		}
	}
	clients := demo.NewServiceClients()
	t576WrapClients(clients, &t576Injector{fail: t576DenyOp("ListFunctionUrlConfigs")})
	a := t6NewApp(t, "lambda", clients, rows, nil, true)
	a.wave2(t)

	stored, _ := a.storedRow(target)
	listed, _ := a.listRow(target)
	for surface, r := range map[string]resource.Resource{"row store": stored, "list": listed} {
		if t7aHas(r.Findings, pending.Code) {
			t.Errorf("%s: %s still carries %s after GetFunction answered Active", surface, target, pending.Code)
		}
		if !t7aHas(r.Findings, urlPublic.Code) {
			t.Errorf("%s: %s lost %s, which only the refused ListFunctionUrlConfigs read can decide", surface, target, urlPublic.Code)
		}
	}
	if got := a.statusCell(t, target); got == pending.Phrase {
		t.Errorf("%s Status cell = %q after GetFunction answered Active", target, got)
	}

	joined := strings.Join(a.attention(t, target), " ")
	if !strings.Contains(joined, "ListFunctionUrlConfigs") {
		t.Errorf("%s Attention block names no refused ListFunctionUrlConfigs: %s", target, joined)
	}
	for _, answered := range []string{"GetFunction", "GetPolicy"} {
		if strings.Contains(joined, answered) {
			t.Errorf("%s Attention block names %s, which answered: %s", target, answered, joined)
		}
	}
	if strings.Contains(joined, t7aGenericSentence) {
		t.Errorf("%s Attention block gives the generic cause instead of the refused call: %s", target, joined)
	}
	if t7aHas(func() []domain.Finding { r, _ := a.storedRow(neighbour); return r.Findings }(), pending.Code) {
		t.Errorf("neighbour %s gained %s", neighbour, pending.Code)
	}
}

type t7aEC2 struct {
	awsclient.EC2API
	mu           sync.Mutex
	instances    []ec2types.Instance
	statusDenied bool
	statusCalls  [][]string
	attrCalls    []string
}

func (f *t7aEC2) DescribeInstances(_ context.Context, _ *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{
		ReservationId: aws.String("r-0a1b2c3d4e5f60718"),
		OwnerId:       aws.String("123456789012"),
		Instances:     f.instances,
	}}}, nil
}

func (f *t7aEC2) DescribeInstanceStatus(_ context.Context, in *ec2.DescribeInstanceStatusInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceStatusOutput, error) {
	f.mu.Lock()
	f.statusCalls = append(f.statusCalls, slices.Clone(in.InstanceIds))
	denied := f.statusDenied
	f.mu.Unlock()
	if denied {
		return nil, t576Denied("EC2", "DescribeInstanceStatus")
	}
	out := &ec2.DescribeInstanceStatusOutput{}
	for _, inst := range f.instances {
		id := aws.ToString(inst.InstanceId)
		if len(in.InstanceIds) > 0 && !slices.Contains(in.InstanceIds, id) {
			continue
		}
		out.InstanceStatuses = append(out.InstanceStatuses, ec2types.InstanceStatus{
			InstanceId:       inst.InstanceId,
			AvailabilityZone: aws.String("us-east-1a"),
			InstanceState:    &ec2types.InstanceState{Code: aws.Int32(16), Name: ec2types.InstanceStateNameRunning},
			InstanceStatus:   &ec2types.InstanceStatusSummary{Status: ec2types.SummaryStatusOk},
			SystemStatus:     &ec2types.InstanceStatusSummary{Status: ec2types.SummaryStatusOk},
		})
	}
	return out, nil
}

func (f *t7aEC2) DescribeInstanceAttribute(_ context.Context, in *ec2.DescribeInstanceAttributeInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstanceAttributeOutput, error) {
	f.mu.Lock()
	f.attrCalls = append(f.attrCalls, aws.ToString(in.InstanceId))
	f.mu.Unlock()
	script := base64.StdEncoding.EncodeToString([]byte("#!/bin/bash\nyum -y update\nsystemctl enable --now nginx\n"))
	return &ec2.DescribeInstanceAttributeOutput{InstanceId: in.InstanceId, UserData: &ec2types.AttributeValue{Value: aws.String(script)}}, nil
}

func (f *t7aEC2) resetCalls() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusCalls, f.attrCalls = nil, nil
}

// t7aEC2Fleet's instances have no public address, so the internet-exposure
// join reads nothing and the sweep's reads are the status walk and user data.
func t7aEC2Fleet(n int) *t7aEC2 {
	f := &t7aEC2{}
	launched := time.Date(2026, 9, 1, 8, 0, 0, 0, time.UTC)
	for i := range n {
		id := fmt.Sprintf("i-0a7a%013d", i)
		f.instances = append(f.instances, ec2types.Instance{
			InstanceId:       aws.String(id),
			ImageId:          aws.String("ami-0abcdef1234567890"),
			InstanceType:     ec2types.InstanceTypeT3Micro,
			State:            &ec2types.InstanceState{Code: aws.Int32(16), Name: ec2types.InstanceStateNameRunning},
			LaunchTime:       aws.Time(launched),
			PrivateIpAddress: aws.String(fmt.Sprintf("10.0.%d.%d", i/250, i%250+4)),
			SubnetId:         aws.String("subnet-0a1b2c3d4e5f60718"),
			VpcId:            aws.String("vpc-0a1b2c3d4e5f60718"),
			Placement:        &ec2types.Placement{AvailabilityZone: aws.String("us-east-1a")},
			Tags:             []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(fmt.Sprintf("acme-worker-%03d", i))}},
		})
	}
	return f
}

var t7aNoSGOrRTB = resource.ResourceCache{
	"sg":  {Resources: []resource.Resource{}},
	"rtb": {Resources: []resource.Resource{}},
}

func t7aEC2App(t *testing.T, fake *t7aEC2) (*t6App, []resource.Resource) {
	t.Helper()
	clients := &awsclient.ServiceClients{EC2: fake}
	page, err := unit.BindPage("ec2")(awsclient.FetchEC2InstancesPage(context.Background(), fake, ""))
	// A refused status read leaves the rows and is the page's error.
	if (err != nil) != fake.statusDenied || len(page.Resources) != len(fake.instances) {
		t.Fatalf("ec2 fetch: %d rows, err %v; want %d", len(page.Resources), err, len(fake.instances))
	}
	fake.resetCalls()
	return t6NewApp(t, "ec2", clients, page.Resources, t7aNoSGOrRTB, true), page.Resources
}

// With DescribeInstanceStatus refused and more instances than the inspection
// cap, every instance names the refused call; the instances past the cap also
// name the cap, for the per-row reads it stopped. A cap never stands in for a
// denial, and a denial never stands in for the cap.
func TestT7a_EC2CapNeverHidesTheStatusDenial(t *testing.T) {
	fake := t7aEC2Fleet(awsclient.EnrichmentCap + 10)
	fake.statusDenied = true
	a, rows := t7aEC2App(t, fake)
	a.wave2(t)

	for _, i := range []int{0, awsclient.EnrichmentCap - 1} {
		joined := strings.Join(a.attention(t, rows[i].ID), " ")
		if !strings.Contains(joined, "DescribeInstanceStatus") {
			t.Errorf("row %d (%s), inside the cap: Attention names no refused DescribeInstanceStatus: %s", i+1, rows[i].ID, joined)
		}
		if strings.Contains(joined, awsclient.CheckCap) {
			t.Errorf("row %d (%s), inside the cap: Attention names the cap: %s", i+1, rows[i].ID, joined)
		}
		if strings.Contains(joined, t7aGenericSentence) {
			t.Errorf("row %d (%s): Attention gives the generic cause: %s", i+1, rows[i].ID, joined)
		}
	}
	for _, i := range []int{awsclient.EnrichmentCap, len(rows) - 1} {
		joined := strings.Join(a.attention(t, rows[i].ID), " ")
		if !strings.Contains(joined, "DescribeInstanceStatus") {
			t.Errorf("row %d (%s), past the cap: Attention names no refused DescribeInstanceStatus, the cap hid the denial: %s", i+1, rows[i].ID, joined)
		}
		if !strings.Contains(joined, awsclient.CheckCap) {
			t.Errorf("row %d (%s), past the cap: Attention does not name the cap that stopped its user-data read: %s", i+1, rows[i].ID, joined)
		}
	}
}

// Opening the detail of an instance past the cap runs the reads the cap
// stopped for that instance alone. The status read answered every instance
// in the sweep, so the account is not walked again for one row.
func TestT7a_EC2CappedRowDetailReadsOnlyThatRow(t *testing.T) {
	fake := t7aEC2Fleet(awsclient.EnrichmentCap + 10)
	a, rows := t7aEC2App(t, fake)
	a.wave2(t)
	capped := rows[awsclient.EnrichmentCap+3]
	if joined := strings.Join(a.attention(t, capped.ID), " "); !strings.Contains(joined, awsclient.CheckCap) {
		t.Fatalf("precondition: %s past the cap reads %s, want the cap", capped.ID, joined)
	}
	stored, _ := a.storedRow(capped.ID)
	fake.resetCalls()

	if ran := openDetailWithWorkload(t, a.c, a.core, stored); ran != 1 {
		t.Fatalf("opening the capped row's detail ran %d on-demand checks, want 1", ran)
	}
	fake.mu.Lock()
	statusCalls, attrCalls := slices.Clone(fake.statusCalls), slices.Clone(fake.attrCalls)
	fake.mu.Unlock()
	for _, ids := range statusCalls {
		if !slices.Equal(ids, []string{capped.ID}) {
			t.Errorf("the on-demand check called DescribeInstanceStatus with InstanceIds %v, want none or exactly [%s]", ids, capped.ID)
		}
	}
	if !slices.Equal(attrCalls, []string{capped.ID}) {
		t.Errorf("the on-demand check read user data for %v, want exactly [%s]", attrCalls, capped.ID)
	}
	if entries := topAttentionEntries(t, a.c); strings.Contains(strings.Join(entries, " "), domain.NotInspectedPhrase) {
		t.Errorf("after its on-demand check the row still reads not inspected: %v", entries)
	}
	if joined := strings.Join(a.attention(t, rows[awsclient.EnrichmentCap+4].ID), " "); !strings.Contains(joined, awsclient.CheckCap) {
		t.Errorf("another capped row lost its cap mark to this row's answer: %s", joined)
	}
}

type t7aRDS struct {
	awsclient.RDSAPI
	mu          sync.Mutex
	instances   []rdstypes.DBInstance
	engineCalls int
}

func (f *t7aRDS) DescribeDBInstances(_ context.Context, _ *rds.DescribeDBInstancesInput, _ ...func(*rds.Options)) (*rds.DescribeDBInstancesOutput, error) {
	return &rds.DescribeDBInstancesOutput{DBInstances: f.instances}, nil
}

func (f *t7aRDS) DescribePendingMaintenanceActions(_ context.Context, _ *rds.DescribePendingMaintenanceActionsInput, _ ...func(*rds.Options)) (*rds.DescribePendingMaintenanceActionsOutput, error) {
	return &rds.DescribePendingMaintenanceActionsOutput{}, nil
}

func (f *t7aRDS) DescribeDBEngineVersions(_ context.Context, _ *rds.DescribeDBEngineVersionsInput, _ ...func(*rds.Options)) (*rds.DescribeDBEngineVersionsOutput, error) {
	f.mu.Lock()
	f.engineCalls++
	f.mu.Unlock()
	return nil, t576Denied("RDS", "DescribeDBEngineVersions")
}

func (f *t7aRDS) ListTagsForResource(_ context.Context, _ *rds.ListTagsForResourceInput, _ ...func(*rds.Options)) (*rds.ListTagsForResourceOutput, error) {
	return &rds.ListTagsForResourceOutput{}, nil
}

// Fifty instances on one engine version share one DescribeDBEngineVersions
// answer, so a refusal of that read is one refused call in the pass, and
// every one of the fifty rows names it.
func TestT7a_DBIRefusedEngineVersionReadIsMadeOnce(t *testing.T) {
	fake := &t7aRDS{}
	for i := range awsclient.EnrichmentCap {
		id := fmt.Sprintf("acme-orders-db-%02d", i)
		fake.instances = append(fake.instances, rdstypes.DBInstance{
			DBInstanceIdentifier:             aws.String(id),
			DBInstanceArn:                    aws.String("arn:aws:rds:us-east-1:123456789012:db:" + id),
			DBInstanceStatus:                 aws.String("available"),
			Engine:                           aws.String("postgres"),
			EngineVersion:                    aws.String("16.3"),
			DBInstanceClass:                  aws.String("db.t4g.medium"),
			MultiAZ:                          aws.Bool(true),
			AutoMinorVersionUpgrade:          aws.Bool(true),
			IAMDatabaseAuthenticationEnabled: aws.Bool(true),
			MasterUsername:                   aws.String("acme_app"),
			BackupRetentionPeriod:            aws.Int32(7),
			StorageEncrypted:                 aws.Bool(true),
			DeletionProtection:               aws.Bool(true),
			PubliclyAccessible:               aws.Bool(false),
		})
	}
	page, err := unit.BindPage("dbi")(awsclient.FetchRDSInstancesPage(context.Background(), fake, ""))
	if err != nil || len(page.Resources) != len(fake.instances) {
		t.Fatalf("dbi fetch: %d rows, err %v", len(page.Resources), err)
	}
	a := t6NewApp(t, "dbi", &awsclient.ServiceClients{RDS: fake}, page.Resources, resource.ResourceCache{"backup": {Resources: []resource.Resource{}}}, true)
	a.wave2(t)

	if fake.engineCalls != 1 {
		t.Errorf("DescribeDBEngineVersions was called %d times for one (engine, version) pair, want 1", fake.engineCalls)
	}
	for _, r := range page.Resources {
		joined := strings.Join(a.attention(t, r.ID), " ")
		if !strings.Contains(joined, "DescribeDBEngineVersions") {
			t.Errorf("%s Attention names no refused DescribeDBEngineVersions: %s", r.ID, joined)
		}
	}
}

type t7aGlue struct {
	awsclient.GlueAPI
	mu         sync.Mutex
	runs       map[string][]gluetypes.JobRun
	cfgDenied  bool
	cfgCalls   int
	jobsListed []gluetypes.Job
}

func (f *t7aGlue) GetJobs(_ context.Context, _ *glue.GetJobsInput, _ ...func(*glue.Options)) (*glue.GetJobsOutput, error) {
	return &glue.GetJobsOutput{Jobs: f.jobsListed}, nil
}

func (f *t7aGlue) GetJobRuns(_ context.Context, in *glue.GetJobRunsInput, _ ...func(*glue.Options)) (*glue.GetJobRunsOutput, error) {
	return &glue.GetJobRunsOutput{JobRuns: f.runs[aws.ToString(in.JobName)]}, nil
}

func (f *t7aGlue) GetSecurityConfiguration(_ context.Context, in *glue.GetSecurityConfigurationInput, _ ...func(*glue.Options)) (*glue.GetSecurityConfigurationOutput, error) {
	f.mu.Lock()
	f.cfgCalls++
	denied := f.cfgDenied
	f.mu.Unlock()
	if denied {
		return nil, t576Denied("Glue", "GetSecurityConfiguration")
	}
	kms := "arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab"
	return &glue.GetSecurityConfigurationOutput{SecurityConfiguration: &gluetypes.SecurityConfiguration{
		Name: in.Name,
		EncryptionConfiguration: &gluetypes.EncryptionConfiguration{
			S3Encryption:           []gluetypes.S3Encryption{{S3EncryptionMode: gluetypes.S3EncryptionModeSsekms, KmsKeyArn: aws.String(kms)}},
			CloudWatchEncryption:   &gluetypes.CloudWatchEncryption{CloudWatchEncryptionMode: gluetypes.CloudWatchEncryptionModeSsekms, KmsKeyArn: aws.String(kms)},
			JobBookmarksEncryption: &gluetypes.JobBookmarksEncryption{JobBookmarksEncryptionMode: gluetypes.JobBookmarksEncryptionModeCsekms, KmsKeyArn: aws.String(kms)},
		},
	}}, nil
}

const t7aGlueSecConfig = "acme-etl-encrypted"

func t7aGlueApp(t *testing.T, fake *t7aGlue, names ...string) (*t6App, []resource.Resource) {
	t.Helper()
	for _, n := range names {
		fake.jobsListed = append(fake.jobsListed, gluetypes.Job{
			Name:                  aws.String(n),
			Role:                  aws.String("arn:aws:iam::123456789012:role/acme-glue-etl"),
			SecurityConfiguration: aws.String(t7aGlueSecConfig),
			GlueVersion:           aws.String("4.0"),
			Command:               &gluetypes.JobCommand{Name: aws.String("glueetl"), ScriptLocation: aws.String("s3://acme-etl-scripts/" + n + ".py")},
		})
	}
	page, err := unit.BindPage("glue")(awsclient.FetchGlueJobsPage(context.Background(), fake, ""))
	if err != nil || len(page.Resources) != len(names) {
		t.Fatalf("glue fetch: %d rows, err %v", len(page.Resources), err)
	}
	return t6NewApp(t, "glue", &awsclient.ServiceClients{Glue: fake}, page.Resources, nil, true), page.Resources
}

func t7aFailedRun(job string) gluetypes.JobRun {
	return gluetypes.JobRun{
		Id:           aws.String("jr_0a1b2c3d4e5f60718293a4b5c6d7e8f9" + job[len(job)-1:]),
		JobName:      aws.String(job),
		JobRunState:  gluetypes.JobRunStateFailed,
		StartedOn:    aws.Time(time.Date(2026, 11, 27, 2, 0, 0, 0, time.UTC)),
		CompletedOn:  aws.Time(time.Date(2026, 11, 27, 2, 14, 0, 0, time.UTC)),
		ErrorMessage: aws.String("An error occurred while calling o112.pyWriteDynamicFrame"),
	}
}

// Jobs naming one security configuration share one read of it, so a refused
// read is one call, and each job names it.
func TestT7a_GlueRefusedSecurityConfigurationReadIsMadeOnce(t *testing.T) {
	fake := &t7aGlue{runs: map[string][]gluetypes.JobRun{}, cfgDenied: true}
	a, rows := t7aGlueApp(t, fake, "acme-etl-orders", "acme-etl-invoices", "acme-etl-refunds")
	a.wave2(t)
	if fake.cfgCalls != 1 {
		t.Errorf("GetSecurityConfiguration was called %d times for one configuration name, want 1", fake.cfgCalls)
	}
	for _, r := range rows {
		if joined := strings.Join(a.attention(t, r.ID), " "); !strings.Contains(joined, "GetSecurityConfiguration") {
			t.Errorf("%s Attention names no refused GetSecurityConfiguration: %s", r.ID, joined)
		}
	}
}

// A job whose run history now holds no run has no last run to show: the
// Last run column an earlier answer wrote is cleared, and the failed-run
// finding it raised clears with it. That holds when the security
// configuration read is refused on the same row, because the run read
// answered for itself.
func TestT7a_GlueAnsweredRunReadClearsItsFieldAndFinding(t *testing.T) {
	failed := t7aWave2("glue.latest-run-failed", "glue")
	for _, tc := range []struct {
		name      string
		cfgDenied bool
	}{
		{"every read answered", false},
		{"security configuration refused", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const job, other = "acme-etl-orders", "acme-etl-refunds"
			fake := &t7aGlue{runs: map[string][]gluetypes.JobRun{job: {t7aFailedRun(job)}, other: {t7aFailedRun(other)}}}
			a, _ := t7aGlueApp(t, fake, job, other)
			a.wave2(t)
			before, _ := a.storedRow(job)
			if before.Fields["last_run"] == "" || !t7aHas(before.Findings, failed.Code) {
				t.Fatalf("precondition: the first answer left last_run=%q findings=%v", before.Fields["last_run"], before.Findings)
			}

			fake.mu.Lock()
			fake.runs[job] = nil
			fake.cfgDenied = tc.cfgDenied
			fake.mu.Unlock()
			a.wave2(t)

			after, _ := a.storedRow(job)
			if got := after.Fields["last_run"]; got != "" {
				t.Errorf("%s last_run = %q after GetJobRuns answered no run, want empty", job, got)
			}
			if t7aHas(after.Findings, failed.Code) {
				t.Errorf("%s still carries %s after GetJobRuns answered no run", job, failed.Code)
			}
			if listed, _ := a.listRow(job); listed.Fields["last_run"] != "" || t7aHas(listed.Findings, failed.Code) {
				t.Errorf("list row %s: last_run=%q findings=%v, want both cleared", job, listed.Fields["last_run"], listed.Findings)
			}
			kept, _ := a.storedRow(other)
			if kept.Fields["last_run"] == "" || !t7aHas(kept.Findings, failed.Code) {
				t.Errorf("%s, whose run still failed, lost last_run=%q or %s", other, kept.Fields["last_run"], failed.Code)
			}
		})
	}
}

// A row the sweep could not inspect is not painted healthy: it takes the
// colour a Wave 1 row whose own read could not be judged takes, and its
// detail states the cause of its mark rather than the generic sentence. The
// demo's secrets and ecr lists carry such rows.
func TestT7a_NotInspectedRowLooksLikeAWave1NotInspectedRow(t *testing.T) {
	wave1Unread := domain.FindingCode("vpce.policy-not-inspected")
	if catalog.Phrase(wave1Unread) == "" {
		t.Fatalf("%s is not declared", wave1Unread)
	}
	wave1Color := map[domain.Color]string{
		domain.ColorHealthy: "healthy", domain.ColorWarning: "warning",
		domain.ColorBroken: "broken", domain.ColorDim: "dim",
	}[catalog.Severity(wave1Unread).Color()]

	byType, cache := buildVisibilityTypeCache(t)
	for _, short := range []string{"secrets", "ecr"} {
		t.Run(short, func(t *testing.T) {
			a := t6NewApp(t, short, demo.NewServiceClients(), byType[short], cache, true)
			a.wave2(t)
			body := *a.c.Snapshot().Body.List
			marked, healthy := 0, 0
			for _, row := range body.Rows {
				r, _ := a.listRow(row.ResourceID)
				switch {
				case statusCellFor(t, body, row.ResourceID) == domain.NotInspectedPhrase:
					marked++
					if row.Color == "healthy" {
						t.Errorf("%s reads %q and is painted healthy", row.ResourceID, domain.NotInspectedPhrase)
					}
					if row.Color != wave1Color {
						t.Errorf("%s reads %q in colour %q; a Wave 1 row whose read could not be judged is %q", row.ResourceID, domain.NotInspectedPhrase, row.Color, wave1Color)
					}
					entries := a.attention(t, row.ResourceID)
					joined := strings.Join(entries, " ")
					if strings.Contains(joined, t7aGenericSentence) {
						t.Errorf("%s detail gives the generic cause: %v", row.ResourceID, entries)
					}
					if !strings.Contains(strings.ToLower(joined), domain.NotInspectedPhrase+": ") {
						t.Errorf("%s detail names no cause for its mark: %v", row.ResourceID, entries)
					}
				case len(r.Findings) == 0:
					healthy++
					if row.Color != "healthy" {
						t.Errorf("%s carries no finding and no mark, colour %q, want healthy", row.ResourceID, row.Color)
					}
				}
			}
			if marked == 0 || healthy == 0 {
				t.Fatalf("demo %s: %d rows read not inspected and %d are healthy; the bench needs both", short, marked, healthy)
			}
		})
	}
}
