// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// asg_issue_enrichment.go — Wave 2 issue enrichment for the asg resource type.
package aws

import (
	"cmp"
	"context"
	"maps"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// asg canonical FindingCodes.
const (
	asgCodeScalingActivityFailed domain.FindingCode = "asg.scaling-activity-failed"
	asgCodeLaunchConfigIMDSv1    domain.FindingCode = "asg.launch-config.imdsv1"
	asgCodeLaunchConfigPublicIP  domain.FindingCode = "asg.launch-config.public-ip"
	//nolint:gosec // G101 false positive: a finding code, not a credential
	asgCodeLaunchConfigSecret domain.FindingCode = "asg.launch-config.secret"
)

// EnrichASGScalingActivities runs asgSignals: DescribeScalingActivities
// (MaxRecords=1) for each ASG, a Finding when the asg_activities table calls
// the latest activity failed; and the launch configurations the groups still
// reference.
// Severity is "!" (broken/degraded). Summary: "latest scaling activity failed: <statusMessage>".
func EnrichASGScalingActivities(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, asgSignals...)
}

var asgSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[[]asgtypes.Activity]{
		Name:  "DescribeScalingActivities",
		Codes: []domain.FindingCode{asgCodeScalingActivityFailed},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return r.ID != "" && appliesAny("asg", r.Fields["status"], asgCodeScalingActivityFailed)
		},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]asgtypes.Activity, error) {
			if p.Clients.AutoScaling == nil {
				return nil, nil
			}
			out, err := firstPage(func() (*autoscaling.DescribeScalingActivitiesOutput, error) {
				return p.Clients.AutoScaling.DescribeScalingActivities(ctx, &autoscaling.DescribeScalingActivitiesInput{
					AutoScalingGroupName: aws.String(r.ID),
					MaxRecords:           aws.Int32(1),
				})
			})
			if err != nil {
				return nil, err
			}
			return out.Activities, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, activities []asgtypes.Activity) error {
			if len(activities) == 0 {
				return nil
			}
			act := activities[0]
			if _, failed := latestItemState("asg_activities", string(act.StatusCode)); !failed {
				return nil
			}
			rows := []domain.DetailRow{
				{Label: "Status", Value: domain.HumanizeStatusPhrase(string(act.StatusCode)), Tier: "!"},
			}
			if statusMsg := aws.ToString(act.StatusMessage); statusMsg != "" {
				rows = append(rows, domain.DetailRow{Label: "Message", Value: statusMsg, Tier: "!"})
			}
			if act.Cause != nil && *act.Cause != "" {
				rows = append(rows, domain.DetailRow{Label: "Cause", Value: *act.Cause})
			}
			if act.StartTime != nil {
				rows = append(rows, domain.DetailRow{Label: "Started", Value: act.StartTime.Format("2006-01-02")})
			}
			setWave2Finding(out, r.ID, asgCodeScalingActivityFailed, rows)
			return nil
		},
	},
	// The public-address and user-data verdicts read the configuration alone;
	// the IMDSv1 verdict joins it with the account's metadata defaults and the
	// AMI, so a refusal of either of those reads leaves the other two standing.
	// Both read the one batched configuration read of the pass.
	&Signal[asgtypes.LaunchConfiguration]{
		Name:    "DescribeLaunchConfigurations",
		Codes:   []domain.FindingCode{asgCodeLaunchConfigPublicIP, asgCodeLaunchConfigSecret},
		Applies: asgReadsLaunchConfiguration,
		Account: asgLaunchConfigurations,
		Judge: func(out *IssueEnricherResult, r resource.Resource, lc asgtypes.LaunchConfiguration) error {
			applyLaunchConfigurationFindings(out, r.ID, lc)
			return nil
		},
	},
	&Signal[asgIMDSAnswer]{
		Name:    "GetInstanceMetadataDefaults",
		Codes:   []domain.FindingCode{asgCodeLaunchConfigIMDSv1},
		Applies: asgReadsLaunchConfiguration,
		Account: func(ctx context.Context, p SignalPass) (map[string]asgIMDSAnswer, error) {
			configs, err := asgLaunchConfigurations(ctx, p)
			answers := make(map[string]asgIMDSAnswer, len(configs))
			var launches []imdsLaunch
			for id, lc := range configs {
				if lc.LaunchConfigurationName == nil {
					answers[id] = asgIMDSAnswer{}
					continue
				}
				l := imdsLaunch{ID: id, ImageID: aws.ToString(lc.ImageId)}
				if md := lc.MetadataOptions; md != nil {
					l.Endpoint = string(md.HttpEndpoint)
					l.Tokens = string(md.HttpTokens)
				}
				launches = append(launches, l)
			}
			var imagesAPI EC2DescribeImagesAPI
			if p.Clients.EC2 != nil {
				imagesAPI = p.Clients.EC2
			}
			verdicts := imdsVerdicts(ctx, imagesAPI, launches)
			for _, l := range launches {
				answers[l.ID] = asgIMDSAnswer{tokens: l.Tokens, imds: verdicts[l.ID]}
			}
			return answers, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a asgIMDSAnswer) error {
			if a.imds.raise {
				setWave2Finding(out, r.ID, asgCodeLaunchConfigIMDSv1, []domain.DetailRow{{Label: "Metadata tokens", Value: cmp.Or(a.tokens, "unset"), Tier: tierOf(asgCodeLaunchConfigIMDSv1)}})
			}
			return a.imds.unread
		},
	},
}

