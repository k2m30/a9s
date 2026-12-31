// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwv1types "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	apigwv2types "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// RESTStageRow is what a REST API stage says about the requests it serves.
type RESTStageRow struct {
	StageName         *string
	DeploymentId      *string                               `json:"DeploymentId,omitempty" yaml:"DeploymentId,omitempty"`
	MethodSettings    map[string]apigwv1types.MethodSetting `json:"MethodSettings,omitempty" yaml:"MethodSettings,omitempty"`
	AccessLogSettings *apigwv1types.AccessLogSettings       `json:"AccessLogSettings,omitempty" yaml:"AccessLogSettings,omitempty"`
	Variables         map[string]string                     `json:"Variables,omitempty" yaml:"Variables,omitempty"`
}

// HTTPStageRow is RESTStageRow for an HTTP or WebSocket API stage.
type HTTPStageRow struct {
	StageName                   *string
	DeploymentId                *string                               `json:"DeploymentId,omitempty" yaml:"DeploymentId,omitempty"`
	LastDeploymentStatusMessage *string                               `json:"LastDeploymentStatusMessage,omitempty" yaml:"LastDeploymentStatusMessage,omitempty"`
	DefaultRouteSettings        *apigwv2types.RouteSettings           `json:"DefaultRouteSettings,omitempty" yaml:"DefaultRouteSettings,omitempty"`
	RouteSettings               map[string]apigwv2types.RouteSettings `json:"RouteSettings,omitempty" yaml:"RouteSettings,omitempty"`
	AccessLogSettings           *apigwv2types.AccessLogSettings       `json:"AccessLogSettings,omitempty" yaml:"AccessLogSettings,omitempty"`
	StageVariables              map[string]string                     `json:"StageVariables,omitempty" yaml:"StageVariables,omitempty"`
}

// RestAPIEnriched wraps a REST API with its stages.
type RestAPIEnriched struct {
	apigwv1types.RestApi
	Stages []RESTStageRow `json:"Stages,omitempty" yaml:"Stages,omitempty"`
}

// HTTPAPIEnriched wraps an HTTP or WebSocket API with its stages.
type HTTPAPIEnriched struct {
	apigwv2types.Api
	Stages []HTTPStageRow `json:"Stages,omitempty" yaml:"Stages,omitempty"`
}

func enrichAPIGateway(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res,
		detailEnrichSpec[RestAPIEnriched]{
			id: func(a RestAPIEnriched, _ resource.Resource) (string, error) {
				return firstID("REST API has no ID", a.Id)
			},
			reads: []detailRead[RestAPIEnriched]{{
				op: "GetStages", members: []string{"Stages"},
				read: readWith(func(c *ServiceClients) any { return c.APIGatewayV1 }, func(ctx context.Context, api APIGatewayV1GetStagesAPI, id string, a *RestAPIEnriched) error {
					out, err := api.GetStages(ctx, &apigateway.GetStagesInput{RestApiId: &id})
					if err != nil {
						return err
					}
					for _, s := range out.Item {
						a.Stages = append(a.Stages, RESTStageRow{s.StageName, s.DeploymentId, s.MethodSettings, s.AccessLogSettings, s.Variables})
					}
					return nil
				}),
			}},
		},
		detailEnrichSpec[HTTPAPIEnriched]{
			id: func(a HTTPAPIEnriched, _ resource.Resource) (string, error) {
				return firstID("API has no ID", a.ApiId)
			},
			reads: []detailRead[HTTPAPIEnriched]{{
				op: "GetStages", members: []string{"Stages"},
				read: readWith(func(c *ServiceClients) any { return c.APIGatewayV2 }, func(ctx context.Context, api APIGatewayV2GetStagesAPI, id string, a *HTTPAPIEnriched) error {
					stages, err := detailWalk(PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]apigwv2types.Stage, *string, error) {
						out, err := api.GetStages(ctx, &apigatewayv2.GetStagesInput{ApiId: &id, NextToken: token})
						if err != nil {
							return nil, nil, err
						}
						return out.Items, out.NextToken, nil
					}))
					for _, s := range stages {
						a.Stages = append(a.Stages, HTTPStageRow{s.StageName, s.DeploymentId, s.LastDeploymentStatusMessage, s.DefaultRouteSettings, s.RouteSettings, s.AccessLogSettings, s.StageVariables})
					}
					return err
				}),
			}},
		})
}
