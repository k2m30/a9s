// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

// A column's value has one kind. Fields holds the machine form of that kind,
// and one formatter at the cell exit turns it into text, so one value reads
// the same in every type, every lane and every detail row, and a sort orders
// the value rather than its text.

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwltypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/resource"
)

const (
	t10KiB = int64(1024)
	t10TiB = int64(1) << 40
)

// t10Now is a fixed instant the fakes build their timestamps from, so a
// duration is exactly what the fake says it is.
var t10Now = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

type t10S3 struct{ objs []s3types.Object }

func (f t10S3) ListObjectsV2(context.Context, *s3.ListObjectsV2Input, ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	return &s3.ListObjectsV2Output{Contents: f.objs}, nil
}

type t10LogGroups struct{ groups []cwltypes.LogGroup }

func (f t10LogGroups) DescribeLogGroups(context.Context, *cloudwatchlogs.DescribeLogGroupsInput, ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogGroupsOutput, error) {
	return &cloudwatchlogs.DescribeLogGroupsOutput{LogGroups: f.groups}, nil
}

type t10DDB struct {
	tables map[string]ddbtypes.TableDescription
}

func (f t10DDB) ListTables(context.Context, *dynamodb.ListTablesInput, ...func(*dynamodb.Options)) (*dynamodb.ListTablesOutput, error) {
	names := make([]string, 0, len(f.tables))
	for n := range f.tables {
		names = append(names, n)
	}
	slices.Sort(names)
	return &dynamodb.ListTablesOutput{TableNames: names}, nil
}

func (f t10DDB) DescribeTable(_ context.Context, in *dynamodb.DescribeTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.DescribeTableOutput, error) {
	td := f.tables[aws.ToString(in.TableName)]
	return &dynamodb.DescribeTableOutput{Table: &td}, nil
}

type t10ECR struct{ images []ecrtypes.ImageDetail }

func (f t10ECR) DescribeImages(context.Context, *ecr.DescribeImagesInput, ...func(*ecr.Options)) (*ecr.DescribeImagesOutput, error) {
	return &ecr.DescribeImagesOutput{ImageDetails: f.images}, nil
}

type t10Athena struct{ cutoff map[string]int64 }

func (f t10Athena) ListWorkGroups(context.Context, *athena.ListWorkGroupsInput, ...func(*athena.Options)) (*athena.ListWorkGroupsOutput, error) {
	names := make([]string, 0, len(f.cutoff))
	for n := range f.cutoff {
		names = append(names, n)
	}
	slices.Sort(names)
	out := &athena.ListWorkGroupsOutput{}
	for _, n := range names {
		out.WorkGroups = append(out.WorkGroups, athenatypes.WorkGroupSummary{
			Name: aws.String(n), State: athenatypes.WorkGroupStateEnabled, CreationTime: aws.Time(t10Now.Add(-48 * time.Hour)),
		})
	}
	return out, nil
}

func (f t10Athena) GetWorkGroup(_ context.Context, in *athena.GetWorkGroupInput, _ ...func(*athena.Options)) (*athena.GetWorkGroupOutput, error) {
	n := aws.ToString(in.WorkGroup)
	return &athena.GetWorkGroupOutput{WorkGroup: &athenatypes.WorkGroup{
		Name:  aws.String(n),
		State: athenatypes.WorkGroupStateEnabled,
		Configuration: &athenatypes.WorkGroupConfiguration{
			BytesScannedCutoffPerQuery: aws.Int64(f.cutoff[n]),
			ResultConfiguration:        &athenatypes.ResultConfiguration{OutputLocation: aws.String("s3://acme-athena-results/" + n + "/")},
		},
	}}, nil
}

type t10SFN struct{ execs []sfntypes.ExecutionListItem }

func (f t10SFN) ListExecutions(context.Context, *sfn.ListExecutionsInput, ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error) {
	return &sfn.ListExecutionsOutput{Executions: f.execs}, nil
}

type t10CB struct{ builds []cbtypes.Build }

