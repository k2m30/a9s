package unit_test

import (
	"slices"
	"testing"

	"github.com/k2m30/a9s/v3/core/resource"
)

// t261b1Open is the open detail of the demo row of typ with this ID, after its
// detail reads answered.
func t261b1Open(t *testing.T, typ, id string) (t261Page, resource.Resource) {
	t.Helper()
	rows := t261Rows(t)[typ]
	i := slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == id })
	if i < 0 {
		t.Fatalf("the demo has no %s %s", typ, id)
	}
	enrich := resource.GetDetailEnricher(typ)
	if enrich == nil {
		t.Fatalf("%s makes no detail read", typ)
	}
	dctx, _ := t261Demo()
	page := t261Open(t, typ, rows[i])
	enriched, err := enrich(t.Context(), dctx, rows[i])
	if err != nil {
		t.Fatalf("%s %s: %v", typ, id, err)
	}
	page.handle(enriched, nil)
	return page, enriched
}

// A revision's definition is read once per session, but a refusal is not the
// session's answer: once the permission is corrected, Ctrl+R shows it.
func TestT261_ECSService_RefreshAsksARefusedTaskDefinitionAgain(t *testing.T) {
	const typ = "ecs-svc"
	rows := t261Rows(t)[typ]
	row := rows[slices.IndexFunc(rows, func(r resource.Resource) bool { return r.ID == "acme-services/api-gateway" })]
	enrich := resource.GetDetailEnricher(typ)
	if enrich == nil {
		t.Fatalf("%s makes no detail read", typ)
	}
	dctx, inj := t261Demo()
	inj.fail = t576DenyOp("DescribeTaskDefinition")
	page := t261Open(t, typ, row)
	refused, err := enrich(t.Context(), dctx, row)
	page.handle(refused, err)
	page.wantNotRead(t, "TaskRoleArn", "not authorized")

	inj.fail, inj.calls, dctx.SkipCache = nil, nil, true
	again, err := enrich(t.Context(), dctx, refused)
	page.handle(again, err)
	page.wantShown(t, "TaskRoleArn", "acme-lambda-execution")
}

// What the deployment runs is the task definition the service names.
func TestT261_ECSService_ShowsWhatItsTaskDefinitionRuns(t *testing.T) {
	page, _ := t261b1Open(t, "ecs-svc", "acme-services/api-gateway")
	for _, want := range []string{"acme/api-service:latest", "node", "curl -f http://localhost:8080/health", "8080", "/ecs/api-gateway"} {
		page.wantShown(t, "ContainerDefinitions", want)
	}
	page.wantShown(t, "TaskRoleArn", "acme-lambda-execution")
	page.wantShown(t, "ExecutionRoleArn", "acme-ci-deploy-role")
}

const t261b1StoppedTask = "a1b2c3d4e5f6a1b2c3d4e5f6"

// A stopped task was told to run what its own revision says.
func TestT261_ECSTask_ShowsWhatAStoppedTaskWasToldToRun(t *testing.T) {
	page, _ := t261b1Open(t, "ecs-task", t261b1StoppedTask)
	page.wantShown(t, "LastStatus", "stopped")
	for _, want := range []string{"acme/api-service:latest", "server.js", "curl -f", "8080", "/ecs/api-gateway"} {
		page.wantShown(t, "ContainerDefinitions", want)
	}
	page.wantShown(t, "TaskRoleArn", "acme-lambda-execution")
}

// The same task reached from its service answers the same question.
func TestT261_ECSServiceTasks_ShowsWhatAStoppedTaskWasToldToRun(t *testing.T) {
	page, _ := t261b1Open(t, "ecs_tasks", t261b1StoppedTask)
	for _, want := range []string{"acme/api-service:latest", "server.js", "curl -f", "8080", "/ecs/api-gateway"} {
		page.wantShown(t, "ContainerDefinitions", want)
	}
	page.wantShown(t, "TaskRoleArn", "acme-lambda-execution")
}

// ListExecutions returns neither the error nor the input.
func TestT261_SFNExecution_ShowsWhyItFailedAndWithWhichInput(t *testing.T) {
	page, _ := t261b1Open(t, "sfn_executions", "exec-2026-0322-0200-b2c3d4e5")
	page.wantShown(t, "Error", "ECS.AmazonECSException")
	page.wantShown(t, "Cause", "CannotPullContainerError")
	page.wantShown(t, "Input", "ORD-88213")
	page.wantShown(t, "RedriveStatus", "redrivable")
}

const t261b1OrderQueueSub = "arn:aws:sns:us-east-1:123456789012:order-events:c3d4e5f6-a7b8-9012-cdef-123456789012"

// A filter policy drops messages that do not match it, and a redrive policy
// says where the undeliverable ones went.
func TestT261_SNSSubscription_ShowsWhyItMissesMessages(t *testing.T) {
	page, _ := t261b1Open(t, "sns-sub", t261b1OrderQueueSub)
	page.wantShown(t, "FilterPolicy", "order.created")
	page.wantShown(t, "FilterPolicyScope", "MessageAttributes")
	page.wantShown(t, "RawMessageDelivery", "true")
	page.wantShown(t, "RedrivePolicy", "data-pipeline-dlq")
}

// An unconfirmed subscription has no ARN to ask by: nothing is read and nothing
// fails.
func TestT261_SNSSubscription_PendingConfirmationReadsNothing(t *testing.T) {
	const typ = "sns-sub"
	rows := t261Rows(t)[typ]
	i := slices.IndexFunc(rows, func(r resource.Resource) bool {
		return r.Fields["confirmed"] == "false" && r.Fields["subscription_arn"] == ""
	})
	if i < 0 {
		t.Fatal("the demo has no pending subscription")
	}
	enrich := resource.GetDetailEnricher(typ)
	if enrich == nil {
		t.Fatalf("%s makes no detail read", typ)
	}
	dctx, inj := t261Demo()
	if _, err := enrich(t.Context(), dctx, rows[i]); err != nil || len(inj.calls) != 0 {
		t.Errorf("a pending subscription answers %v after calls %v, want neither", err, inj.calls)
	}
}

// The same subscription reached from its topic answers the same question.
func TestT261_SNSTopicSubscriptions_ShowsWhyItMissesMessages(t *testing.T) {
	page, _ := t261b1Open(t, "sns_subscriptions", t261b1OrderQueueSub)
	page.wantShown(t, "FilterPolicy", "order.created")
	page.wantShown(t, "FilterPolicyScope", "MessageAttributes")
	page.wantShown(t, "RawMessageDelivery", "true")
	page.wantShown(t, "RedrivePolicy", "data-pipeline-dlq")
}
