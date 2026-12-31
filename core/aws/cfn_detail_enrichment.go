// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// StackEnriched wraps cfntypes.Stack with the template body GetTemplate
// returns. Embedding promotes all SDK fields so YAML/JSON views render full
// stack metadata alongside the template.
type StackEnriched struct {
	cfntypes.Stack
	TemplateBody any `json:"TemplateBody,omitempty" yaml:"TemplateBody,omitempty"`
}

// enrichCfn fetches the template body for a CloudFormation stack via
// GetTemplate. Session-cached with a version-aware key: cacheKey folds in
// the list row's LastUpdatedTime (falling back to CreationTime), so a stack
// updated in-session gets a new key on its next refreshed list row — a
// natural cache miss that forces a fresh GetTemplate instead of serving a
// pre-update template. Stale entries under the old version's key are never
// evicted, but that's bounded and small per session (docs/architecture.md
// "On-Demand detail enrichment").
func enrichCfn(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[StackEnriched]{
		// StackId is stable across renames.
		id: func(s StackEnriched, _ resource.Resource) (string, error) {
			return firstID("stack has no identifier", s.StackId, s.StackName)
		},
		reads: []detailRead[StackEnriched]{{
			op: "GetTemplate", members: []string{"TemplateBody"},
			cacheKey: func(id string, s StackEnriched) string {
				version := s.CreationTime
				if s.LastUpdatedTime != nil {
					version = s.LastUpdatedTime
				}
				var unix int64
				if version != nil {
					unix = version.Unix()
				}
				return "cfn:" + id + ":" + strconv.FormatInt(unix, 10)
			},
			read: readWith(func(c *ServiceClients) any { return c.CloudFormation }, func(ctx context.Context, api CFNGetTemplateAPI, id string, s *StackEnriched) error {
				out, err := api.GetTemplate(ctx, &cloudformation.GetTemplateInput{StackName: &id})
				if err != nil {
					return err
				}
				if out.TemplateBody == nil {
					return UnusableAnswerErr{Call: "GetTemplate", Field: "template body"}
				}
				// CFN templates are frequently authored as YAML, not JSON —
				// parseJSONOrRaw's raw-string fallback renders as a block scalar
				// rather than failing enrichment.
				s.TemplateBody = parseJSONOrRaw(*out.TemplateBody)
				return nil
			}),
		}},
	})
}
