// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwv1types "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
)

// API Gateway quota: "GetResources | 5 requests every 2 seconds per account |
// can't be increased" (API Gateway Developer Guide, "Amazon API Gateway
// quotas"). The SDK retryer absorbs a throttle now and then; a Wave 2 pass
// that sends one call per REST API at row parallelism would spend its retries
// on the quota and mark the rows not inspected.
const (
	apigwGetResourcesCalls  = 5
	apigwGetResourcesWindow = 2 * time.Second
	apigwGetResourcesLimit  = 500
)

// callWindow hands each call a send time: now, or the moment the n-th call
// before it leaves the window, so calls already waiting keep their order. A
// call whose context ends while it waits gives its time back: it is never
// sent, so it holds no place in the window.
type callWindow struct {
	mu       sync.Mutex
	reserved []time.Time
}

func (w *callWindow) admit(ctx context.Context, n int, per time.Duration) error {
	w.mu.Lock()
	now := time.Now()
	live := 0
	for _, t := range w.reserved {
		if t.Add(per).After(now) {
			w.reserved[live] = t
			live++
		}
	}
	w.reserved = w.reserved[:live]
	at := now
	if live >= n {
		if free := w.reserved[live-n].Add(per); free.After(at) {
			at = free
		}
	}
	// Times stay in order, so the n-th reservation before a new one is the
	// one that bounds it even after cancellations took others out.
	if live > 0 && w.reserved[live-1].After(at) {
		at = w.reserved[live-1]
	}
	w.reserved = append(w.reserved, at)
	w.mu.Unlock()

	wait := time.Until(at)
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		w.mu.Lock()
		if i := slices.Index(w.reserved, at); i >= 0 {
			w.reserved = append(w.reserved[:i], w.reserved[i+1:]...)
		}
		w.mu.Unlock()
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// apigwRESTResources is every caller's read of a REST API's resources with
// their methods embedded, at the largest page GetResources accepts and inside
// the account's GetResources quota, which the issue enricher and the related
// panel share through the client set.
func apigwRESTResources(ctx context.Context, c *ServiceClients, api APIGatewayV1GetResourcesAPI, apiID string) ([]apigwv1types.Resource, bool, error) {
	return PageAll(ctx, PerParentPageCap, func(ctx context.Context, position *string) ([]apigwv1types.Resource, *string, error) {
		// The quota is the service's: a substitute client answers none.
		if _, sdk := api.(*apigateway.Client); sdk {
			if err := c.apigwResources.admit(ctx, apigwGetResourcesCalls, apigwGetResourcesWindow); err != nil {
				return nil, nil, err
			}
		}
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
// was created", path by path and verb by verb. GetDeployment has no quota of
// its own; it shares the account's total for every other operation, which
// the SDK retryer absorbs.
func apigwDeployedMethods(ctx context.Context, api APIGatewayV1GetDeploymentAPI, apiID string, stages []apigwv1types.Stage) (map[string]map[string]map[string]apigwv1types.MethodSnapshot, error) {
	deployed := map[string]map[string]map[string]apigwv1types.MethodSnapshot{}
	for _, id := range apigwStageDeployments(stages) {
		if _, seen := deployed[id]; seen {
			continue
		}
		out, err := api.GetDeployment(ctx, &apigateway.GetDeploymentInput{RestApiId: aws.String(apiID), DeploymentId: aws.String(id), Embed: []string{"apisummary"}})
		if err != nil {
			return nil, err
		}
		if out == nil || out.ApiSummary == nil {
			return nil, UnusableAnswerErr{Call: "GetDeployment", Field: "apiSummary"}
		}
		deployed[id] = out.ApiSummary
	}
	return deployed, nil
}

func apigwStageDeployments(stages []apigwv1types.Stage) []string {
	var out []string
	for _, st := range stages {
		out = append(out, apigwServedDeployments(st)...)
	}
	return out
}