func (f t10CB) ListBuildsForProject(context.Context, *codebuild.ListBuildsForProjectInput, ...func(*codebuild.Options)) (*codebuild.ListBuildsForProjectOutput, error) {
	ids := make([]string, 0, len(f.builds))
	for _, b := range f.builds {
		ids = append(ids, aws.ToString(b.Id))
	}
	return &codebuild.ListBuildsForProjectOutput{Ids: ids}, nil
}

func (f t10CB) BatchGetBuilds(context.Context, *codebuild.BatchGetBuildsInput, ...func(*codebuild.Options)) (*codebuild.BatchGetBuildsOutput, error) {
	return &codebuild.BatchGetBuildsOutput{Builds: f.builds}, nil
}

type t10Glue struct{ runs []gluetypes.JobRun }

func (f t10Glue) GetJobRuns(context.Context, *glue.GetJobRunsInput, ...func(*glue.Options)) (*glue.GetJobRunsOutput, error) {
	return &glue.GetJobRunsOutput{JobRuns: f.runs}, nil
}

type t10SSM struct{ params []ssmtypes.ParameterMetadata }

func (f t10SSM) DescribeParameters(context.Context, *ssm.DescribeParametersInput, ...func(*ssm.Options)) (*ssm.DescribeParametersOutput, error) {
	return &ssm.DescribeParametersOutput{Parameters: f.params}, nil
}

func t10Must(t *testing.T, res resource.FetchResult, err error) []resource.Resource {
	t.Helper()
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if len(res.Resources) == 0 {
		t.Fatal("fetch returned no rows")
	}
	return res.Resources
}

func t10S3Objects(t *testing.T, objs ...s3types.Object) []resource.Resource {
	t.Helper()
	res, err := awsclient.FetchS3Objects(context.Background(), t10S3{objs: objs}, "acme-data", "", "")
	return t10Must(t, res, err)
}

func t10S3Object(key string, size int64, modified time.Time) s3types.Object {
	return s3types.Object{Key: aws.String(key), Size: aws.Int64(size), LastModified: aws.Time(modified), StorageClass: s3types.ObjectStorageClassStandard, ETag: aws.String(`"0f343b0931126a20f133d67c2b018a3b"`)}
}

func t10LogGroupRows(t *testing.T, stored map[string]int64) []resource.Resource {
	t.Helper()
	var groups []cwltypes.LogGroup
	for _, n := range slices.Sorted(maps.Keys(stored)) {
		groups = append(groups, cwltypes.LogGroup{
			LogGroupName:    aws.String(n),
			Arn:             aws.String("arn:aws:logs:us-east-1:123456789012:log-group:" + n + ":*"),
			StoredBytes:     aws.Int64(stored[n]),
			CreationTime:    aws.Int64(t10Now.Add(-72 * time.Hour).UnixMilli()),
			RetentionInDays: aws.Int32(30),
		})
	}
	res, err := awsclient.FetchCloudWatchLogGroupsPage(context.Background(), t10LogGroups{groups: groups}, "")
	return t10Must(t, res, err)
}

func t10DDBRows(t *testing.T, sizes map[string]int64, items map[string]int64) []resource.Resource {
	t.Helper()
	tables := map[string]ddbtypes.TableDescription{}
	for n, sz := range sizes {
		tables[n] = ddbtypes.TableDescription{
			TableName:        aws.String(n),
			TableArn:         aws.String("arn:aws:dynamodb:us-east-1:123456789012:table/" + n),
			TableStatus:      ddbtypes.TableStatusActive,
			TableSizeBytes:   aws.Int64(sz),
			ItemCount:        aws.Int64(items[n]),
			CreationDateTime: aws.Time(t10Now.Add(-96 * time.Hour)),
			BillingModeSummary: &ddbtypes.BillingModeSummary{
				BillingMode: ddbtypes.BillingModePayPerRequest,
			},
		}
	}
	return t10DDBRowsOf(t, tables)
}

