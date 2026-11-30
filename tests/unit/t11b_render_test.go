// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/smithy-go"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

const (
	t11bClusterOK     = "arn:aws:ecs:us-east-1:123456789012:cluster/acme-web"
	t11bClusterDenied = "arn:aws:ecs:us-east-1:123456789012:cluster/acme-batch"
)

type t11bECSFake struct {
	awsclient.ECSAPI
}

func (t11bECSFake) ListClusters(context.Context, *ecs.ListClustersInput, ...func(*ecs.Options)) (*ecs.ListClustersOutput, error) {
	return &ecs.ListClustersOutput{ClusterArns: []string{t11bClusterOK, t11bClusterDenied}}, nil
}

func t11bTaskARN(cluster, id string) string {
	name := cluster[strings.LastIndex(cluster, "/")+1:]
	return "arn:aws:ecs:us-east-1:123456789012:task/" + name + "/" + id
}

func (t11bECSFake) ListTasks(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	if in.DesiredStatus == ecstypes.DesiredStatusStopped {
		return &ecs.ListTasksOutput{}, nil
	}
	switch aws.ToString(in.Cluster) {
	case t11bClusterOK:
		return &ecs.ListTasksOutput{TaskArns: []string{t11bTaskARN(t11bClusterOK, "0aaaa1111bbbb2222cccc3333dddd4401")}}, nil
	case t11bClusterDenied:
		return &ecs.ListTasksOutput{TaskArns: []string{t11bTaskARN(t11bClusterDenied, "0aaaa1111bbbb2222cccc3333dddd4402")}}, nil
	}
	return &ecs.ListTasksOutput{}, nil
}

func (t11bECSFake) DescribeTasks(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	cluster := aws.ToString(in.Cluster)
	if cluster == t11bClusterDenied {
		return nil, &smithy.OperationError{ServiceID: "ECS", OperationName: "DescribeTasks", Err: &smithy.GenericAPIError{
			Code:    "AccessDeniedException",
			Message: "User: arn:aws:sts::123456789012:assumed-role/example-readonly/session is not authorized to perform: ecs:DescribeTasks",
		}}
	}
	var tasks []ecstypes.Task
	for _, arn := range in.Tasks {
		tasks = append(tasks, ecstypes.Task{
			TaskArn:       aws.String(arn),
			ClusterArn:    aws.String(cluster),
			LastStatus:    aws.String("RUNNING"),
			DesiredStatus: aws.String("RUNNING"),
			LaunchType:    ecstypes.LaunchTypeFargate,
			Cpu:           aws.String("256"),
			Memory:        aws.String("512"),
		})
	}
	return &ecs.DescribeTasksOutput{Tasks: tasks}, nil
}

// A cell under a column titled Cluster names the cluster the way the ecs-svc
// list and the console do. The row keeps the ARN where API calls need it; the
// cell shows the name on every row, the one built from a refused describe too.
func TestT11b_ECSTaskClusterCellShowsTheClusterName(t *testing.T) {
	td := catalog.FindAny("ecs-task")
	if td == nil || td.Fetcher == nil {
		t.Fatal("ecs-task has no catalog Fetcher")
	}
	page, _ := td.Fetcher(context.Background(), &awsclient.ServiceClients{ECS: t11bECSFake{}}, "") //nolint:errcheck // the refused describe is reported in the error; the rows are what is asserted
	if len(page.Resources) != 2 {
		t.Fatalf("fetched %d rows, want the described task and the degraded one", len(page.Resources))
	}
	cells := t10Cells(t, "ecs-task", page.Resources, "Cluster")
	want := map[string]string{
		"0aaaa1111bbbb2222cccc3333dddd4401": "acme-web",
		"0aaaa1111bbbb2222cccc3333dddd4402": "acme-batch",
	}
	for id, name := range want {
		if got, ok := cells[id]; !ok {
			t.Errorf("no row %s among %v", id, cells)
		} else if got != name {
			t.Errorf("task %s Cluster cell = %q, want %q", id, got, name)
		}
	}
}

type t11bSNSFake struct {
	subs []snstypes.Subscription
}

func (f t11bSNSFake) ListSubscriptions(context.Context, *sns.ListSubscriptionsInput, ...func(*sns.Options)) (*sns.ListSubscriptionsOutput, error) {
	return &sns.ListSubscriptionsOutput{Subscriptions: f.subs}, nil
}

const (
	t11bTopicARN     = "arn:aws:sns:us-east-1:123456789012:acme-alerts"
	t11bConfirmedARN = "arn:aws:sns:us-east-1:123456789012:acme-alerts:6f1c2a3b-4d5e-4f60-8a7b-9c0d1e2f3a4b"
)

