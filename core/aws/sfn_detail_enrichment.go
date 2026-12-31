// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// StateMachineEnriched wraps sfntypes.StateMachineListItem with the fields
// only DescribeStateMachine returns (Status, RoleArn, Definition). Embedding
// promotes all list-level SDK fields so YAML/JSON views render full
// state-machine metadata alongside the detail fields.
type StateMachineEnriched struct {
	sfntypes.StateMachineListItem
	Status     sfntypes.StateMachineStatus `json:"Status,omitempty" yaml:"Status,omitempty"`
	RoleArn    *string                     `json:"RoleArn,omitempty" yaml:"RoleArn,omitempty"`
	Definition any                         `json:"Definition,omitempty" yaml:"Definition,omitempty"`
}

// enrichSfn resolves the ASL definition, status, and execution role for a
// Step Functions state machine via DescribeStateMachine. Uncached, unlike
// cfn/policy: the ARN is stable across a redeploy (UpdateStateMachine keeps
// it), so a session cache would serve a stale ASL definition and status
// exactly while an operator is watching a deploy — the one moment this
// detail view matters most. DescribeStateMachine is a single cheap call
// (the same reasoning that keeps lambda's GetFunction uncached), so paying
// it on every detail open is the right trade (docs/architecture.md, On-Demand
// detail enrichment).
func enrichSfn(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[StateMachineEnriched]{
		id: func(m StateMachineEnriched, _ resource.Resource) (string, error) {
			return firstID("state machine has no ARN", m.StateMachineArn)
		},
		reads: []detailRead[StateMachineEnriched]{{
			op: "DescribeStateMachine", members: []string{"Status", "RoleArn", "Definition"},
			read: readWith(func(c *ServiceClients) any { return c.SFN }, func(ctx context.Context, api SFNDescribeStateMachineAPI, id string, m *StateMachineEnriched) error {
				out, err := api.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: &id})
				if err != nil {
					return err
				}
				m.Status, m.RoleArn = out.Status, out.RoleArn
				if out.Definition != nil {
					m.Definition = parseJSONOrRaw(*out.Definition)
				}
				return nil
			}),
		}},
	})
}
