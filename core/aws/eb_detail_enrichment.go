// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// EnvironmentEnriched wraps ebtypes.EnvironmentDescription with the settings
// it runs with, by namespace and option.
type EnvironmentEnriched struct {
	ebtypes.EnvironmentDescription
	OptionSettings map[string]map[string]string `json:"OptionSettings,omitempty" yaml:"OptionSettings,omitempty"`
}

func enrichEB(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[EnvironmentEnriched]{
		id: func(e EnvironmentEnriched, _ resource.Resource) (string, error) {
			return firstID("environment has no name", e.EnvironmentName)
		},
		reads: []detailRead[EnvironmentEnriched]{{
			op: "DescribeConfigurationSettings", members: []string{"OptionSettings"},
			read: readWith(func(c *ServiceClients) any { return c.ElasticBeanstalk }, func(ctx context.Context, api EBDescribeConfigurationSettingsAPI, id string, e *EnvironmentEnriched) error {
				out, err := api.DescribeConfigurationSettings(ctx, &elasticbeanstalk.DescribeConfigurationSettingsInput{ApplicationName: e.ApplicationName, EnvironmentName: &id})
				if err == nil && len(out.ConfigurationSettings) > 0 {
					e.OptionSettings = ebRunningSettings(out.ConfigurationSettings)
				}
				return err
			}),
		}},
	})
}

// ebRunningSettings is the deployed set of sets: while a change is being
// applied AWS answers the pending one beside it.
func ebRunningSettings(sets []ebtypes.ConfigurationSettingsDescription) map[string]map[string]string {
	running := sets[max(0, slices.IndexFunc(sets, func(s ebtypes.ConfigurationSettingsDescription) bool {
		return s.DeploymentStatus == ebtypes.ConfigurationDeploymentStatusDeployed
	}))]
	settings := map[string]map[string]string{}
	for _, o := range running.OptionSettings {
		if o.Value == nil {
			continue
		}
		ns := aws.ToString(o.Namespace)
		if settings[ns] == nil {
			settings[ns] = map[string]string{}
		}
		settings[ns][aws.ToString(o.OptionName)] = *o.Value
	}
	return settings
}
