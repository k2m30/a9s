// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// eb_rule_issue_enrichment.go — Wave 2 issue enrichment for the eb-rule resource type.
package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// eb-rule canonical FindingCodes.
const (
	ebRuleCodeNoTargets   domain.FindingCode = "eb-rule.no-targets"
	ebRuleCodeTargetIssue domain.FindingCode = "eb-rule.target-issue"
)

// EnrichEventBridgeRuleTargets runs ebRuleSignals. Per rule it calls
// ListTargetsByRule and raises findings for:
//   - A rule that is not disabled AND len(Targets) == 0 → "!" finding (rule matches but goes nowhere)
//   - A disabled rule AND len(Targets) > 0 → "~" finding (disabled rule still has targets — drift)
//   - Any target without DeadLetterConfig → "~" finding (no DLQ on target)
func EnrichEventBridgeRuleTargets(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ebRuleSignals...)
}

// ebRuleTargetWalk is a rule's target walk: read is false when there is no
// client to ask, complete when the walk reached the last page, and err is the
// page that failed.
type ebRuleTargetWalk struct {
	targets  []eventbridgetypes.Target
	read     bool
	complete bool
	err      error
}

var ebRuleSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[ebRuleTargetWalk]{
		Name:    "ListTargetsByRule",
		Codes:   []domain.FindingCode{ebRuleCodeNoTargets, ebRuleCodeTargetIssue},
		Fields:  []string{"target_count"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["name"] != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (ebRuleTargetWalk, error) {
			if p.Clients.EventBridge == nil {
				return ebRuleTargetWalk{}, nil
			}
			targets, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]eventbridgetypes.Target, *string, error) {
				pageInput := &eventbridge.ListTargetsByRuleInput{
					Rule:      aws.String(r.Fields["name"]),
					NextToken: token,
				}
				if bus := r.Fields["event_bus"]; bus != "" {
					pageInput.EventBusName = aws.String(bus)
				}
				out, err := p.Clients.EventBridge.ListTargetsByRule(ctx, pageInput)
				if err != nil {
					return nil, nil, err
				}
				return out.Targets, out.NextToken, nil
			})
			return ebRuleTargetWalk{targets: targets, read: true, complete: complete, err: err}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ebRuleTargetWalk) error {
			if !a.read {
				return nil
			}
			state := r.Fields["state"]
			disabled := LifecycleClassOf("eb-rule", state) == catalog.LifecyclePaused
			// A page cap, not a failed call, and not a coverage gap on the row:
			// the "+" on target_count is where it is reported. The rows below
			// name targets the walk really did see — a target without a
			// dead-letter config is a fact whatever lies on page 11. Only
			// noTargets, which needs a complete walk, is suppressed.
			count := resource.FormatExact(len(a.targets))
			if !a.complete {
				count = resource.FormatTruncated(len(a.targets))
			}
			if a.err == nil || len(a.targets) > 0 {
				out.FieldUpdates[r.ID] = map[string]string{"target_count": count}
			}

			var rows []domain.DetailRow
			if disabled && len(a.targets) > 0 {
				rows = append(rows, domain.DetailRow{
					Label: "Targets",
					Value: fmt.Sprintf("disabled rule still has %d target(s) (drift)", len(a.targets)),
					Tier:  "~",
				})
			}
			for _, target := range a.targets {
				if target.DeadLetterConfig == nil {
					rows = append(rows, domain.DetailRow{
						Label: "Target",
						Value: fmt.Sprintf("%s: no dead-letter config", aws.ToString(target.Id)),
						Tier:  "~",
					})
				}
			}
			// A rule is either disabled or firing: ENABLED_WITH_ALL_CLOUDTRAIL_MANAGEMENT_EVENTS
			// is a second enabled state, and a rule in it delivers like any other.
			if state != "" && catalog.AppliesToRow("eb-rule", ebRuleCodeNoTargets, r) && len(a.targets) == 0 && a.complete {
				setWave2Finding(out, r.ID, ebRuleCodeNoTargets, []domain.DetailRow{{Label: "Targets", Value: "none", Tier: tierOf(ebRuleCodeNoTargets)}})
			}
			if len(rows) > 0 {
				setWave2Finding(out, r.ID, ebRuleCodeTargetIssue, rows)
			}
			return a.err
		},
	},
}