func t10DDBRowsOf(t *testing.T, tables map[string]ddbtypes.TableDescription) []resource.Resource {
	t.Helper()
	res, err := awsclient.FetchDynamoDBTablesPage(context.Background(), t10DDB{tables: tables}, t10DDB{tables: tables}, "")
	return t10Must(t, res, err)
}

func t10DDBTable(name string, created time.Time) ddbtypes.TableDescription {
	return ddbtypes.TableDescription{
		TableName:          aws.String(name),
		TableArn:           aws.String("arn:aws:dynamodb:us-east-1:123456789012:table/" + name),
		TableStatus:        ddbtypes.TableStatusActive,
		TableSizeBytes:     aws.Int64(2048),
		ItemCount:          aws.Int64(12),
		CreationDateTime:   aws.Time(created),
		BillingModeSummary: &ddbtypes.BillingModeSummary{BillingMode: ddbtypes.BillingModePayPerRequest},
	}
}

func t10ECRImages(t *testing.T, sizes map[string]int64) []resource.Resource {
	t.Helper()
	var imgs []ecrtypes.ImageDetail
	for _, tag := range slices.Sorted(maps.Keys(sizes)) {
		imgs = append(imgs, ecrtypes.ImageDetail{
			RegistryId:       aws.String("123456789012"),
			RepositoryName:   aws.String("acme-api"),
			ImageDigest:      aws.String("sha256:" + strings.Repeat(tag[:1], 64)),
			ImageTags:        []string{tag},
			ImageSizeInBytes: aws.Int64(sizes[tag]),
			ImagePushedAt:    aws.Time(t10Now.Add(-time.Hour)),
		})
	}
	res, err := awsclient.FetchECRImages(context.Background(), t10ECR{images: imgs},
		map[string]string{"repository_name": "acme-api", "repository_uri": "123456789012.dkr.ecr.us-east-1.amazonaws.com/acme-api"}, "")
	return t10Must(t, res, err)
}

func t10AthenaRows(t *testing.T, cutoff map[string]int64) []resource.Resource {
	t.Helper()
	res, err := awsclient.FetchAthenaWorkgroupsPage(context.Background(), t10Athena{cutoff: cutoff}, "")
	return t10Must(t, res, err)
}

func t10SFNExecutions(t *testing.T, durations map[string]time.Duration) []resource.Resource {
	t.Helper()
	var execs []sfntypes.ExecutionListItem
	for _, n := range slices.Sorted(maps.Keys(durations)) {
		start := t10Now.Add(-time.Hour)
		execs = append(execs, sfntypes.ExecutionListItem{
			Name:            aws.String(n),
			ExecutionArn:    aws.String("arn:aws:states:us-east-1:123456789012:execution:acme-etl:" + n),
			StateMachineArn: aws.String("arn:aws:states:us-east-1:123456789012:stateMachine:acme-etl"),
			Status:          sfntypes.ExecutionStatusSucceeded,
			StartDate:       aws.Time(start),
			StopDate:        aws.Time(start.Add(durations[n])),
		})
	}
	res, err := awsclient.FetchSFNExecutions(context.Background(), t10SFN{execs: execs},
		map[string]string{"state_machine_arn": "arn:aws:states:us-east-1:123456789012:stateMachine:acme-etl", "state_machine_name": "acme-etl"}, "")
	return t10Must(t, res, err)
}

func t10CBBuilds(t *testing.T, durations map[string]time.Duration) []resource.Resource {
	t.Helper()
	var builds []cbtypes.Build
	for i, n := range slices.Sorted(maps.Keys(durations)) {
		start := t10Now.Add(-time.Hour)
		builds = append(builds, cbtypes.Build{
			Id:            aws.String("acme-api-build:" + n),
			Arn:           aws.String("arn:aws:codebuild:us-east-1:123456789012:build/acme-api-build:" + n),
			BuildNumber:   aws.Int64(int64(i + 1)),
			ProjectName:   aws.String("acme-api-build"),
			BuildStatus:   cbtypes.StatusTypeSucceeded,
			BuildComplete: true,
			StartTime:     aws.Time(start),
			EndTime:       aws.Time(start.Add(durations[n])),
			Initiator:     aws.String("codepipeline/acme-api"),
		})
	}
	res, err := awsclient.FetchCBBuilds(context.Background(), t10CB{builds: builds}, t10CB{builds: builds},
		map[string]string{"project_name": "acme-api-build"}, "")
	return t10Must(t, res, err)
}

