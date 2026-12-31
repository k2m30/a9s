// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// FunctionEnriched wraps lambdatypes.FunctionConfiguration — GetFunction's
// Configuration replaces the list-level one entirely (it carries
// State/StateReason/LastUpdateStatus* fields the list call omits) — plus the
// Code/Concurrency fields only GetFunction returns.
type FunctionEnriched struct {
	lambdatypes.FunctionConfiguration
	Code        *lambdatypes.FunctionCodeLocation `json:"Code,omitempty" yaml:"Code,omitempty"`
	Concurrency *lambdatypes.Concurrency          `json:"Concurrency,omitempty" yaml:"Concurrency,omitempty"`
}

// enrichLambda fetches the full function configuration (including
// deployment state) plus code location and reserved concurrency via
// GetFunction. Uncached: a single cheap call, and State/StateReason/
// LastUpdateStatus* are exactly the fields that change during a deploy —
// the moment an operator is most likely to open this detail view.
func enrichLambda(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[FunctionEnriched]{
		id: func(f FunctionEnriched, _ resource.Resource) (string, error) {
			return firstID("function has no name or ARN", f.FunctionName, f.FunctionArn)
		},
		reads: []detailRead[FunctionEnriched]{{
			op: "GetFunction",
			// The members after FunctionConfiguration that it holds are the
			// ones ListFunctions leaves out, named so that each says so when
			// the read failed.
			members: []string{
				"FunctionConfiguration", "State", "StateReason", "StateReasonCode",
				"LastUpdateStatus", "LastUpdateStatusReason", "LastUpdateStatusReasonCode",
				"Code", "Concurrency",
			},
			read: readWith(func(c *ServiceClients) any { return c.Lambda }, func(ctx context.Context, api LambdaGetFunctionAPI, id string, f *FunctionEnriched) error {
				out, err := api.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: &id})
				if err != nil {
					return err
				}
				if out.Configuration != nil {
					f.FunctionConfiguration = *out.Configuration
				}
				f.Code, f.Concurrency = out.Code, out.Concurrency
				return nil
			}),
		}},
	})
}