func asgLaunchConfigName(r resource.Resource) string {
	group, ok := assertStruct[asgtypes.AutoScalingGroup](r.RawStruct)
	if !ok {
		return ""
	}
	_, configuration, _ := asgLaunchSources(group)
	return configuration
}

// asgReadsLaunchConfiguration keeps the groups on a launch configuration that
// any of its verdicts applies to: the groups whose configurations the one
// shared read describes.
func asgReadsLaunchConfiguration(_ SignalPass, r resource.Resource) bool {
	return r.ID != "" && asgLaunchConfigName(r) != "" &&
		appliesAny("asg", r.Fields["status"], asgCodeLaunchConfigIMDSv1, asgCodeLaunchConfigPublicIP, asgCodeLaunchConfigSecret)
}

type asgIMDSAnswer struct {
	tokens string
	imds   imdsVerdict
}

// asgLaunchConfigurations is the configuration of every group of the pass,
// from one read shared by both launch configuration signals.
func asgLaunchConfigurations(ctx context.Context, p SignalPass) (map[string]asgtypes.LaunchConfiguration, error) {
	return passOnce(p, "asg/launch-configurations", func() (map[string]asgtypes.LaunchConfiguration, error) {
		return readASGLaunchConfigurations(ctx, p)
	})
}

// readASGLaunchConfigurations describes the launch configurations the groups
// still reference in one batched call, not a call per group. The call pages:
// asking for EnrichmentCap names fits one page only because the API's default
// page size happens to match. Both ways a configuration can go unread —
// dropped at the cap, or left behind a pending token — leave the groups that
// referenced it unanswered, so none of them reads "nothing to report" for a
// posture nobody looked at; a group whose configuration did arrive was
// inspected. A page failing leaves the whole batch unread: pages read before
// it are dropped, so no group reports a clean posture on a partial read.
func readASGLaunchConfigurations(ctx context.Context, p SignalPass) (map[string]asgtypes.LaunchConfiguration, error) {
	if p.Clients.AutoScaling == nil {
		return nil, nil
	}
	groupsByLC := make(map[string][]string)
	for _, r := range p.all {
		if asgReadsLaunchConfiguration(p, r) {
			name := asgLaunchConfigName(r)
			groupsByLC[name] = append(groupsByLC[name], r.ID)
		}
	}
	names := slices.Sorted(maps.Keys(groupsByLC))
	var capErr error
	if len(names) > EnrichmentCap {
		names, capErr = names[:EnrichmentCap], errWalkCap
	}
	configs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]asgtypes.LaunchConfiguration, *string, error) {
		out, err := p.Clients.AutoScaling.DescribeLaunchConfigurations(ctx, &autoscaling.DescribeLaunchConfigurationsInput{
			LaunchConfigurationNames: names,
			NextToken:                token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.LaunchConfigurations, out.NextToken, nil
	})
	if err != nil {
		return nil, err
	}
	if !complete {
		capErr = errPageCap
	}
	answers := make(map[string]asgtypes.LaunchConfiguration)
	// A configuration a complete read did not return is gone, not unread: its
	// groups have nothing to report.
	if complete {
		for _, name := range names {
			for _, id := range groupsByLC[name] {
				answers[id] = asgtypes.LaunchConfiguration{}
			}
		}
	}
	for _, lc := range configs {
		for _, id := range groupsByLC[aws.ToString(lc.LaunchConfigurationName)] {
			answers[id] = lc
		}
	}
	return answers, capErr
}

// applyLaunchConfigurationFindings evaluates the public-address and user-data
// launch-configuration rules independently.
func applyLaunchConfigurationFindings(result *IssueEnricherResult, groupID string, lc asgtypes.LaunchConfiguration) {
	if lc.AssociatePublicIpAddress != nil && *lc.AssociatePublicIpAddress {
		setWave2Finding(result, groupID, asgCodeLaunchConfigPublicIP, []domain.DetailRow{{Label: "Public address assignment", Value: "enabled", Tier: tierOf(asgCodeLaunchConfigPublicIP)}})
	}
	if userData := aws.ToString(lc.UserData); userData != "" {
		if rows := secretScanTextRows(decodeUserData(userData)); len(rows) > 0 {
			setWave2Finding(result, groupID, asgCodeLaunchConfigSecret, rows)
		}
	}
}