func t10GlueRuns(t *testing.T, seconds map[string]int32) []resource.Resource {
	t.Helper()
	var runs []gluetypes.JobRun
	for _, id := range slices.Sorted(maps.Keys(seconds)) {
		start := t10Now.Add(-time.Hour)
		runs = append(runs, gluetypes.JobRun{
			Id:            aws.String(id),
			JobName:       aws.String("acme-nightly"),
			JobRunState:   gluetypes.JobRunStateSucceeded,
			StartedOn:     aws.Time(start),
			CompletedOn:   aws.Time(start.Add(time.Duration(seconds[id]) * time.Second)),
			ExecutionTime: seconds[id],
		})
	}
	res, err := awsclient.FetchGlueJobRuns(context.Background(), t10Glue{runs: runs}, "acme-nightly", "")
	return t10Must(t, res, err)
}

func mapsKeys[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// t10List renders rows through the controller's list body, the view state the
// terminal paints and the web lane serves verbatim.
func t10List(t *testing.T, shortName string, rows []resource.Resource) (*app.Controller, *app.ListBody) {
	t.Helper()
	c := newTestController(t)
	sortOpenList(c, shortName)
	c.ApplyResourcesLoaded(shortName, rows, nil, false)
	body := c.Snapshot().Body.List
	if body == nil {
		t.Fatalf("%s: no list body", shortName)
	}
	return c, body
}

func t10ColIndex(t *testing.T, body *app.ListBody, title string) int {
	t.Helper()
	for i, col := range body.Columns {
		if col.Title == title {
			return i
		}
	}
	var titles []string
	for _, col := range body.Columns {
		titles = append(titles, col.Title)
	}
	t.Fatalf("no column titled %q among %v", title, titles)
	return -1
}

func t10Cells(t *testing.T, shortName string, rows []resource.Resource, title string) map[string]string {
	t.Helper()
	_, body := t10List(t, shortName, rows)
	i := t10ColIndex(t, body, title)
	out := map[string]string{}
	for _, r := range body.Rows {
		out[r.ResourceID] = r.Cells[i]
	}
	return out
}

func t10Sorted(t *testing.T, shortName string, rows []resource.Resource, title, dir string) []string {
	t.Helper()
	c, body := t10List(t, shortName, rows)
	key := body.Columns[t10ColIndex(t, body, title)].SortColKey()
	for range 2 {
		c.Apply(app.Action{Kind: app.ActionSort, Arg: key})
		if col, d := c.GetListSort(); col == key && (d == dir || (dir == "asc" && d == "")) {
			break
		}
	}
	if col, d := c.GetListSort(); col != key || (d != dir && !(dir == "asc" && d == "")) {
		t.Fatalf("%s: could not sort %q %s (sort is %q %q)", shortName, title, dir, col, d)
	}
	var ids []string
	for _, r := range c.Snapshot().Body.List.Rows {
		ids = append(ids, r.ResourceID)
	}
	return ids
}

func t10RowByID(t *testing.T, rows []resource.Resource, id string) resource.Resource {
	t.Helper()
	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no row %q", id)
	return resource.Resource{}
}

func t10ColumnKey(t *testing.T, shortName, title string) string {
	t.Helper()
	c := newTestController(t)
	for _, col := range c.ResolveColumnsForType(shortName) {
		if col.Title == title {
			return col.Key
		}
	}
	t.Fatalf("%s: no column titled %q", shortName, title)
	return ""
}

// A byte count is one fact whatever service reports it. The same number of
// bytes reads the same text in every column that shows a size, and a TiB is
// shown in the TB tier of the 1024 scale rather than as 1024 of the tier
// below.
func TestT10_ByteCountReadsTheSameInEveryType(t *testing.T) {
	type witness struct {
		shortName, title string
		kib, tib         resource.Resource
		rows             []resource.Resource
	}
	s3rows := t10S3Objects(t, t10S3Object("reports/one-kib.csv", t10KiB, t10Now), t10S3Object("archive/one-tib.parquet", t10TiB, t10Now))
	logRows := t10LogGroupRows(t, map[string]int64{"/acme/one-kib": t10KiB, "/acme/one-tib": t10TiB})
	ddbRows := t10DDBRows(t, map[string]int64{"acme-kib": t10KiB, "acme-tib": t10TiB}, map[string]int64{"acme-kib": 3, "acme-tib": 4})
	ecrRows := t10ECRImages(t, map[string]int64{"a-kib": t10KiB, "b-tib": t10TiB})
	athenaRows := t10AthenaRows(t, map[string]int64{"acme-kib": t10KiB, "acme-tib": t10TiB})

	pick := func(rows []resource.Resource, kibSub, tibSub string) (resource.Resource, resource.Resource) {
		var kib, tib resource.Resource
		names := func(r resource.Resource) string {
			s := r.ID + " " + r.Name
			for _, v := range r.Fields {
				s += " " + v
			}
			return s
		}
		for _, r := range rows {
			switch {
			case strings.Contains(names(r), kibSub):
				kib = r
			case strings.Contains(names(r), tibSub):
				tib = r
			}
		}
		if kib.ID == "" || tib.ID == "" {
			t.Fatalf("witness rows not found among %d rows (%q, %q)", len(rows), kibSub, tibSub)
		}
		return kib, tib
	}
	var ws []witness
	for _, w := range []struct {
		shortName, title, kibSub, tibSub string
		rows                             []resource.Resource
	}{
		{"s3_objects", "Size", "one-kib", "one-tib", s3rows},
		{"logs", "Size", "one-kib", "one-tib", logRows},
		{"ddb", "Size", "acme-kib", "acme-tib", ddbRows},
		{"ecr_images", "Size", "a-kib", "b-tib", ecrRows},
		{"athena", "Cost Cap", "acme-kib", "acme-tib", athenaRows},
	} {
		kib, tib := pick(w.rows, w.kibSub, w.tibSub)
		ws = append(ws, witness{w.shortName, w.title, kib, tib, w.rows})
	}

	ref := ""
	refTiB := ""
	for _, w := range ws {
		cells := t10Cells(t, w.shortName, w.rows, w.title)
		kib, tib := cells[w.kib.ID], cells[w.tib.ID]
		if ref == "" {
			ref, refTiB = kib, tib
		}
		if kib != ref {
			t.Errorf("%s %q: 1024 bytes reads %q, s3_objects reads %q", w.shortName, w.title, kib, ref)
		}
		if tib != refTiB {
			t.Errorf("%s %q: 1 TiB reads %q, s3_objects reads %q", w.shortName, w.title, tib, refTiB)
		}
		if !strings.Contains(tib, "TB") || strings.Contains(tib, "1024") {
			t.Errorf("%s %q: 1 TiB reads %q, want it in the TB tier", w.shortName, w.title, tib)
		}
		if kib == "1024" || kib == "" {
			t.Errorf("%s %q: 1024 bytes reads %q, want a size, not a bare number", w.shortName, w.title, kib)
		}

		key := t10ColumnKey(t, w.shortName, w.title)
		if got := w.kib.Fields[key]; got != "1024" {
			t.Errorf("%s: Fields[%q] = %q, want the byte count %q", w.shortName, key, got, "1024")
		}
		if got := w.tib.Fields[key]; got != strconv.FormatInt(t10TiB, 10) {
			t.Errorf("%s: Fields[%q] = %q, want the byte count %q", w.shortName, key, got, strconv.FormatInt(t10TiB, 10))
		}

		// A detail row that shows the column's own key reads the same text.
		for _, f := range aws6DetailRows(t, w.kib, w.shortName) {
			if f.Path == key && f.Value != kib {
				t.Errorf("%s detail %q = %q, the list cell reads %q", w.shortName, f.Path, f.Value, kib)
			}
		}
	}
}

// A duration is one fact: a 2m 5s Step Functions execution, CodeBuild build
// and Glue run read the same text, and each stores the duration as
// milliseconds.
func TestT10_DurationReadsTheSameInEveryType(t *testing.T) {
	const d = 125 * time.Second
	type w struct {
		shortName, title string
		rows             []resource.Resource
	}
	ws := []w{
		{"sfn_executions", "Duration", t10SFNExecutions(t, map[string]time.Duration{"run-a": d})},
		{"cb_builds", "Duration", t10CBBuilds(t, map[string]time.Duration{"a": d})},
		{"glue_runs", "Execution Time", t10GlueRuns(t, map[string]int32{"jr_a": int32(d / time.Second)})},
	}
	ref := ""
	for _, x := range ws {
		cells := t10Cells(t, x.shortName, x.rows, x.title)
		cell := cells[x.rows[0].ID]
		if cell == "" {
			t.Errorf("%s %q: blank cell", x.shortName, x.title)
		}
		if ref == "" {
			ref = cell
		}
		if cell != ref {
			t.Errorf("%s %q: 125 s reads %q, sfn_executions reads %q", x.shortName, x.title, cell, ref)
		}
		key := t10ColumnKey(t, x.shortName, x.title)
		if got := x.rows[0].Fields[key]; got != "125000" {
			t.Errorf("%s: Fields[%q] = %q, want the duration in milliseconds %q", x.shortName, key, got, "125000")
		}
	}
}

func t10WantOrder(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: list order %v, want %v", what, got, want)
	}
}

