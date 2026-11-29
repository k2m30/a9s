// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ecs_svc_issue_enrichment.go — Wave 2 issue enrichment for the ecs-svc resource type.
package aws

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ecs-svc canonical FindingCodes.
const (
	ecsSvcCodeDeploymentFailed domain.FindingCode = "ecs-svc.deployment-failed"
	ecsSvcCodePublicIP         domain.FindingCode = "ecs-svc.public-ip"
)

// ecsEventReason is AWS's own explanation out of a service event message: the
// clause after the words AWS introduces it with, without the documentation
// pointer AWS appends, which is not a reason and is long enough to push the
// cause off a one-line cell.
//
// A message a9s finds no marker in keeps all of its words: an event a9s
// cannot parse still said something.
func ecsEventReason(message string) string {
	reason := message
	for _, marker := range []string{" because ", " due to "} {
		if _, tail, ok := strings.Cut(reason, marker); ok {
			reason = tail
			break
		}
	}
	if i := strings.Index(reason, "For more information"); i >= 0 {
		reason = reason[:i]
	}
	reason = strings.TrimSpace(reason)
	// AWS parenthesises the load-balancer reason as "(reason …).", which under
	// a row already labelled Reason says the word twice.
	if rest, ok := strings.CutPrefix(reason, "(reason "); ok {
		reason = strings.TrimSuffix(strings.TrimSuffix(rest, "."), ")")
	}
	return strings.TrimSpace(reason)
}

// EnrichECSServices runs ecsSvcSignals: DescribeServices per service,
// raising findings for:
//   - Any deployment with RolloutState == FAILED → "!" finding
//   - deployment circuit-breaker triggered → "!" finding
//   - runningCount < desiredCount with no IN_PROGRESS deployment → "!" finding
//   - Recent events (last 10m) containing "unable to place" or "ELB health checks failed" → "!" finding,
//     each carrying AWS's own reason for the event as a row under a9s's phrase
func EnrichECSServices(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ecsSvcSignals...)
}

var ecsSvcSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[ecsAnswer[ecstypes.Service]]{
		Name:  "DescribeServices",
		Codes: []domain.FindingCode{ecsSvcCodeDeploymentFailed, ecsSvcCodePublicIP},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return r.Fields["cluster"] != "" && r.Fields["service_name"] != "" && describedRow(r)
		},
		// DescribeServices names up to 10 services of one cluster per call.
		Key:   func(r resource.Resource) string { return r.Fields["cluster"] },
		Batch: 10,
		Account: func(ctx context.Context, p SignalPass) (map[string]ecsAnswer[ecstypes.Service], error) {
			if p.Clients.ECS == nil {
				return nil, nil
			}
			names := make([]string, len(p.Rows))
			for i, r := range p.Rows {
				names[i] = r.Fields["service_name"]
			}
			out, err := p.Clients.ECS.DescribeServices(ctx, &ecs.DescribeServicesInput{
				Cluster:  aws.String(p.Rows[0].Fields["cluster"]),
				Services: names,
			})
			if err != nil {
				return nil, err
			}
			answers := make(map[string]ecsAnswer[ecstypes.Service], len(p.Rows))
			for _, r := range p.Rows {
				a := ecsAnswer[ecstypes.Service]{read: true}
				for _, svc := range out.Services {
					if aws.ToString(svc.ServiceName) == r.Fields["service_name"] {
						a.item = &svc
					}
				}
				answers[r.ID] = a
			}
			return answers, nil
		},
		Judge: judgeECSService,
	},
}

