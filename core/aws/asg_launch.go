// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

// asgLaunchSources is the one reader of where an Auto Scaling group launches
// its instances from: its launch template, its launch configuration, and a
// mixed-instances policy's launch template with each template its Overrides[]
// name for an instance type, and each override's ImageId, "the AMI to use for
// instances launched with this override"
// (https://docs.aws.amazon.com/autoscaling/ec2/APIReference/API_LaunchTemplateOverrides.html).
// A group at desired capacity 0 launches from them all the same.
func asgLaunchSources(asg asgtypes.AutoScalingGroup) (templates []asgtypes.LaunchTemplateSpecification, configuration string, images []string) {
	add := func(spec *asgtypes.LaunchTemplateSpecification) {
		if spec != nil && (aws.ToString(spec.LaunchTemplateId) != "" || aws.ToString(spec.LaunchTemplateName) != "") {
			templates = append(templates, *spec)
		}
	}
	add(asg.LaunchTemplate)
	if mip := asg.MixedInstancesPolicy; mip != nil && mip.LaunchTemplate != nil {
		add(mip.LaunchTemplate.LaunchTemplateSpecification)
		for _, o := range mip.LaunchTemplate.Overrides {
			add(o.LaunchTemplateSpecification)
			images = append(images, aws.ToString(o.ImageId))
		}
	}
	return templates, aws.ToString(asg.LaunchConfigurationName), nonEmpty(images...)
}

// asgLaunch is what a group's instances launch with, over every launch
// source: the images, the security groups and the instance profiles (a name
// or an ARN).
type asgLaunch struct {
	images, securityGroups, profiles []string
}

// readASGLaunch reads the settings of every launch source of asg: the
// launch configuration with DescribeLaunchConfigurations, each template's
// version with DescribeLaunchTemplateVersions. A source that could not be
// read leaves the read partial, and none read leaves it failed. A group names
// at least one source (CreateAutoScalingGroup), so a row naming none was not
// read whole and is unread. The overrides' images need no read.
func readASGLaunch(ctx context.Context, clients any, asg asgtypes.AutoScalingGroup) (asgLaunch, relatedRead) {
	templates, configuration, images := asgLaunchSources(asg)
	sources := len(templates)
	if configuration != "" {
		sources++
	}
	if sources == 0 {
		return asgLaunch{images: images}, notRead()
	}
	lcAPI, lcOK := serviceClient(clients, func(c *ServiceClients) ASGDescribeLaunchConfigurationsAPI { return c.AutoScaling })
	ltAPI, ltOK := serviceClient(clients, func(c *ServiceClients) EC2DescribeLaunchTemplateVersionsAPI { return c.EC2 })
	out := asgLaunch{images: images}
	var failures []Failure
	missed := 0
	if configuration != "" && !lcOK {
		missed++
	} else if configuration != "" {
		lcs, err := launchConfigurations(ctx, lcAPI, configuration)
		if err != nil {
			failures = append(failures, FailedCall(configuration, err))
		}
		for _, lc := range lcs {
			out.images = append(out.images, aws.ToString(lc.ImageId))
			out.securityGroups = append(out.securityGroups, lc.SecurityGroups...)
			out.profiles = append(out.profiles, aws.ToString(lc.IamInstanceProfile))
		}
	}
	if !ltOK {
		missed += len(templates)
		templates = nil
	}
	for _, got := range readEach(ctx, templates, func(ctx context.Context, spec asgtypes.LaunchTemplateSpecification) (*ec2types.ResponseLaunchTemplateData, error) {
		data, gone, err := launchTemplateData(ctx, ltAPI, spec.LaunchTemplateId, spec.LaunchTemplateName, spec.Version)
		if gone {
			return nil, nil
		}
		return data, err
	}) {
		spec, data := got.item, got.answer
		if got.err != nil {
			failures = append(failures, FailedCall(cmp.Or(aws.ToString(spec.LaunchTemplateId), aws.ToString(spec.LaunchTemplateName)), got.err))
			continue
		}
		if data == nil {
			continue
		}
		out.images = append(out.images, aws.ToString(data.ImageId))
		out.securityGroups = append(out.securityGroups, data.SecurityGroupIds...)
		for _, ni := range data.NetworkInterfaces {
			out.securityGroups = append(out.securityGroups, ni.Groups...)
		}
		if p := data.IamInstanceProfile; p != nil {
			out.profiles = append(out.profiles, cmp.Or(aws.ToString(p.Arn), aws.ToString(p.Name)))
		}
	}
	// A source whose client the session lacks was never asked: it leaves the
	// read partial, or unread when no source was asked at all, and it is no
	// failure.
	failure := AggregateFailures("asg-related: launch source", failures, sources)
	switch {
	case len(failures) == sources:
		return out, relatedRead{gaps: gaps{{reason: gapCall, err: failure}}}
	case missed == sources:
		return out, unreadBy(errClientMissing)
	case missed+len(failures) == sources:
		return out, relatedRead{gaps: gaps{{reason: gapPlace, err: failure}}}
	}
	return out, relatedRead{gaps: slices.Concat(failedBeside(failure), unreadable(missed > 0))}
}

// launchTemplateData is the one reader of a launch template version a group
// launches from: the template named by id, else by name, at version, which
// takes "$Default" when unset — the template's default version, not
// necessarily its latest
// (https://docs.aws.amazon.com/autoscaling/ec2/APIReference/API_LaunchTemplateSpecification.html).
// gone reports a template deleted since it was named, which EC2 answers with
// the NotFound code of the way it was named (IsNotFoundErr): there is no
// version to read, and nothing failed.
func launchTemplateData(ctx context.Context, api EC2DescribeLaunchTemplateVersionsAPI, id, name, version *string) (data *ec2types.ResponseLaunchTemplateData, gone bool, err error) {
	in := &ec2.DescribeLaunchTemplateVersionsInput{Versions: []string{cmp.Or(aws.ToString(version), "$Default")}}
	if aws.ToString(id) != "" {
		in.LaunchTemplateId = id
	} else {
		in.LaunchTemplateName = name
	}
	out, err := firstPage(func() (*ec2.DescribeLaunchTemplateVersionsOutput, error) {
		return api.DescribeLaunchTemplateVersions(ctx, in)
	})
	if IsNotFoundErr(err) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	// A version DescribeLaunchTemplateVersions cannot find is an error, so an
	// answer naming none is one the call did not give.
	if len(out.LaunchTemplateVersions) == 0 {
		return nil, false, UnusableAnswerErr{Call: "DescribeLaunchTemplateVersions", Field: "launch template version"}
	}
	return cmp.Or(out.LaunchTemplateVersions[0].LaunchTemplateData, &ec2types.ResponseLaunchTemplateData{}), false, nil
}

// asgMembers is the one reader of which instances an Auto Scaling group
// holds: Instances[] minus those whose LifecycleState is a Terminating or
// Terminated one, warm pool's included, or Detached, which the group lists
// while they leave it
// (https://docs.aws.amazon.com/autoscaling/ec2/APIReference/API_Instance.html).
func asgMembers(asg asgtypes.AutoScalingGroup) []string {
	var ids []string
	for _, inst := range asg.Instances {
		state := string(inst.LifecycleState)
		if strings.Contains(state, "Terminat") || state == string(asgtypes.LifecycleStateDetached) {
			continue
		}
		if id := aws.ToString(inst.InstanceId); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}
