// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	cptypes "github.com/aws/aws-sdk-go-v2/service/codepipeline/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// PipelineEnriched wraps cptypes.PipelineSummary with what its declaration says
// it runs, from where and to where.
type PipelineEnriched struct {
	cptypes.PipelineSummary
	RoleArn        *string                               `json:"RoleArn,omitempty" yaml:"RoleArn,omitempty"`
	ArtifactStore  *cptypes.ArtifactStore                `json:"ArtifactStore,omitempty" yaml:"ArtifactStore,omitempty"`
	ArtifactStores map[string]cptypes.ArtifactStore      `json:"ArtifactStores,omitempty" yaml:"ArtifactStores,omitempty"`
	Triggers       []cptypes.PipelineTriggerDeclaration  `json:"Triggers,omitempty" yaml:"Triggers,omitempty"`
	Variables      []cptypes.PipelineVariableDeclaration `json:"Variables,omitempty" yaml:"Variables,omitempty"`
	Stages         []cptypes.StageDeclaration            `json:"Stages,omitempty" yaml:"Stages,omitempty"`
}

func enrichPipeline(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[PipelineEnriched]{
		id: func(p PipelineEnriched, _ resource.Resource) (string, error) {
			return firstID("pipeline has no name", p.Name)
		},
		reads: []detailRead[PipelineEnriched]{{
			op: "GetPipeline", members: []string{"RoleArn", "ArtifactStore", "ArtifactStores", "Triggers", "Variables", "Stages"},
			read: readWith(func(c *ServiceClients) any { return c.CodePipeline }, func(ctx context.Context, api CodePipelineGetPipelineAPI, id string, p *PipelineEnriched) error {
				d, err := pipelineDeclarationOf(ctx, api, id)
				if err != nil {
					return err
				}
				p.RoleArn, p.ArtifactStore, p.ArtifactStores = d.RoleArn, d.ArtifactStore, d.ArtifactStores
				p.Triggers, p.Variables, p.Stages = d.Triggers, d.Variables, d.Stages
				return nil
			}),
		}},
	})
}
