// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/elasticbeanstalk/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// EnvironmentEnriched wraps ebtypes.EnvironmentDescription with the settings
// it runs with, by namespace and option (ebSettingsByName).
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
				options, err := ebDeployedOptions(ctx, api, aws.ToString(e.ApplicationName), id)
				e.OptionSettings = ebSettingsByName(options)
				return err
			}),
		}},
	})
}

// checkEBNotDeployed is the cause of an environment none of whose settings is
// what it runs with.
const checkEBNotDeployed = "no deployed configuration"

// ebDeployedOptions is the one reader of the settings an environment runs
// with. Beside the deployed set AWS answers the draft of a change that is being
// applied or that failed, and a set with no status belongs to no running
// environment
// (https://docs.aws.amazon.com/elasticbeanstalk/latest/api/API_ConfigurationSettingsDescription.html):
// neither is what runs. An answer with no set at all is what a role that may
// not read the environment gets
// (https://docs.aws.amazon.com/elasticbeanstalk/latest/api/API_DescribeConfigurationSettings.html).
func ebDeployedOptions(ctx context.Context, api EBDescribeConfigurationSettingsAPI, application, environment string) ([]ebtypes.ConfigurationOptionSetting, error) {
	out, err := api.DescribeConfigurationSettings(ctx, &elasticbeanstalk.DescribeConfigurationSettingsInput{ApplicationName: &application, EnvironmentName: &environment})
	if err != nil {
		return nil, err
	}
	if len(out.ConfigurationSettings) == 0 {
		return nil, UnusableAnswerErr{Call: "DescribeConfigurationSettings", Field: "configuration settings"}
	}
	for _, set := range out.ConfigurationSettings {
		if set.DeploymentStatus == ebtypes.ConfigurationDeploymentStatusDeployed {
			return set.OptionSettings, nil
		}
	}
	return nil, notInspected(checkEBNotDeployed)
}

// ebNamespaceScheduledAction holds one group of options per scheduled action,
// which ResourceName names.
const ebNamespaceScheduledAction = "aws:autoscaling:scheduledaction"

// ebSettingsByName is options by namespace and option name. An option is
// written "<resource name>/<option>" where its name alone does not say which
// one it is: a scheduled action's, and one its namespace sets for several
// resources.
func ebSettingsByName(options []ebtypes.ConfigurationOptionSetting) map[string]map[string]string {
	type option struct{ namespace, name string }
	key := func(o ebtypes.ConfigurationOptionSetting) option {
		return option{aws.ToString(o.Namespace), aws.ToString(o.OptionName)}
	}
	times := map[option]int{}
	for _, o := range options {
		times[key(o)]++
	}
	settings := map[string]map[string]string{}
	for _, o := range options {
		if o.Value == nil {
			continue
		}
		k := key(o)
		name, of := k.name, aws.ToString(o.ResourceName)
		if of != "" && (k.namespace == ebNamespaceScheduledAction || times[k] > 1) {
			name = of + "/" + name
		}
		if settings[k.namespace] == nil {
			settings[k.namespace] = map[string]string{}
		}
		settings[k.namespace][name] = *o.Value
	}
	return settings
}