func TestT10_DurationColumnsSortByValue(t *testing.T) {
	sfnRows := t10SFNExecutions(t, map[string]time.Duration{
		"run-ten": 10 * time.Minute, "run-two": 2*time.Minute + 5*time.Second, "run-nine-s": 9 * time.Second,
	})
	ids := func(rows []resource.Resource, subs ...string) []string {
		var out []string
		for _, s := range subs {
			for _, r := range rows {
				if strings.HasSuffix(r.ID, s) {
					out = append(out, r.ID)
				}
			}
		}
		return out
	}
	t10WantOrder(t, "sfn_executions Duration asc",
		t10Sorted(t, "sfn_executions", sfnRows, "Duration", "asc"), ids(sfnRows, "run-nine-s", "run-two", "run-ten"))
	t10WantOrder(t, "sfn_executions Duration desc",
		t10Sorted(t, "sfn_executions", sfnRows, "Duration", "desc"), ids(sfnRows, "run-ten", "run-two", "run-nine-s"))

	cbRows := t10CBBuilds(t, map[string]time.Duration{"ten": 10 * time.Minute, "two": 2*time.Minute + 5*time.Second, "nine": 9 * time.Second})
	t10WantOrder(t, "cb_builds Duration asc",
		t10Sorted(t, "cb_builds", cbRows, "Duration", "asc"), ids(cbRows, "nine", "two", "ten"))

	glueRows := t10GlueRuns(t, map[string]int32{"jr_ten": 600, "jr_two": 125, "jr_nine": 9})
	t10WantOrder(t, "glue_runs Execution Time asc",
		t10Sorted(t, "glue_runs", glueRows, "Execution Time", "asc"), ids(glueRows, "jr_nine", "jr_two", "jr_ten"))
}

