// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwv1types "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
)

// apigwGetResourcesLimit is the largest page GetResources accepts.
const apigwGetResourcesLimit = 500

// apigwRESTResources is every caller's read of a REST API's resources with
// their methods embedded.
func apigwRESTResources(ctx context.Context, api APIGatewayV1GetResourcesAPI, apiID string) ([]apigwv1types.Resource, bool, error) {
	return PageAll(ctx, PerParentPageCap, func(ctx context.Context, position *string) ([]apigwv1types.Resource, *string, error) {
		out, err := api.GetResources(ctx, &apigateway.GetResourcesInput{
			RestApiId: aws.String(apiID),
			Embed:     []string{"methods"},
			Limit:     aws.Int32(apigwGetResourcesLimit),
			Position:  position,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.Items, out.Position, nil
	})
}

// apigwDeployedMethods maps each deployment the stages send calls to (a
// stage's own and its canary's) to the methods it serves, read once per
// deployment: GetDeployment with the "apisummary" embed returns "a
// summary of the RestApi at the date and time that the deployment resource
// was created", path by path and verb by verb. The error joins the reads that
// failed; the deployments that answered stand beside it.
func apigwDeployedMethods(ctx context.Context, api APIGatewayV1GetDeploymentAPI, apiID string, stages []apigwv1types.Stage) (map[string]map[string]map[string]apigwv1types.MethodSnapshot, error) {
	deployed := map[string]map[string]map[string]apigwv1types.MethodSnapshot{}
	var errs []error
	for _, got := range readEach(ctx, distinct(apigwStageDeployments(stages)), func(ctx context.Context, id string) (map[string]map[string]apigwv1types.MethodSnapshot, error) {
		out, err := api.GetDeployment(ctx, &apigateway.GetDeploymentInput{RestApiId: aws.String(apiID), DeploymentId: aws.String(id), Embed: []string{"apisummary"}})
		if err != nil {
			return nil, err
		}
		if out == nil || out.ApiSummary == nil {
			return nil, UnusableAnswerErr{Call: "GetDeployment", Field: "apiSummary"}
		}
		return out.ApiSummary, nil
	}) {
		deployed[got.item] = got.answer
		if got.err != nil {
			errs = append(errs, got.err)
		}
	}
	return deployed, errors.Join(errs...)
}

func apigwStageDeployments(stages []apigwv1types.Stage) []string {
	var out []string
	for _, st := range stages {
		out = append(out, apigwServedDeployments(st)...)
	}
	return out
}
