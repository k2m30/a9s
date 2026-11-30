// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	cwltypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
	"gopkg.in/yaml.v3"

	"github.com/k2m30/a9s/v3/core/app"
	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/cache"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/fieldpath"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// t10LogStreamsAt answers DescribeLogStreams with one stream whose last event
// is at the instant named for the group; every other call goes to the demo.
type t10LogStreamsAt struct {
	awsclient.CWLogsAPI
	last map[string]time.Time
}

func (f t10LogStreamsAt) DescribeLogStreams(ctx context.Context, in *cloudwatchlogs.DescribeLogStreamsInput, opts ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogStreamsOutput, error) {
	at, ok := f.last[aws.ToString(in.LogGroupName)]
	if !ok {
		return f.CWLogsAPI.DescribeLogStreams(ctx, in, opts...)
	}
	return &cloudwatchlogs.DescribeLogStreamsOutput{LogStreams: []cwltypes.LogStream{{
		LogStreamName:      aws.String("2026/11/30/[$LATEST]0123456789abcdef"),
		LastEventTimestamp: aws.Int64(at.UnixMilli()),
	}}}, nil
}

// t10LogGroupsWithLastEvent runs the logs Wave 2 pass over the demo log
// groups with the last event of each named group at the given age, and
// returns the rows with the columns the pass rewrote folded in.
func t10LogGroupsWithLastEvent(t *testing.T, ages map[string]time.Duration) ([]resource.Resource, map[string]time.Time) {
	t.Helper()
	clients := demo.NewServiceClients()
	page, err := resource.GetPaginatedFetcher("logs")(context.Background(), clients, "")
	rows := t10Must(t, page, err)
	if len(rows) < len(ages) {
		t.Fatalf("demo has %d log groups, need %d", len(rows), len(ages))
	}
	at := map[string]time.Time{}
	byName := map[string]time.Time{}
	names := slices.Sorted(maps.Keys(ages))
	for i, label := range names {
		instant := time.Now().Add(-ages[label]).Truncate(time.Second)
		at[rows[i].ID] = instant
		byName[rows[i].Fields["log_group_name"]] = instant
	}
	clients.CloudWatchLogs = t10LogStreamsAt{CWLogsAPI: clients.CloudWatchLogs, last: byName}
	_, cache := buildVisibilityTypeCache(t)
	result := unit.Wave2Result(t, "logs", clients, rows, cache)
	var out []resource.Resource
	for _, r := range rows {
		if _, ok := at[r.ID]; !ok {
			continue
		}
		r.Fields = t10Merged(r.Fields, result.FieldUpdates[r.ID])
		out = append(out, r)
	}
	return out, at
}