func TestT10_ByteColumnsSortByValue(t *testing.T) {
	const gib = int64(1) << 30
	athenaRows := t10AthenaRows(t, map[string]int64{"acme-ten-gb": 10 * gib, "acme-two-tb": 2 * t10TiB, "acme-900-mb": 900 << 20})
	t10WantOrder(t, "athena Cost Cap asc",
		t10Sorted(t, "athena", athenaRows, "Cost Cap", "asc"), []string{"acme-900-mb", "acme-ten-gb", "acme-two-tb"})
	t10WantOrder(t, "athena Cost Cap desc",
		t10Sorted(t, "athena", athenaRows, "Cost Cap", "desc"), []string{"acme-two-tb", "acme-ten-gb", "acme-900-mb"})

	s3rows := t10S3Objects(t,
		t10S3Object("b-ten-gb.bin", 10*gib, t10Now), t10S3Object("a-two-tb.bin", 2*t10TiB, t10Now), t10S3Object("c-900-mb.bin", 900<<20, t10Now))
	t10WantOrder(t, "s3_objects Size asc",
		t10Sorted(t, "s3_objects", s3rows, "Size", "asc"), []string{"c-900-mb.bin", "b-ten-gb.bin", "a-two-tb.bin"})
}

// A count already sorts as a number; the pin keeps it so once the cell carries
// a kind.
func TestT10_CountColumnSortsByValue(t *testing.T) {
	rows := t10DDBRows(t,
		map[string]int64{"acme-nine": 1, "acme-ten": 1, "acme-hundred": 1},
		map[string]int64{"acme-nine": 9, "acme-ten": 10, "acme-hundred": 100})
	t10WantOrder(t, "ddb Items asc", t10Sorted(t, "ddb", rows, "Items", "asc"), []string{"acme-nine", "acme-ten", "acme-hundred"})
}