func t11bSubscriptionRows(t *testing.T) map[string]resource.Resource {
	t.Helper()
	fake := t11bSNSFake{subs: []snstypes.Subscription{
		{SubscriptionArn: aws.String(t11bConfirmedARN), TopicArn: aws.String(t11bTopicARN), Protocol: aws.String("sqs"), Endpoint: aws.String("arn:aws:sqs:us-east-1:123456789012:acme-alerts-queue"), Owner: aws.String("123456789012")},
		{SubscriptionArn: aws.String("PendingConfirmation"), TopicArn: aws.String(t11bTopicARN), Protocol: aws.String("email"), Endpoint: aws.String("oncall@example.com"), Owner: aws.String("123456789012")},
		{SubscriptionArn: aws.String("Deleted"), TopicArn: aws.String(t11bTopicARN), Protocol: aws.String("email"), Endpoint: aws.String("former@example.com"), Owner: aws.String("123456789012")},
	}}
	res, err := awsclient.FetchSNSSubscriptionsPage(context.Background(), fake, "")
	if err != nil {
		t.Fatalf("FetchSNSSubscriptionsPage: %v", err)
	}
	// Each subscription is told apart by its endpoint; Confirmed is a bool
	// that does not separate pending from deleted.
	stateOf := map[string]string{
		"arn:aws:sqs:us-east-1:123456789012:acme-alerts-queue": "yes",
		"oncall@example.com": "pending",
		"former@example.com": "deleted",
	}
	rows := map[string]resource.Resource{}
	for _, r := range res.Resources {
		rows[stateOf[r.Fields["endpoint"]]] = r
	}
	for _, state := range []string{"yes", "pending", "deleted"} {
		if _, ok := rows[state]; !ok {
			t.Fatalf("no %s row among %v", state, res.Resources)
		}
	}
	return rows
}

// A subscription still pending confirmation, or deleted, has no
// subscription ARN: AWS puts the state word where the ARN goes. A console
// link built from the row's own key names a subscription that does not
// exist. Both catalog entries that list SNS subscriptions answer the same
// row with the same link.
func TestT11b_SNSSubscriptionConsoleLinkNamesNoMadeUpID(t *testing.T) {
	rows := t11bSubscriptionRows(t)
	for _, short := range []string{"sns-sub", "sns_subscriptions"} {
		td := catalog.FindAny(short)
		if td == nil || td.ConsoleURL == nil {
			t.Fatalf("%s has no ConsoleURL", short)
		}
		for _, state := range []string{"pending", "deleted"} {
			r := rows[state]
			u := td.ConsoleURL(r, "us-east-1", "123456789012")
			if strings.Contains(u, "#/subscription/"+state) || strings.Contains(u, r.ID) || strings.Contains(u, "PendingConfirmation") || strings.Contains(u, "Deleted") {
				t.Errorf("%s: %s row (ID %q) links to %q, a subscription id AWS never issued", short, state, r.ID, u)
			}
		}
		if u := td.ConsoleURL(rows["yes"], "us-east-1", "123456789012"); !strings.Contains(u, "#/subscription/"+t11bConfirmedARN) {
			t.Errorf("%s: confirmed row links to %q, want the subscription page of %s", short, u, t11bConfirmedARN)
		}
	}
}

// Rows of one SDK type are the same resource whichever list produced them,
// so their console link comes from one function. Two catalog entries that
// declare a common RowTypes element and hold different ConsoleURL functions
// can send the same row to two pages.
func TestT11b_EntriesSharingARowTypeShareTheirConsoleLink(t *testing.T) {
	defs := append(catalog.All(), catalog.AllChildren()...)
	byType := map[reflect.Type][]catalog.ResourceTypeDef{}
	for _, d := range defs {
		for _, rt := range d.RowTypes {
			byType[rt] = append(byType[rt], d)
		}
	}
	for rt, ds := range byType {
		for i := 1; i < len(ds); i++ {
			a, b := ds[0], ds[i]
			if t11bFuncPtr(a.ConsoleURL) != t11bFuncPtr(b.ConsoleURL) {
				t.Errorf("%s and %s both list %v rows and build the console link with different functions", a.ShortName, b.ShortName, rt)
			}
		}
	}
}

// A demo row carrying the stage-throttle, partial-job, orphan-volume, cluster
// or peering-state finding renders through the list and detail path the
// operator sees: the Status cell leads
// with the top finding's phrase, the colour is that finding's, and no
// Attention row restates the phrase or shows a Go bool or SDK enum. The rows
// of the same types that carry two findings go through the same check, so
// the top-finding choice is exercised rather than trivially true.
func TestT11bDemo_RewordedFindingsRenderThroughTheListAndDetail(t *testing.T) {
	witnesses := map[string][]domain.FindingCode{
		"apigw":    {"apigw.stage-config-issues"},
		"backup":   {"backup.job-partial"},
		"ebs":      {awsclient.CodeEBSOrphanUnattached},
		"ecs":      {"ecs.cluster-issue"},
		"vpc-peer": {"vpc-peer.warn.initiating", "vpc-peer.warn.expired", "vpc-peer.broken.rejected", "vpc-peer.broken.failed"},
	}
	multi := 0
	for short, codes := range witnesses {
		td, rows := t563Merged(t, short)
		for _, code := range codes {
			seen := false
			for _, r := range rows {
				if !slices.ContainsFunc(r.Findings, func(f domain.Finding) bool { return f.Code == code }) {
					continue
				}
				seen = true
				t563AssertWitnessRendered(t, td, rows, r)
				if len(r.Findings) > 1 {
					multi++
				}
			}
			if !seen {
				t.Errorf("%s: no demo row carries %s", short, code)
			}
		}
		for _, r := range rows {
			if len(r.Findings) > 1 {
				t563AssertWitnessRendered(t, td, rows, r)
				multi++
			}
		}
	}
	if multi == 0 {
		t.Error("no witness row carries two findings, so the top-finding choice is never exercised")
	}
}

func t11bFuncPtr(f any) uintptr {
	v := reflect.ValueOf(f)
	if v.IsNil() {
		return 0
	}
	return v.Pointer()
}
