// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwv1types "github.com/aws/aws-sdk-go-v2/service/apigateway/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// APIGWV1Fake implements aws.APIGatewayV1API plus the REST calls the issue
// enricher and the related panel reach by type assertion. The four REST posture rows
// have no v2 equivalent, so demo mode serves REST APIs to demonstrate them.
type APIGWV1Fake struct {
	fix *fixtures.APIGWV1Fixtures
}

// NewAPIGWV1 constructs an APIGWV1Fake backed by the REST-lane fixtures.
func NewAPIGWV1() *APIGWV1Fake { return &APIGWV1Fake{fix: fixtures.NewAPIGWV1Fixtures()} }

func (f *APIGWV1Fake) GetRestApis(_ context.Context, _ *apigateway.GetRestApisInput, _ ...func(*apigateway.Options)) (*apigateway.GetRestApisOutput, error) {
	return &apigateway.GetRestApisOutput{Items: f.fix.RestApis}, nil
}

func (f *APIGWV1Fake) GetAuthorizers(_ context.Context, input *apigateway.GetAuthorizersInput, _ ...func(*apigateway.Options)) (*apigateway.GetAuthorizersOutput, error) {
	var id string
	if input != nil && input.RestApiId != nil {
		id = *input.RestApiId
	}
	return &apigateway.GetAuthorizersOutput{Items: f.fix.Authorizers[id]}, nil
}

func (f *APIGWV1Fake) GetStages(_ context.Context, input *apigateway.GetStagesInput, _ ...func(*apigateway.Options)) (*apigateway.GetStagesOutput, error) {
	var id string
	if input != nil && input.RestApiId != nil {
		id = *input.RestApiId
	}
	if !f.hasRestAPI(id) {
		return nil, &apigwv1types.NotFoundException{Message: notFoundMessage("RestApi", id)}
	}
	stages := f.fix.Stages[id]
	if stages == nil {
		stages = []apigwv1types.Stage{}
	}
	return &apigateway.GetStagesOutput{Item: stages}, nil
}

// GetResources answers a REST API's root resource and the fixture resources
// below it, their methods embedded as the "methods" embed asks.
func (f *APIGWV1Fake) GetResources(_ context.Context, input *apigateway.GetResourcesInput, _ ...func(*apigateway.Options)) (*apigateway.GetResourcesOutput, error) {
	id := aws.ToString(input.RestApiId)
	if !f.hasRestAPI(id) {
		return nil, &apigwv1types.NotFoundException{Message: notFoundMessage("RestApi", id)}
	}
	root := apigwv1types.Resource{Id: aws.String(id + "-root"), Path: aws.String("/")}
	return &apigateway.GetResourcesOutput{Items: append([]apigwv1types.Resource{root}, f.fix.Resources[id]...)}, nil
}

// GetDeployment answers a deployment of a REST API. With the "apisummary"
// embed it serves the fixture methods: every demo stage deploys what the
// API defines.
func (f *APIGWV1Fake) GetDeployment(_ context.Context, input *apigateway.GetDeploymentInput, _ ...func(*apigateway.Options)) (*apigateway.GetDeploymentOutput, error) {
	id := aws.ToString(input.RestApiId)
	if !f.hasRestAPI(id) {
		return nil, &apigwv1types.NotFoundException{Message: notFoundMessage("RestApi", id)}
	}
	out := &apigateway.GetDeploymentOutput{Id: input.DeploymentId}
	if !slices.Contains(input.Embed, "apisummary") {
		return out, nil
	}
	out.ApiSummary = map[string]map[string]apigwv1types.MethodSnapshot{"/": {}}
	for _, r := range f.fix.Resources[id] {
		methods := map[string]apigwv1types.MethodSnapshot{}
		for verb, m := range r.ResourceMethods {
			methods[verb] = apigwv1types.MethodSnapshot{AuthorizationType: m.AuthorizationType, ApiKeyRequired: aws.ToBool(m.ApiKeyRequired)}
		}
		out.ApiSummary[aws.ToString(r.Path)] = methods
	}
	return out, nil
}

// GetVpcLinks answers the account's REST VPC links: none in the demo.
func (f *APIGWV1Fake) GetVpcLinks(_ context.Context, _ *apigateway.GetVpcLinksInput, _ ...func(*apigateway.Options)) (*apigateway.GetVpcLinksOutput, error) {
	return &apigateway.GetVpcLinksOutput{Items: []apigwv1types.VpcLink{}}, nil
}

// GetBasePathMappings serves no base path mappings: the demo's custom
// domains are Regional and route through GetApiMappings or routing rules.
func (f *APIGWV1Fake) GetBasePathMappings(_ context.Context, _ *apigateway.GetBasePathMappingsInput, _ ...func(*apigateway.Options)) (*apigateway.GetBasePathMappingsOutput, error) {
	return &apigateway.GetBasePathMappingsOutput{}, nil
}

// hasRestAPI reports whether the fixtures register this REST API id.
func (f *APIGWV1Fake) hasRestAPI(id string) bool {
	return slices.ContainsFunc(f.fix.RestApis, func(a apigwv1types.RestApi) bool {
		return aws.ToString(a.Id) == id
	})
}