func TestT10_TimeColumnSortsByTime(t *testing.T) {
	rows := t10S3Objects(t,
		t10S3Object("a-newest", 1, t10Now),
		t10S3Object("b-oldest", 1, t10Now.AddDate(-1, 0, 0)),
		t10S3Object("c-middle", 1, t10Now.Add(-9*time.Hour)))
	t10WantOrder(t, "s3_objects Last Modified asc",
		t10Sorted(t, "s3_objects", rows, "Last Modified", "asc"), []string{"b-oldest", "c-middle", "a-newest"})
}

func TestT10_TextThatLooksLikeABoolOrATimeIsShownAsIs(t *testing.T) {
	for _, key := range []string{"false", "true", "2026-01-02T03:04:05Z"} {
		rows := t10S3Objects(t, t10S3Object(key, 10, t10Now))
		cells := t10Cells(t, "s3_objects", rows, "Key")
		if got := cells[rows[0].ID]; got != key {
			t.Errorf("s3 object key %q shows %q in its Key column", key, got)
		}
	}

	for _, name := range []string{"false", "true"} {
		res, err := awsclient.FetchSSMParametersPage(context.Background(), t10SSM{params: []ssmtypes.ParameterMetadata{{
			Name:             aws.String(name),
			ARN:              aws.String("arn:aws:ssm:us-east-1:123456789012:parameter/" + name),
			Type:             ssmtypes.ParameterTypeString,
			Tier:             ssmtypes.ParameterTierStandard,
			Version:          1,
			LastModifiedDate: aws.Time(t10Now),
			DataType:         aws.String("text"),
		}}}, "")
		rows := t10Must(t, res, err)
		_, body := t10List(t, "ssm", rows)
		idx := app.IdentityColumnIndex(body.Columns, resource.FindResourceType("ssm"))
		if got := body.Rows[0].Cells[idx]; got != name {
			t.Errorf("ssm parameter named %q shows %q in its %q column", name, got, body.Columns[idx].Title)
		}
	}
}

var t10DisplayShapes = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"bytes", regexp.MustCompile(`^\d+(\.\d+)? ?(B|KB|MB|GB|TB|PB|KiB|MiB|GiB|TiB)$`)},
	{"duration", regexp.MustCompile(`^~?\d+(\.\d+)?(ms|s|m|h|d)( \d+(\.\d+)?(ms|s|m|h))*$`)},
	{"age", regexp.MustCompile(` ago$`)},
	{"bool", regexp.MustCompile(`^(Yes|No)$`)},
	{"time", regexp.MustCompile(`^\d{4}-\d{2}-\d{2}( \d{2}:\d{2}(:\d{2})?)?$`)},
}

