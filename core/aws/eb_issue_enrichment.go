// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// eb_issue_enrichment.go — Wave 2 issue enrichment for the eb resource type.
package aws

import (
	"cmp"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// eb canonical FindingCodes.
const (
	ebCodeEnvironmentCauses domain.FindingCode = "eb.environment-causes"
	ebCodeManagedUpdatesOff domain.FindingCode = "eb.managed-updates-off"
	ebCodeEnhancedHealthOff domain.FindingCode = "eb.enhanced-health-off"
	ebCodeCWLogsOff         domain.FindingCode = "eb.cloudwatch-logs-off"
)

// The three environment settings the posture check reads, each identified by the
// namespace AND option name AWS returns it under. Matching on the option
// name alone reads a same-named option from another namespace.
const (
	ebNamespaceManagedActions = "aws:elasticbeanstalk:managedactions"
	ebOptionManagedActions    = "ManagedActionsEnabled"
	ebNamespaceHealthSystem   = "aws:elasticbeanstalk:healthreporting:system"
	ebOptionSystemType        = "SystemType"
	ebNamespaceCWLogs         = "aws:elasticbeanstalk:cloudwatch:logs"
	ebOptionStreamLogs        = "StreamLogs"
)

// EnrichEBEnvironmentHealth runs ebSignals: DescribeEnvironmentHealth per
// Elastic Beanstalk environment, which returns an informational "~" finding
// for each environment with a non-empty Causes slice (summary "EB causes:
// <first cause>": causes are informational signals, not broken-state
// indicators), and DescribeConfigurationSettings per environment for its
// three posture settings.
func EnrichEBEnvironmentHealth(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ebSignals...)
}

func ebEnvironmentName(r resource.Resource) string {
	return cmp.Or(r.Name, r.Fields["environment_name"])
}

var ebSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[[]string]{
		Name:    "DescribeEnvironmentHealth",
		Codes:   []domain.FindingCode{ebCodeEnvironmentCauses},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ebEnvironmentName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]string, error) {
			if p.Clients.ElasticBeanstalk == nil {
				return nil, nil
			}
			// A name resolves to whichever environment holds it now, which is not
			// this row when a terminated environment shares a live one's name; the
			// ID is this row's own.
			in := &elasticbeanstalk.DescribeEnvironmentHealthInput{
				AttributeNames: []ebtypes.EnvironmentHealthAttribute{ebtypes.EnvironmentHealthAttributeCauses},
			}
			if id := r.Fields["environment_id"]; id != "" {
				in.EnvironmentId = aws.String(id)
			} else {
				in.EnvironmentName = aws.String(ebEnvironmentName(r))
			}
			out, err := p.Clients.ElasticBeanstalk.DescribeEnvironmentHealth(ctx, in)
			if err != nil {
				return nil, err
			}
			return out.Causes, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, causes []string) error {
			if len(causes) == 0 {
				return nil
			}
			var rows []domain.DetailRow
			for _, cause := range causes {
				rows = append(rows, domain.DetailRow{Label: "Cause", Value: cause, Tier: "~"})
			}
			setWave2Finding(out, r.ID, ebCodeEnvironmentCauses, rows)
			return nil
		},
	},
	// The one response carries all three option values the three posture
	// checks need, so it is parsed once and gives three independent findings.
	&Signal[[]ebtypes.ConfigurationOptionSetting]{
		Name:  "DescribeConfigurationSettings",
		Codes: []domain.FindingCode{ebCodeManagedUpdatesOff, ebCodeEnhancedHealthOff, ebCodeCWLogsOff},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return ebEnvironmentName(r) != "" && r.Fields["application_name"] != ""
		},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) ([]ebtypes.ConfigurationOptionSetting, error) {
			api, ok := p.Clients.ElasticBeanstalk.(EBDescribeConfigurationSettingsAPI)
			if !ok {
				return nil, nil
			}
			out, err := api.DescribeConfigurationSettings(ctx, &elasticbeanstalk.DescribeConfigurationSettingsInput{
				ApplicationName: aws.String(r.Fields["application_name"]),
				EnvironmentName: aws.String(ebEnvironmentName(r)),
			})
			if err != nil {
				return nil, err
			}
			var options []ebtypes.ConfigurationOptionSetting
			for _, cs := range out.ConfigurationSettings {
				options = append(options, cs.OptionSettings...)
			}
			return options, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, options []ebtypes.ConfigurationOptionSetting) error {
			// An option AWS did not return is unknown. All three settings default
			// to a value other than the flagged one, so reading an absent option
			// as the bad one would flag environments nobody misconfigured.
			if v, ok := ebOptionValue(options, ebNamespaceManagedActions, ebOptionManagedActions); ok && v != "true" {
				setWave2Finding(out, r.ID, ebCodeManagedUpdatesOff, nil)
			}
			if v, ok := ebOptionValue(options, ebNamespaceHealthSystem, ebOptionSystemType); ok && v != "enhanced" {
				setWave2Finding(out, r.ID, ebCodeEnhancedHealthOff, []domain.DetailRow{{Label: "Reporting level", Value: v, Tier: tierOf(ebCodeEnhancedHealthOff)}})
			}
			if v, ok := ebOptionValue(options, ebNamespaceCWLogs, ebOptionStreamLogs); ok && v != "true" {
				setWave2Finding(out, r.ID, ebCodeCWLogsOff, nil)
			}
			return nil
		},
	},
}

// ebOptionValue finds one option by namespace AND name, reporting whether
// AWS returned it at all.
func ebOptionValue(options []ebtypes.ConfigurationOptionSetting, namespace, name string) (string, bool) {
	for _, o := range options {
		if aws.ToString(o.Namespace) == namespace && aws.ToString(o.OptionName) == name {
			return aws.ToString(o.Value), true
		}
	}
	return "", false
}