func t10Merged(a, b map[string]string) map[string]string {
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

// The Last Event column stores the instant of the last event, not an age
// worked out when the pass ran.
func TestT10_LastEventStoresTheInstant(t *testing.T) {
	rows, at := t10LogGroupsWithLastEvent(t, map[string]time.Duration{"a": 30 * time.Minute})
	key := t10ColumnKey(t, "logs", "Last Event")
	got := rows[0].Fields[key]
	ts, err := time.Parse(time.RFC3339, got)
	if err != nil {
		t.Fatalf("logs %s: Fields[%q] = %q, want the RFC 3339 instant of the last event", rows[0].ID, key, got)
	}
	if !ts.Equal(at[rows[0].ID]) || ts.Location() != time.UTC {
		t.Errorf("logs %s: Fields[%q] = %q, want %q", rows[0].ID, key, got, at[rows[0].ID].UTC().Format(time.RFC3339))
	}
}

// A list replayed from the disk cache an hour after it was saved shows every
// age one hour older: the cell is worked out from the stored instant when it
// is drawn, not when the row was fetched.
func TestT10_AgeReplayedFromTheDiskCacheIsOfRenderTime(t *testing.T) {
	rows, _ := t10LogGroupsWithLastEvent(t, map[string]time.Duration{"a": 30 * time.Minute})
	saved := rows[0]

	root := t.TempDir()
	st := cache.LoadDirIn(root, "example-readonly", "us-east-1")
	st.Put("logs", cache.TypeFile{
		HasResources: true, Count: 1, Exact: true,
		Rows:    []cache.Row{{ID: saved.ID, Name: saved.Name, Fields: saved.Fields}},
		SavedAt: time.Now(),
	})
	if err := st.SaveType("logs"); err != nil {
		t.Fatalf("save: %v", err)
	}
	tf, ok := cache.LoadDirIn(root, "example-readonly", "us-east-1").Type("logs")
	if !ok || len(tf.Rows) != 1 {
		t.Fatalf("logs did not replay from the disk cache")
	}
	replayed := resource.Resource{ID: tf.Rows[0].ID, Name: tf.Rows[0].Name, Fields: tf.Rows[0].Fields}

	cellAt := func(now time.Time, r resource.Resource) string {
		restore := app.SetNowForTest(func() time.Time { return now })
		defer restore()
		return t10Cells(t, "logs", []resource.Resource{r}, "Last Event")[r.ID]
	}
	now := time.Now()
	fresh := cellAt(now, replayed)
	later := cellAt(now.Add(time.Hour), replayed)
	if fresh == later {
		t.Fatalf("logs %s: Last Event reads %q now and %q an hour later; an age has to grow with the clock", replayed.ID, fresh, later)
	}

	key := t10ColumnKey(t, "logs", "Last Event")
	instant, err := time.Parse(time.RFC3339, replayed.Fields[key])
	if err != nil {
		t.Fatalf("logs %s: replayed Fields[%q] = %q, not an instant", replayed.ID, key, replayed.Fields[key])
	}
	hourOlder := replayed
	hourOlder.Fields = t10Merged(replayed.Fields, map[string]string{key: instant.Add(-time.Hour).UTC().Format(time.RFC3339)})
	if want := cellAt(now, hourOlder); later != want {
		t.Errorf("logs %s: an hour after the save Last Event reads %q, want %q (the age of an event one hour older)", replayed.ID, later, want)
	}
}

// An age column sorts by the instant, so 5 minutes, 2 hours and 3 days are
// in time order, never in the order of their text.
func TestT10_AgeColumnSortsByInstant(t *testing.T) {
	rows, at := t10LogGroupsWithLastEvent(t, map[string]time.Duration{
		"a": 5 * time.Minute, "b": 2 * time.Hour, "c": 3 * 24 * time.Hour,
	})
	for _, dir := range []string{"asc", "desc"} {
		ids := t10Sorted(t, "logs", rows, "Last Event", dir)
		var got []string
		for _, id := range ids {
			if _, ok := at[id]; ok {
				got = append(got, id)
			}
		}
		increasing := slices.IsSortedFunc(got, func(a, b string) int { return at[a].Compare(at[b]) })
		decreasing := slices.IsSortedFunc(got, func(a, b string) int { return at[b].Compare(at[a]) })
		if !increasing && !decreasing {
			var ages []string
			for _, id := range got {
				ages = append(ages, time.Since(at[id]).Round(time.Minute).String())
			}
			t.Errorf("logs Last Event %s: rows of last-event age %v are not in time order", dir, ages)
		}
	}
}

func t10OperatorView(short string, cols ...config.ListColumn) *config.ViewsConfig {
	return &config.ViewsConfig{Views: map[string]config.ViewDef{short: {List: cols}}}
}

func t10OperatorCells(t *testing.T, vc *config.ViewsConfig, short string, rows []resource.Resource) (*app.Controller, *app.ListBody) {
	t.Helper()
	c := newTestController(t)
	c.SetViewConfig(vc)
	sortOpenList(c, short)
	c.ApplyResourcesLoaded(short, rows, nil, false)
	body := c.Snapshot().Body.List
	if body == nil {
		t.Fatalf("%s: no list body", short)
	}
	return c, body
}

// A column an operator adds with a path to a time.Time renders the way the
// built-in time column of the same instant does, and sorts by time.
func TestT10_OperatorTimePathRendersAndSortsAsATime(t *testing.T) {
	created := map[string]time.Time{
		"acme-a": t10Now.AddDate(0, 0, -1), "acme-b": t10Now.AddDate(-2, 0, 0), "acme-c": t10Now.Add(-3 * time.Hour),
	}
	tables := map[string]ddbtypes.TableDescription{}
	for n, at := range created {
		tables[n] = t10DDBTable(n, at)
	}
	rows := t10DDBRowsOf(t, tables)
	vc := t10OperatorView("ddb",
		config.ListColumn{Title: "Table Name", Key: "table_name", Width: 20},
		config.ListColumn{Title: "Born", Path: "CreationDateTime", Width: 22},
	)
	_, body := t10OperatorCells(t, vc, "ddb", rows)
	born := t10ColIndex(t, body, "Born")

	// The same instant in a built-in time column: s3 objects' Last Modified.
	s3rows := t10S3Objects(t, t10S3Object("same-instant", 1, created["acme-a"]))
	want := t10Cells(t, "s3_objects", s3rows, "Last Modified")[s3rows[0].ID]
	for _, r := range body.Rows {
		if r.ResourceID == "acme-a" && r.Cells[born] != want {
			t.Errorf("ddb operator column Born (CreationDateTime) reads %q; the built-in time column reads the same instant as %q", r.Cells[born], want)
		}
	}

	c, _ := t10OperatorCells(t, vc, "ddb", rows)
	c.Apply(app.Action{Kind: app.ActionSort, Arg: "Born"})
	if col, d := c.GetListSort(); col != "Born" || d == "desc" {
		c.Apply(app.Action{Kind: app.ActionSort, Arg: "Born"})
	}
	var got []string
	for _, r := range c.Snapshot().Body.List.Rows {
		got = append(got, r.ResourceID)
	}
	t10WantOrder(t, "ddb operator Born asc", got, []string{"acme-b", "acme-a", "acme-c"})
}

// A column an operator adds with a path to an SDK enum reads as words, the
// way the enums the types declare do.
func TestT10_OperatorEnumPathIsHumanized(t *testing.T) {
	table := t10DDBTable("acme-a", t10Now)
	table.TableClassSummary = &ddbtypes.TableClassSummary{TableClass: ddbtypes.TableClassStandardInfrequentAccess}
	rows := t10DDBRowsOf(t, map[string]ddbtypes.TableDescription{"acme-a": table})
	vc := t10OperatorView("ddb",
		config.ListColumn{Title: "Table Name", Key: "table_name", Width: 20},
		config.ListColumn{Title: "Class", Path: "TableClassSummary.TableClass", Width: 30},
	)
	_, body := t10OperatorCells(t, vc, "ddb", rows)
	got := body.Rows[0].Cells[t10ColIndex(t, body, "Class")]
	want := domain.HumanizeStatusPhrase("STANDARD_INFREQUENT_ACCESS")
	if got != want {
		t.Errorf("ddb operator column Class (TableClassSummary.TableClass, an SDK enum) reads %q, want %q", got, want)
	}

	// A plain *string leaf is not an enum: the table ARN stays as AWS wrote it.
	vc = t10OperatorView("ddb",
		config.ListColumn{Title: "Table Name", Key: "table_name", Width: 20},
		config.ListColumn{Title: "ARN", Path: "TableArn", Width: 60},
	)
	_, body = t10OperatorCells(t, vc, "ddb", rows)
	if got := body.Rows[0].Cells[t10ColIndex(t, body, "ARN")]; got != "arn:aws:dynamodb:us-east-1:123456789012:table/acme-a" {
		t.Errorf("ddb operator column ARN (TableArn, a *string) reads %q", got)
	}
}

// nat FailureCode is a plain *string holding an EC2 error code; an operator
// searches for it as written.
func TestT10_NatFailureCodeIsVerbatim(t *testing.T) {
	const code = "InsufficientFreeAddressesInSubnet"
	clients := demo.NewServiceClients()
	byType, cache := buildVisibilityTypeCache(t)
	td := resource.FindResourceType("nat")
	rows := mergeWave2Findings(t, *td, byType["nat"], cache, clients)
	var failed, healthy *resource.Resource
	for i := range rows {
		switch fieldpath.ExtractScalar(rows[i].RawStruct, "FailureCode") {
		case code:
			failed = &rows[i]
		case "":
			healthy = &rows[i]
		}
	}
	if failed == nil || healthy == nil {
		t.Fatalf("demo nat needs a gateway with FailureCode %q and one without", code)
	}
	cells := t10Cells(t, "nat", rows, "Failure")
	if got := cells[failed.ID]; got != code {
		t.Errorf("nat %s: Failure cell %q, want %q", failed.ID, got, code)
	}
	if got := cells[healthy.ID]; got == code {
		t.Errorf("nat %s: Failure cell %q on a gateway with no failure", healthy.ID, got)
	}
	if got, ok := aws6DetailValueAtPath(t, *failed, "nat", "FailureCode"); !ok || got != code {
		t.Errorf("nat %s: detail FailureCode = %q (present %v), want %q", failed.ID, got, ok, code)
	}
}

// Every identifier on the exception list reaches the detail exactly as AWS
// wrote it.
func TestT10_ExceptionListPathsAreVerbatim(t *testing.T) {
	clients := demo.NewServiceClients()
	byType, cache := buildVisibilityTypeCache(t)
	checked := 0
	for _, entry := range slices.Sorted(maps.Keys(verbatimDetailPaths)) {
		short, path, _ := strings.Cut(entry, "/")
		td := resource.FindResourceType(short)
		if td == nil {
			continue
		}
		for _, r := range mergeWave2Findings(t, *td, byType[short], cache, clients) {
			raw := r.Fields[path]
			if raw == "" && r.RawStruct != nil {
				raw = fieldpath.ExtractScalar(r.RawStruct, path)
			}
			if raw == "" {
				continue
			}
			got, ok := aws6DetailValueAtPath(t, r, short, path)
			if !ok {
				continue
			}
			checked++
			// A subfield row renders as an indented "Label: value" line.
			if strings.Contains(path, ".") {
				if _, v, cut := strings.Cut(strings.TrimSpace(got), ": "); cut {
					got = v
				}
			}
			if got != raw {
				t.Errorf("%s %s: detail %s = %q, want %q as AWS wrote it", short, r.ID, path, got, raw)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no exception-list path has a demo detail row")
	}
}

// A cache file written before the machine form was stored holds display
// strings; it is not shown, so the list is fetched again.
func TestT10_PreviousCacheSchemaIsDiscarded(t *testing.T) {
	root := t.TempDir()
	dir := cache.DirIn(root, "example-readonly", "us-east-1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, v := range []int{1, 2, 3} {
		short := map[int]string{1: "ec2", 2: "s3", 3: "logs"}[v]
		data, err := yaml.Marshal(cache.TypeFile{
			Version: v, HasResources: true, Count: 1, Exact: true,
			Rows:    []cache.Row{{ID: "/acme/app", Name: "/acme/app", Fields: map[string]string{"stored_bytes": "50 MB", "last_event_at": "5m ago"}}},
			SavedAt: time.Now().Add(-time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, short+".yaml"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st := cache.LoadDirIn(root, "example-readonly", "us-east-1")
	for _, short := range []string{"ec2", "s3", "logs"} {
		if tf, ok := st.Type(short); ok {
			t.Errorf("%s: a version %d cache file loaded with %d rows; a file of an older schema is discarded", short, tf.Version, len(tf.Rows))
		}
	}

	st.Put("logs", cache.TypeFile{HasResources: true, Count: 1, Exact: true,
		Rows: []cache.Row{{ID: "/acme/app", Name: "/acme/app"}}, SavedAt: time.Now()})
	if err := st.SaveType("logs"); err != nil {
		t.Fatal(err)
	}
	if tf, ok := cache.LoadDirIn(root, "example-readonly", "us-east-1").Type("logs"); !ok || len(tf.Rows) != 1 {
		t.Errorf("a cache file of the current schema did not load back")
	}
}

type t10Secrets struct{ entries []smtypes.SecretListEntry }

func (f t10Secrets) ListSecrets(context.Context, *secretsmanager.ListSecretsInput, ...func(*secretsmanager.Options)) (*secretsmanager.ListSecretsOutput, error) {
	return &secretsmanager.ListSecretsOutput{SecretList: f.entries}, nil
}

type t10ACM struct{ certs []acmtypes.CertificateSummary }

func (f t10ACM) ListCertificates(context.Context, *acm.ListCertificatesInput, ...func(*acm.Options)) (*acm.ListCertificatesOutput, error) {
	return &acm.ListCertificatesOutput{CertificateSummaryList: f.certs}, nil
}

type t10EBS struct{ vols []ec2types.Volume }

func (f t10EBS) DescribeVolumes(context.Context, *ec2.DescribeVolumesInput, ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	return &ec2.DescribeVolumesOutput{Volumes: f.vols}, nil
}

func t10HasCode(r resource.Resource, code domain.FindingCode) bool {
	return slices.ContainsFunc(r.Findings, func(f domain.Finding) bool { return f.Code == code })
}

func t10WantInstant(t *testing.T, where, got string, want time.Time) {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, got)
	if err != nil || !ts.Equal(want.Truncate(time.Second)) {
		t.Errorf("%s = %q, want the RFC 3339 instant %q", where, got, want.UTC().Truncate(time.Second).Format(time.RFC3339))
	}
}

func TestT10_SecretsFindingsReadTheMachineForm(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	stale := smtypes.SecretListEntry{
		Name: aws.String("acme/stale"), ARN: aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:acme/stale-AbCdEf"),
		RotationEnabled: aws.Bool(false), LastChangedDate: aws.Time(now.AddDate(0, 0, -400)), LastAccessedDate: aws.Time(now.AddDate(0, 0, -1)),
		CreatedDate: aws.Time(now.AddDate(-2, 0, 0)),
	}
	fresh := smtypes.SecretListEntry{
		Name: aws.String("acme/fresh"), ARN: aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:acme/fresh-GhIjKl"),
		RotationEnabled: aws.Bool(true), RotationLambdaARN: aws.String("arn:aws:lambda:us-east-1:123456789012:function:acme-rotate"),
		NextRotationDate: aws.Time(now.AddDate(0, 0, 20)), LastRotatedDate: aws.Time(now.AddDate(0, 0, -10)),
		LastChangedDate: aws.Time(now.AddDate(0, 0, -10)), LastAccessedDate: aws.Time(now.AddDate(0, 0, -1)),
		CreatedDate: aws.Time(now.AddDate(-1, 0, 0)),
	}
	res, err := awsclient.FetchSecretsPage(context.Background(), t10Secrets{entries: []smtypes.SecretListEntry{stale, fresh}}, "")
	rows := t10Must(t, res, err)
	s, f := t10RowByID(t, rows, "acme/stale"), t10RowByID(t, rows, "acme/fresh")

	if s.Fields["rotation_enabled"] != "false" || f.Fields["rotation_enabled"] != "true" {
		t.Errorf("secrets Fields[rotation_enabled] = %q / %q, want %q / %q", s.Fields["rotation_enabled"], f.Fields["rotation_enabled"], "false", "true")
	}
	t10WantInstant(t, "secrets acme/stale Fields[last_changed]", s.Fields["last_changed"], *stale.LastChangedDate)
	t10WantInstant(t, "secrets acme/stale Fields[last_accessed]", s.Fields["last_accessed"], *stale.LastAccessedDate)

	if !t10HasCode(s, awsclient.CodeSecretRotationDisabled) || !t10HasCode(s, awsclient.CodeSecretStaleValue) {
		t.Errorf("secrets acme/stale findings %v, want %s and %s", s.Findings, awsclient.CodeSecretRotationDisabled, awsclient.CodeSecretStaleValue)
	}
	if t10HasCode(f, awsclient.CodeSecretRotationDisabled) || t10HasCode(f, awsclient.CodeSecretStaleValue) {
		t.Errorf("secrets acme/fresh findings %v, want neither rotation-disabled nor stale", f.Findings)
	}
	if td := resource.FindResourceType("secrets"); td.ResolveColor(s) == td.ResolveColor(f) {
		t.Errorf("secrets: the stale secret and the fresh one have the same colour %v", td.ResolveColor(s))
	}
}

func TestT10_ACMFindingsReadTheMachineForm(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	cert := func(id string, notAfter time.Time, inUse bool) acmtypes.CertificateSummary {
		return acmtypes.CertificateSummary{
			CertificateArn: aws.String("arn:aws:acm:us-east-1:123456789012:certificate/" + id),
			DomainName:     aws.String(id + ".acme.example.com"),
			Status:         acmtypes.CertificateStatusIssued,
			Type:           acmtypes.CertificateTypeAmazonIssued,
			KeyAlgorithm:   acmtypes.KeyAlgorithmRsa2048,
			NotBefore:      aws.Time(notAfter.AddDate(-1, 0, 0)),
			NotAfter:       aws.Time(notAfter),
			InUse:          aws.Bool(inUse),
		}
	}
	res, err := awsclient.FetchACMCertificatesPage(context.Background(), t10ACM{certs: []acmtypes.CertificateSummary{
		cert("11111111-1111-1111-1111-111111111111", now.Add(3*24*time.Hour), true),
		cert("22222222-2222-2222-2222-222222222222", now.AddDate(0, 6, 0), false),
		cert("33333333-3333-3333-3333-333333333333", now.AddDate(0, 6, 0), true),
	}}, "")
	rows := t10Must(t, res, err)
	var expiring, orphan, healthy resource.Resource
	for _, r := range rows {
		switch {
		case strings.Contains(r.ID, "1111"):
			expiring = r
		case strings.Contains(r.ID, "2222"):
			orphan = r
		case strings.Contains(r.ID, "3333"):
			healthy = r
		}
	}
	t10WantInstant(t, "acm expiring Fields[not_after]", expiring.Fields["not_after"], now.Add(3*24*time.Hour))
	if !t10HasCode(expiring, "acm.expires-critical") {
		t.Errorf("acm certificate expiring in 3 days: findings %v, want acm.expires-critical", expiring.Findings)
	}
	if !t10HasCode(orphan, "acm.orphan") {
		t.Errorf("acm certificate not in use: findings %v, want acm.orphan", orphan.Findings)
	}
	if t10HasCode(healthy, "acm.expires-critical") || t10HasCode(healthy, "acm.orphan") {
		t.Errorf("acm certificate in use for 6 more months: findings %v, want none of expiry or orphan", healthy.Findings)
	}
}

func TestT10_EBSFindingsReadTheMachineForm(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	vol := func(id string, created time.Time, attached bool) ec2types.Volume {
		v := ec2types.Volume{
			VolumeId: aws.String(id), Size: aws.Int32(100), VolumeType: ec2types.VolumeTypeGp3,
			State: ec2types.VolumeStateAvailable, CreateTime: aws.Time(created), Encrypted: aws.Bool(true),
			AvailabilityZone: aws.String("us-east-1a"),
		}
		if attached {
			v.State = ec2types.VolumeStateInUse
			v.Attachments = []ec2types.VolumeAttachment{{InstanceId: aws.String("i-0abc1234def567890"), State: ec2types.VolumeAttachmentStateAttached, VolumeId: aws.String(id), Device: aws.String("/dev/xvda")}}
		}
		return v
	}
	res, err := awsclient.FetchEBSVolumesPage(context.Background(), t10EBS{vols: []ec2types.Volume{
		vol("vol-0aaaaaaaaaaaaaaa1", now.AddDate(0, 0, -200), false),
		vol("vol-0bbbbbbbbbbbbbbb2", now.AddDate(0, 0, -200), true),
	}}, "")
	rows := t10Must(t, res, err)
	orphan, attached := t10RowByID(t, rows, "vol-0aaaaaaaaaaaaaaa1"), t10RowByID(t, rows, "vol-0bbbbbbbbbbbbbbb2")
	t10WantInstant(t, "ebs orphan Fields[created]", orphan.Fields["created"], now.AddDate(0, 0, -200))
	if !t10HasCode(orphan, awsclient.CodeEBSOrphanUnattached) {
		t.Errorf("ebs volume unattached for 200 days: findings %v, want %s", orphan.Findings, awsclient.CodeEBSOrphanUnattached)
	}
	if t10HasCode(attached, awsclient.CodeEBSOrphanUnattached) {
		t.Errorf("ebs attached volume: findings %v, want no orphan finding", attached.Findings)
	}
}

// The iam-user console verdicts read the sign-in and creation instants. An
// absent PasswordLastUsed is an absent instant, not a word.
func TestT10_IAMUserFindingsReadTheMachineForm(t *testing.T) {
	clients := demo.NewServiceClients()
	byType, cache := buildVisibilityTypeCache(t)
	td := resource.FindResourceType("iam-user")
	rows := mergeWave2Findings(t, *td, byType["iam-user"], cache, clients)

	lapsed := t10RowByID(t, rows, "lapsed-console-user")
	never := t10RowByID(t, rows, "dormant-console-user")
	healthy := t10RowByID(t, rows, "alice.johnson")

	for _, r := range []resource.Resource{lapsed, never, healthy} {
		if _, err := time.Parse(time.RFC3339, r.Fields["create_date"]); err != nil {
			t.Errorf("iam-user %s: Fields[create_date] = %q, want an RFC 3339 instant", r.ID, r.Fields["create_date"])
		}
	}
	if _, err := time.Parse(time.RFC3339, lapsed.Fields["password_last_used"]); err != nil {
		t.Errorf("iam-user %s: Fields[password_last_used] = %q, want an RFC 3339 instant", lapsed.ID, lapsed.Fields["password_last_used"])
	}
	if got := never.Fields["password_last_used"]; got != "" {
		t.Errorf("iam-user %s: Fields[password_last_used] = %q for a password never used, want empty", never.ID, got)
	}
	if !t10HasCode(lapsed, "iam-user.console-dormant") {
		t.Errorf("iam-user %s: findings %v, want iam-user.console-dormant", lapsed.ID, lapsed.Findings)
	}
	if !t10HasCode(never, "iam-user.console-never-used") {
		t.Errorf("iam-user %s: findings %v, want iam-user.console-never-used", never.ID, never.Findings)
	}
	if t10HasCode(healthy, "iam-user.console-dormant") || t10HasCode(healthy, "iam-user.console-never-used") {
		t.Errorf("iam-user %s: findings %v, want no console finding", healthy.ID, healthy.Findings)
	}
}
