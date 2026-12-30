package unit_test

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

type t7aDevCrossAccountLambda struct {
	awsclient.LambdaAPI
}

func (t7aDevCrossAccountLambda) GetPolicy(_ context.Context, _ *lambda.GetPolicyInput, _ ...func(*lambda.Options)) (*lambda.GetPolicyOutput, error) {
	return &lambda.GetPolicyOutput{Policy: aws.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Allow",` +
		`"Principal":{"AWS":"arn:aws:iam::210987654321:root"},"Action":"lambda:InvokeFunction","Resource":"*"}]}`)}, nil
}

func (t7aDevCrossAccountLambda) ListFunctionUrlConfigs(_ context.Context, _ *lambda.ListFunctionUrlConfigsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionUrlConfigsOutput, error) {
	return &lambda.ListFunctionUrlConfigsOutput{}, nil
}

func (t7aDevCrossAccountLambda) GetFunction(_ context.Context, _ *lambda.GetFunctionInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	return &lambda.GetFunctionOutput{Configuration: &lambdatypes.FunctionConfiguration{State: lambdatypes.StatePending}}, nil
}

// A policy that names an account, read where neither the session nor the
// function's ARN names the owning account, leaves the exposure read without
// a verdict: the mark is that read's, and the configuration read still
// answers for its own codes.
func TestT7aDev_UnknownOwnAccountMarksTheExposureReadAlone(t *testing.T) {
	const id = "acme-orders-handler"
	rows := []resource.Resource{{ID: id, Name: id, Type: "lambda", Fields: map[string]string{"function_name": id, "dlq_target_arn": "arn:aws:sqs:us-east-1:123456789012:acme-dlq"}}}
	res, err := awsclient.EnrichLambdaPosture(context.Background(), &awsclient.ServiceClients{Lambda: t7aDevCrossAccountLambda{}}, rows, nil)
	if err != nil {
		t.Fatalf("EnrichLambdaPosture: %v", err)
	}
	if got := res.TruncatedIDs[id]; got != awsclient.CheckOwnAccountUnknown {
		t.Errorf("TruncatedIDs[%s] = %q, want %q", id, got, awsclient.CheckOwnAccountUnknown)
	}
	if marks := res.Marks[id]; len(marks) != 1 || !slices.Contains(slices.Concat(slices.Collect(maps.Values(marks))...), awsclient.CheckOwnAccountUnknown) {
		t.Errorf("marks = %v, want one signal marked %q", marks, awsclient.CheckOwnAccountUnknown)
	}
	if !slices.Contains(res.Answered[id], awsclient.CodeLambdaStatePending) {
		t.Errorf("Answered[%s] = %v, want the configuration read's codes", id, res.Answered[id])
	}
	if !slices.ContainsFunc(res.Findings[id], func(f domain.Finding) bool { return f.Code == awsclient.CodeLambdaStatePending }) {
		t.Errorf("%s carries %v, want the pending finding the configuration read raised", id, res.Findings[id])
	}
}