func judgeECSService(out *IssueEnricherResult, row resource.Resource, a ecsAnswer[ecstypes.Service]) error {
	if !a.read {
		return nil
	}
	// A service the answer left out went away after the list call (Failures
	// "MISSING"): not inspected, and nothing failed.
	if a.item == nil {
		return notInspected("DescribeServices")
	}
	svc := *a.item
	now := time.Now()

	// Same shape as the event scan below: a9s's words on one row, AWS's
	// reason on the row under it, never behind a colon in the value, which
	// would shape one fact two ways and put AWS's FAILED on the screen.
	hasInProgress := false
	var deploymentRows []domain.DetailRow
	for _, dep := range svc.Deployments {
		if dep.RolloutState == ecstypes.DeploymentRolloutStateInProgress {
			hasInProgress = true
		}
		if dep.RolloutState != ecstypes.DeploymentRolloutStateFailed {
			continue
		}
		reason := aws.ToString(dep.RolloutStateReason)
		deploymentRows = append(deploymentRows, domain.DetailRow{Label: "Deployment", Value: "rollout failed", Tier: "!"})
		if reason != "" {
			deploymentRows = append(deploymentRows, domain.DetailRow{Label: "Reason", Value: reason, Tier: "!"})
		}
		// The circuit breaker is a second thing to say about the same
		// deployment, and AWS only says it inside the reason.
		if strings.Contains(strings.ToLower(reason), "circuit breaker") {
			deploymentRows = append(deploymentRows, domain.DetailRow{Label: "Deployment", Value: "circuit breaker triggered", Tier: "!"})
		}
	}

	serviceStuck := svc.DesiredCount > 0 &&
		svc.RunningCount < svc.DesiredCount &&
		!hasInProgress

	var eventRows []domain.DetailRow
	for _, ev := range svc.Events {
		if ev.CreatedAt == nil || ev.Message == nil {
			continue
		}
		// The service event list is capped at 100 entries and its order is
		// not part of the API contract, so an old event ends this event, not
		// the scan.
		if now.Sub(*ev.CreatedAt) > 10*time.Minute {
			continue
		}
		msg := strings.ToLower(*ev.Message)
		phrase := ""
		switch {
		case strings.Contains(msg, "unable to place"):
			phrase = "unable to place task"
		case strings.Contains(msg, "elb health checks failed"), strings.Contains(msg, "health checks failed"):
			phrase = "load balancer health checks failed"
		default:
			continue
		}
		// The phrase is a9s's, so it reads the same however AWS worded the
		// event; the reason under it is AWS's, because only AWS knows
		// whether it was memory, ports or capacity, and that is the
		// difference between a scheduler problem and a code problem.
		eventRows = append(eventRows, domain.DetailRow{Label: "Event", Value: phrase, Tier: "!"})
		if reason := ecsEventReason(*ev.Message); reason != "" {
			eventRows = append(eventRows, domain.DetailRow{Label: "Reason", Value: reason, Tier: "!"})
		}
	}

	// Independent of the deployment health below: a service that hands its
	// tasks public addresses is a posture signal even when every deployment
	// is green.
	if nc := svc.NetworkConfiguration; appliesAny("ecs-svc", aws.ToString(svc.Status), ecsSvcCodePublicIP) &&
		nc != nil && nc.AwsvpcConfiguration != nil &&
		nc.AwsvpcConfiguration.AssignPublicIp == ecstypes.AssignPublicIpEnabled {
		setWave2Finding(out, row.ID, ecsSvcCodePublicIP, []domain.DetailRow{{Label: "Public address assignment", Value: "enabled", Tier: tierOf(ecsSvcCodePublicIP)}})
	}

	if len(deploymentRows) == 0 && !serviceStuck && len(eventRows) == 0 {
		return nil
	}

	rows := deploymentRows
	if serviceStuck {
		rows = append(rows, domain.DetailRow{
			Label: "Tasks",
			Value: fmt.Sprintf("running %d / desired %d (stuck)", svc.RunningCount, svc.DesiredCount),
			Tier:  "!",
		})
	}
	rows = append(rows, eventRows...)

	setWave2Finding(out, row.ID, ecsSvcCodeDeploymentFailed, rows)
	return nil
}
