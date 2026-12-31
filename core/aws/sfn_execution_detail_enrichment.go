// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// ExecutionEnriched wraps sfntypes.ExecutionListItem with what only
// DescribeExecution returns.
type ExecutionEnriched struct {
	sfntypes.ExecutionListItem
	Error         *string                         `json:"Error,omitempty" yaml:"Error,omitempty"`
	Cause         *string                         `json:"Cause,omitempty" yaml:"Cause,omitempty"`
	Input         any                             `json:"Input,omitempty" yaml:"Input,omitempty"`
	Output        any                             `json:"Output,omitempty" yaml:"Output,omitempty"`
	RedriveStatus sfntypes.ExecutionRedriveStatus `json:"RedriveStatus,omitempty" yaml:"RedriveStatus,omitempty"`
}

func enrichSfnExecution(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[ExecutionEnriched]{
		id: func(e ExecutionEnriched, _ resource.Resource) (string, error) {
			return firstID("execution has no ARN", e.ExecutionArn)
		},
		reads: []detailRead[ExecutionEnriched]{{
			op: "DescribeExecution", members: []string{"Error", "Cause", "Input", "Output", "RedriveStatus"},
			read: readWith(func(c *ServiceClients) any { return c.SFN }, func(ctx context.Context, api SFNDescribeExecutionAPI, id string, e *ExecutionEnriched) error {
				// An express execution's ARN has the resource part
				// express:<machine>:<run>:<id>, a standard one's
				// execution:<machine>:<run>. DescribeExecution answers an express execution only when a
				// Map Run dispatched it.
				if parsed, err := arn.Parse(id); err == nil && strings.HasPrefix(parsed.Resource, "express:") && e.MapRunArn == nil {
					return nil
				}
				out, err := api.DescribeExecution(ctx, &sfn.DescribeExecutionInput{ExecutionArn: &id})
				if err != nil {
					return err
				}
				e.Error, e.Cause, e.RedriveStatus = out.Error, out.Cause, out.RedriveStatus
				if out.Input != nil {
					e.Input = parseJSONOrRaw(*out.Input)
				}
				if out.Output != nil {
					e.Output = parseJSONOrRaw(*out.Output)
				}
				return nil
			}),
		}},
	})
}