// No fetcher writes a display string for a value of a kind: Fields holds the
// machine form, so the cache, the sort and every colour rule read one form,
// and only the cell exit turns it into text.
func TestT10_DemoFieldsHoldTheMachineForm(t *testing.T) {
	byType, _ := buildVisibilityTypeCache(t)
	seen := map[string]bool{}
	for _, short := range slices.Sorted(maps.Keys(byType)) {
		for _, r := range byType[short] {
			for _, k := range slices.Sorted(maps.Keys(r.Fields)) {
				v := r.Fields[k]
				for _, s := range t10DisplayShapes {
					if s.re.MatchString(v) && !seen[short+"/"+k] {
						seen[short+"/"+k] = true
						t.Errorf("%s row %s: Fields[%q] = %q is a %s display string, not its machine form", short, r.ID, k, v, s.kind)
					}
				}
			}
		}
	}
}

var t10TimeShape = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}([ T]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2}| UTC)?)?$`)

var t10Digit = regexp.MustCompile(`\d`)

var t10Placeholders = map[string]bool{"-": true, "—": true, "–": true, "N/A": true, "n/a": true}

var t10BoolWords = map[string]string{"Yes": "Yes/No", "No": "Yes/No", "true": "true/false", "false": "true/false", "True": "True/False", "False": "True/False"}

// One time layout, one bool word pair and one not-applicable placeholder
// across every list cell of the demo account, and every detail row that
// shows a column's own key reads that column's cell.
func TestT10_DemoCellsUseOneFormPerKind(t *testing.T) {
	clients := demo.NewServiceClients()
	byType, cache := buildVisibilityTypeCache(t)
	timeShapes := map[string]string{}
	boolPairs := map[string]string{}
	placeholders := map[string]string{}
	for _, short := range slices.Sorted(maps.Keys(byType)) {
		td := resource.FindResourceType(short)
		if td == nil || len(byType[short]) == 0 {
			continue
		}
		rows := mergeWave2Findings(t, *td, byType[short], cache, clients)
		_, body := t10List(t, short, rows)
		for _, lr := range body.Rows {
			for i, cell := range lr.Cells {
				where := fmt.Sprintf("%s %s %q = %q", short, lr.ResourceID, body.Columns[i].Title, cell)
				if t10TimeShape.MatchString(cell) {
					shape := t10Digit.ReplaceAllString(cell, "9")
					if _, ok := timeShapes[shape]; !ok {
						timeShapes[shape] = where
					}
				}
				if pair, ok := t10BoolWords[cell]; ok {
					if _, ok := boolPairs[pair]; !ok {
						boolPairs[pair] = where
					}
				}
				if t10Placeholders[cell] {
					if _, ok := placeholders[cell]; !ok {
						placeholders[cell] = where
					}
				}
			}
		}
		for _, r := range rows {
			var cells []string
			for _, lr := range body.Rows {
				if lr.ResourceID == r.ID {
					cells = lr.Cells
					break
				}
			}
			if cells == nil {
				continue
			}
			for _, f := range aws6DetailRows(t, r, short) {
				for i, col := range body.Columns {
					// A value shown elided ("20…03") is masked by design.
					if col.Key != "" && f.Path == col.Key && !f.IsHeader && !f.IsSection && !strings.Contains(f.Value, "…") && f.Value != cells[i] {
						t.Errorf("%s %s: detail row %q reads %q, its list column %q reads %q", short, r.ID, f.Path, f.Value, col.Title, cells[i])
					}
				}
			}
		}
	}
	for what, seen := range map[string]map[string]string{"time layout": timeShapes, "bool word pair": boolPairs, "not-applicable placeholder": placeholders} {
		if len(seen) > 1 {
			for _, k := range slices.Sorted(maps.Keys(seen)) {
				t.Errorf("%d forms of %s on the demo list: %q first at %s", len(seen), what, k, seen[k])
			}
		}
	}
}
