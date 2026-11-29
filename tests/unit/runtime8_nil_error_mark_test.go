// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// An answer with no error is not a failure: a service that answered without the
// field a read needs gives the row a cause to state.
package unit_test

import (
	"context"
	"go/ast"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
)

// exprText renders an expression back to source for the failure message.
func exprText(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.BinaryExpr:
		return exprText(v.X) + " " + v.Op.String() + " " + exprText(v.Y)
	case *ast.SelectorExpr:
		return exprText(v.X) + "." + v.Sel.Name
	case *ast.Ident:
		return v.Name
	case *ast.CallExpr:
		return exprText(v.Fun) + "(…)"
	}
	return "…"
}

// nilErrorECS answers DescribeTasks with one running task and then answers
// DescribeTaskDefinition with an output that carries no TaskDefinition and no
// error — the shape the row is about: the service replied, and the reply is
// missing the field the enricher needs.
type nilErrorECS struct {
	awsclient.ECSAPI
	taskID string
}

func (f *nilErrorECS) DescribeTasks(_ context.Context, _ *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	return &ecs.DescribeTasksOutput{Tasks: []ecstypes.Task{{
		TaskArn:           aws.String("arn:aws:ecs:us-east-1:123456789012:task/example-cluster/" + f.taskID),
		TaskDefinitionArn: aws.String("arn:aws:ecs:us-east-1:123456789012:task-definition/example:7"),
		LastStatus:        aws.String("RUNNING"),
	}}}, nil
}

func (f *nilErrorECS) DescribeTaskDefinition(_ context.Context, _ *ecs.DescribeTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DescribeTaskDefinitionOutput, error) {
	return &ecs.DescribeTaskDefinitionOutput{}, nil
}

// TestECSTaskRow_MarkedWithoutAnErrorStillNamesItsReason is the behavioural
// half. The row is uninspected either way; what it must not do is say it does
// not know why.
func TestECSTaskRow_MarkedWithoutAnErrorStillNamesItsReason(t *testing.T) {
	const taskID = "abc12345678901234567890123456789012"
	clients := &awsclient.ServiceClients{ECS: &nilErrorECS{taskID: taskID}}
	resources := []resource.Resource{{
		ID:   taskID,
		Name: taskID,
		Fields: map[string]string{
			"cluster":         "arn:aws:ecs:us-east-1:123456789012:cluster/example-cluster",
			"task_id":         taskID,
			"task_definition": "arn:aws:ecs:us-east-1:123456789012:task-definition/example:7",
		},
	}}

	result, err := awsclient.EnrichECSTasks(context.Background(), clients, resources, nil)

	check, marked := result.TruncatedIDs[taskID]
	if !marked {
		t.Fatalf("the task whose definition came back without its TaskDefinition is not marked uninspected: %v", result.TruncatedIDs)
	}
	if !strings.Contains(check, "DescribeTaskDefinition") {
		t.Errorf("the row's check is %q — it names nothing, because the reason was handed to the recorder "+
			"as a nil error; the call that answered without the field is DescribeTaskDefinition", check)
	}
	if err != nil && strings.Contains(err.Error(), "no reason given") {
		t.Errorf("the aggregate reads %q — a9s knows why this row was skipped and says it does not", err)
	}
}
