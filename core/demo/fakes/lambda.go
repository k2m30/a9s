// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fakes provides in-process fake implementations of AWS service
// interfaces for use in demo mode and tests.
package fakes

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/smithy-go"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// LambdaFake implements aws.LambdaAPI against fixture data loaded at construction time.
type LambdaFake struct {
	fix *fixtures.LambdaFixtures
}

// NewLambda constructs a LambdaFake backed by fixture data from the fixtures package.
func NewLambda() *LambdaFake {
	return &LambdaFake{fix: fixtures.NewLambdaFixtures()}
}

// ListFunctions answers without the lifecycle fields, as Lambda does;
// GetFunction serves them.
func (f *LambdaFake) ListFunctions(_ context.Context, _ *lambda.ListFunctionsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionsOutput, error) {
	fns := slices.Clone(f.fix.Functions)
	for i := range fns {
		fns[i].State = ""
		fns[i].StateReason = nil
		fns[i].StateReasonCode = ""
		fns[i].LastUpdateStatus = ""
		fns[i].LastUpdateStatusReason = nil
		fns[i].LastUpdateStatusReasonCode = ""
	}
	return &lambda.ListFunctionsOutput{Functions: fns}, nil
}

func (f *LambdaFake) ListEventSourceMappings(_ context.Context, input *lambda.ListEventSourceMappingsInput, _ ...func(*lambda.Options)) (*lambda.ListEventSourceMappingsOutput, error) {
	if input.EventSourceArn != nil {
		if err := validateARN(*input.EventSourceArn); err != nil {
			return nil, err
		}
	}
	// Like the real API, FunctionName takes a name or an ARN and narrows the
	// list to that function's mappings.
	source, fn := aws.ToString(input.EventSourceArn), aws.ToString(input.FunctionName)
	var filtered []lambdatypes.EventSourceMappingConfiguration
	for _, m := range f.fix.EventSourceMappings {
		fnARN := aws.ToString(m.FunctionArn)
		if source != "" && aws.ToString(m.EventSourceArn) != source {
			continue
		}
		if a, _ := arn.Parse(fnARN); fn != "" && fnARN != fn && a.Resource != "function:"+fn {
			continue
		}
		filtered = append(filtered, m)
	}
	return &lambda.ListEventSourceMappingsOutput{EventSourceMappings: filtered}, nil
}

// GetFunction resolves by bare function name or full ARN, matching the real
// Lambda API's dual-accepting FunctionName parameter — callers that only
// have a rotationLambdaARN (e.g. checkSecretsRole/checkSecretsSNS) must
// still resolve.
func (f *LambdaFake) GetFunction(_ context.Context, input *lambda.GetFunctionInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	name := aws.ToString(input.FunctionName)
	for _, fn := range f.fix.Functions {
		if aws.ToString(fn.FunctionName) != name && aws.ToString(fn.FunctionArn) != name {
			continue
		}
		bareName := aws.ToString(fn.FunctionName)
		code := &lambdatypes.FunctionCodeLocation{
			Location:       aws.String("https://s3.amazonaws.com/example-bucket/" + bareName + ".zip"),
			RepositoryType: aws.String("S3"),
		}
		if imageURI, ok := f.fix.ImageURIs[bareName]; ok {
			code.ImageUri = aws.String(imageURI)
			code.RepositoryType = aws.String("ECR")
			code.Location = nil
		}
		var concurrency *lambdatypes.Concurrency
		if reserved, ok := f.fix.ReservedConcurrency[bareName]; ok {
			concurrency = &lambdatypes.Concurrency{ReservedConcurrentExecutions: aws.Int32(reserved)}
		}
		return &lambda.GetFunctionOutput{
			Configuration: &fn,
			Code:          code,
			Concurrency:   concurrency,
		}, nil
	}
	return nil, &smithy.GenericAPIError{
		Code:    "ResourceNotFoundException",
		Message: "Function not found: " + name,
	}
}

// GetPolicy returns the fixture-registered resource policy for the function.
// A function with no registered policy answers ResourceNotFoundException,
// exactly as real Lambda does — that is the healthy shape, not an outage.
func (f *LambdaFake) GetPolicy(_ context.Context, input *lambda.GetPolicyInput, _ ...func(*lambda.Options)) (*lambda.GetPolicyOutput, error) {
	name := aws.ToString(input.FunctionName)
	if policy, ok := f.fix.Policies[name]; ok {
		return &lambda.GetPolicyOutput{Policy: aws.String(policy)}, nil
	}
	return nil, &smithy.GenericAPIError{
		Code:    "ResourceNotFoundException",
		Message: "The resource you requested does not exist.",
	}
}

// ListFunctionUrlConfigs returns the fixture-registered function URLs.
// Unlike GetPolicy, real Lambda answers with an empty list rather than an
// error when a function has none.
func (f *LambdaFake) ListFunctionUrlConfigs(_ context.Context, input *lambda.ListFunctionUrlConfigsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionUrlConfigsOutput, error) {
	name := aws.ToString(input.FunctionName)
	return &lambda.ListFunctionUrlConfigsOutput{FunctionUrlConfigs: f.fix.FunctionURLConfigs[name]}, nil
}

// ListFunctionEventInvokeConfigs returns the fixture-registered asynchronous
// invocation configs; a function with none answers an empty list.
func (f *LambdaFake) ListFunctionEventInvokeConfigs(_ context.Context, input *lambda.ListFunctionEventInvokeConfigsInput, _ ...func(*lambda.Options)) (*lambda.ListFunctionEventInvokeConfigsOutput, error) {
	name := aws.ToString(input.FunctionName)
	return &lambda.ListFunctionEventInvokeConfigsOutput{FunctionEventInvokeConfigs: f.fix.EventInvokeConfigs[name]}, nil
}

func (f *LambdaFake) ListTags(_ context.Context, input *lambda.ListTagsInput, _ ...func(*lambda.Options)) (*lambda.ListTagsOutput, error) {
	if input == nil || input.Resource == nil {
		// No specific ARN requested — surface any fixture-registered tag set
		// so smoke tests on the fake itself can assert real tag data exists.
		for _, tags := range f.fix.Tags {
			return &lambda.ListTagsOutput{Tags: tags}, nil
		}
		return &lambda.ListTagsOutput{Tags: map[string]string{}}, nil
	}
	arn := aws.ToString(input.Resource)
	for _, fn := range f.fix.Functions {
		if aws.ToString(fn.FunctionArn) != arn {
			continue
		}
		if tags, ok := f.fix.Tags[aws.ToString(fn.FunctionName)]; ok {
			return &lambda.ListTagsOutput{Tags: tags}, nil
		}
		break
	}
	return &lambda.ListTagsOutput{Tags: map[string]string{}}, nil
}
