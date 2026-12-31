// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// eks_related_extra.go — additional EKS related-resource checkers.
package aws

import (
	"context"
	"errors"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	autoscalingPkg "github.com/aws/aws-sdk-go-v2/service/autoscaling"
	asgtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// checkEKSSubnet extracts subnet IDs from ResourcesVpcConfig.SubnetIds.
func checkEKSSubnet(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cluster, ok := assertStruct[ekstypes.Cluster](res.RawStruct)
	if !ok {
		return NotRead("subnet")
	}
	if cluster.ResourcesVpcConfig == nil {
		return foundNone("subnet", "cluster.ResourcesVpcConfig")
	}
	var ids []string
	for _, s := range cluster.ResourcesVpcConfig.SubnetIds {
		if s != "" {
			ids = append(ids, s)
		}
	}
	return namedRelated(ctx, clients, cache, "subnet", ids)
}

// checkEKSASG resolves the cluster's Auto Scaling groups: those of its
// managed node groups, and the one each tagged node names in
// aws:autoscaling:groupName. With an EKS client the node groups are read as
// the EC2 and AMI pivots read them, so the three agree on completeness;
// without one, the loaded ng list is all there is to go on.
func checkEKSASG(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	clusterName := res.ID
	if clusterName == "" {
		return keyMissing("asg", "clusterName")
	}
	seen := make(map[string]struct{})
	nodes, tagged := clusterTaggedNodes(ctx, clients, clusterName)
	for _, n := range nodes {
		if name := tagValue(n.Tags, "aws:autoscaling:groupName"); name != "" {
			seen[name] = struct{}{}
		}
	}

	var ngs []ekstypes.Nodegroup
	var groups relatedRead
	if c, ok := clients.(*ServiceClients); ok && c != nil && c.EKS != nil {
		ngs, groups = clusterNodegroups(ctx, c, clusterName)
	} else {
		ngList, truncated, listErr := relatedResourcesFor(ctx, clients, cache, "ng")
		if ngList == nil && listErr == nil && len(seen) == 0 {
			return NotRead("asg")
		}
		groups = joinReads(relatedRead{gaps: truncated}, pagedRead(ngList != nil, listErr))
		for _, ngRes := range ngList {
			if ng, ok := assertStruct[ekstypes.Nodegroup](ngRes.RawStruct); ok && aws.ToString(ng.ClusterName) == clusterName {
				ngs = append(ngs, ng)
			}
		}
	}
	for _, name := range nodegroupASGNames(ngs) {
		seen[name] = struct{}{}
	}
	return relatedAnswer("asg", joinReads(namedTargets(ctx, clients, cache, "asg", mapKeys(seen)), tagged, groups))
}

// clusterTaggedNodes returns the EC2 instances whose tags name clusterName —
// self-managed, Karpenter and Auto Mode nodes, and managed node group nodes
// too. Each tag is read as an exact key/value match:
//   - kubernetes.io/cluster/<name>=owned: propagated at launch by the
//     self-managed node group CloudFormation template (amazon-eks-nodegroup.yaml,
//     docs.aws.amazon.com/eks/latest/userguide/launch-workers.html) and a
//     Karpenter default tag (karpenter.sh/docs/concepts/nodeclasses/).
//   - eks:eks-cluster-name=<name>: a Karpenter default tag (same page), and the
//     tag EKS Auto Mode must set on every instance it launches — the Auto Mode
//     cluster role allows ec2:RunInstances only with
//     aws:RequestTag/eks:eks-cluster-name
//     (docs.aws.amazon.com/eks/latest/userguide/auto-cluster-iam-role.html).
//   - eks:cluster-name=<name>: set by EKS on managed node group instances next
//     to eks:nodegroup-name. The EKS user guide does not list it; it is read
//     from DescribeInstances on live accounts.
//
// The read is partial when a query stopped at the page cap or was refused, the
// Region did not know IncludeManagedResources, or there is no EC2 client to
// ask, and unread when every query was refused.
// IncludeManagedResources lists Auto Mode instances, which EC2 hides from
// DescribeInstances by default for instances launched from 2026-04-22
// (docs.aws.amazon.com/eks/latest/userguide/automode-learn-instances.html).
func clusterTaggedNodes(ctx context.Context, clients any, clusterName string) (nodes []ec2types.Instance, read relatedRead) {
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.EC2 == nil {
		return nil, relatedRead{gaps: unreadable(true)}
	}
	seen := make(map[string]struct{})
	tags := [][2]string{
		{"kubernetes.io/cluster/" + clusterName, "owned"},
		{"eks:eks-cluster-name", clusterName},
		{"eks:cluster-name", clusterName},
	}
	type tagged struct {
		nodes []ec2types.Instance
		gaps  gaps
	}
	var refused []error
	for _, got := range readEach(ctx, tags, func(ctx context.Context, tag [2]string) (tagged, error) {
		unread := false
		insts, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.Instance, *string, error) {
			out, managedUnread, err := withManagedResources(func(include *bool) (*ec2.DescribeInstancesOutput, error) {
				return c.EC2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
					Filters: []ec2types.Filter{
						{Name: aws.String("tag:" + tag[0]), Values: []string{tag[1]}},
						{Name: aws.String("instance-state-name"), Values: liveInstanceStates()},
					},
					IncludeManagedResources: include,
					NextToken:               token,
				})
			})
			if err != nil {
				return nil, nil, err
			}
			unread = unread || managedUnread
			var page []ec2types.Instance
			for _, r := range out.Reservations {
				page = append(page, r.Instances...)
			}
			return page, out.NextToken, nil
		})
		return tagged{insts, append(unreadable(unread), walkGaps(complete, err)...)}, err
	}) {
		if got.err != nil {
			refused = append(refused, got.err)
		}
		read.gaps = append(read.gaps, got.answer.gaps...)
		for _, inst := range got.answer.nodes {
			id := aws.ToString(inst.InstanceId)
			if _, dup := seen[id]; id == "" || dup {
				continue
			}
			seen[id] = struct{}{}
			nodes = append(nodes, inst)
		}
	}
	if len(refused) == len(tags) {
		return nodes, unreadBy(errors.Join(refused...))
	}
	return nodes, read
}

// listClusterNodegroups walks the ListNodegroups pages of one cluster.
// complete is false when the walk stopped at the page cap.
func listClusterNodegroups(ctx context.Context, api EKSAPI, clusterName string) (names []string, complete bool, err error) {
	return PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]string, *string, error) {
		out, err := api.ListNodegroups(ctx, &eks.ListNodegroupsInput{
			ClusterName: aws.String(clusterName),
			NextToken:   token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.Nodegroups, out.NextToken, nil
	})
}

// checkEKSAMI resolves the AMIs the cluster's nodes run: the ImageId of every
// tagged node, and for each managed node group with a launch template, the
// LaunchTemplateData.ImageId of its versions. A managed node group without a
// launch template records AmiType+ReleaseVersion only; its AMI is found
// through its nodes' tags.
func checkEKSAMI(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cluster, ok := assertStruct[ekstypes.Cluster](res.RawStruct)
	if !ok {
		return NotRead("ami")
	}
	clusterName := res.ID
	if clusterName == "" && cluster.Name != nil {
		clusterName = *cluster.Name
	}
	if clusterName == "" {
		return keyMissing("ami", "clusterName")
	}

	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.EKS == nil {
		return NotRead("ami")
	}

	amiSet := make(map[string]struct{})
	nodes, tagged := clusterTaggedNodes(ctx, c, clusterName)
	for _, n := range nodes {
		if id := aws.ToString(n.ImageId); id != "" {
			amiSet[id] = struct{}{}
		}
	}
	ngs, groups := clusterNodegroups(ctx, c, clusterName)
	templates := nodegroupLaunchTemplateAMIs(ctx, c, ngs, amiSet)
	return relatedAnswer("ami", joinReads(namedTargets(ctx, clients, cache, "ami", mapKeys(amiSet)), tagged, groups, templates))
}

// clusterNodegroups reads the cluster's managed node groups:
// ListNodegroups, then DescribeNodegroup for each. The three node pivots all
// read them here, so each is as complete as the others.
func clusterNodegroups(ctx context.Context, c *ServiceClients, clusterName string) (ngs []ekstypes.Nodegroup, read relatedRead) {
	ngNames, ngComplete, err := listClusterNodegroups(ctx, c.EKS, clusterName)
	var failures []Failure
	for _, got := range readEach(ctx, ngNames, func(ctx context.Context, ngName string) (*eks.DescribeNodegroupOutput, error) {
		return c.EKS.DescribeNodegroup(ctx, &eks.DescribeNodegroupInput{
			ClusterName:   aws.String(clusterName),
			NodegroupName: aws.String(ngName),
		})
	}) {
		if got.err != nil {
			failures = append(failures, FailedCall(got.item, got.err))
			continue
		}
		if got.answer.Nodegroup != nil {
			ngs = append(ngs, *got.answer.Nodegroup)
		}
	}
	return ngs, joinReads(pagedRead(ngComplete, err), relatedRead{gaps: itemGaps("eks-related: DescribeNodegroup", failures, len(ngNames), gapCall)})
}

// nodegroupASGNames lists the Auto Scaling groups behind the node groups.
func nodegroupASGNames(ngs []ekstypes.Nodegroup) []string {
	var names []string
	for _, ng := range ngs {
		if ng.Resources == nil {
			continue
		}
		for _, asg := range ng.Resources.AutoScalingGroups {
			if name := aws.ToString(asg.Name); name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

// nodegroupLaunchTemplateAMIs adds the launch-template AMIs of the node
// groups to amiSet, and says what of the templates was read.
func nodegroupLaunchTemplateAMIs(ctx context.Context, c *ServiceClients, ngs []ekstypes.Nodegroup, amiSet map[string]struct{}) relatedRead {
	var failures []Failure
	ec2API, ec2OK := serviceClient(c, func(c *ServiceClients) EC2API { return c.EC2 })
	templated := slices.DeleteFunc(slices.Clone(ngs), func(ng ekstypes.Nodegroup) bool { return !ngNamesLaunchTemplate(ng.LaunchTemplate) })
	if !ec2OK {
		return relatedRead{gaps: unreadable(len(templated) > 0)}
	}
	for _, got := range readEach(ctx, templated, func(ctx context.Context, ng ekstypes.Nodegroup) (*ec2types.ResponseLaunchTemplateData, error) {
		data, _, err := launchTemplateData(ctx, ec2API, ng.LaunchTemplate.Id, ng.LaunchTemplate.Name, ng.LaunchTemplate.Version)
		return data, err
	}) {
		if got.err != nil {
			failures = append(failures, FailedCall(aws.ToString(got.item.NodegroupName)+"/lt", got.err))
			continue
		}
		if got.answer != nil && aws.ToString(got.answer.ImageId) != "" {
			amiSet[*got.answer.ImageId] = struct{}{}
		}
	}
	return relatedRead{gaps: itemGaps("eks-related: DescribeLaunchTemplateVersions", failures, len(templated), gapCall)}
}

// asgNamesPerDescribe is the maximum number of names DescribeAutoScalingGroups
// accepts in one request; a longer list is refused outright, which would turn a
// large cluster's whole EC2 row into an error.
const asgNamesPerDescribe = 50

// checkEKSEC2 resolves the cluster's EC2 nodes: every tagged node, and the
// members of each managed node group's Auto Scaling groups.
func checkEKSEC2(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	cluster, ok := assertStruct[ekstypes.Cluster](res.RawStruct)
	if !ok {
		return NotRead("ec2")
	}
	clusterName := res.ID
	if clusterName == "" && cluster.Name != nil {
		clusterName = *cluster.Name
	}
	if clusterName == "" {
		return keyMissing("ec2", "clusterName")
	}

	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.EKS == nil {
		return NotRead("ec2")
	}

	seen := make(map[string]struct{})
	nodes, tagged := clusterTaggedNodes(ctx, c, clusterName)
	for _, n := range nodes {
		seen[aws.ToString(n.InstanceId)] = struct{}{}
	}
	ngs, groups := clusterNodegroups(ctx, c, clusterName)
	members := asgInstances(ctx, c, nodegroupASGNames(ngs), seen)
	return relatedAnswer("ec2", joinReads(namedTargets(ctx, clients, cache, "ec2", mapKeys(seen)), tagged, groups, members))
}

// asgInstances adds the members of the named Auto Scaling groups to seen, and
// says what of the groups was read.
func asgInstances(ctx context.Context, c *ServiceClients, asgNames []string, seen map[string]struct{}) (read relatedRead) {
	if len(asgNames) == 0 {
		return relatedRead{}
	}
	if c.AutoScaling == nil {
		return relatedRead{gaps: unreadable(true)}
	}

	for _, got := range readEach(ctx, slices.Collect(slices.Chunk(asgNames, asgNamesPerDescribe)), func(ctx context.Context, batch []string) (pagedItems[asgtypes.AutoScalingGroup], error) {
		return paged(PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]asgtypes.AutoScalingGroup, *string, error) {
			out, err := c.AutoScaling.DescribeAutoScalingGroups(ctx, &autoscalingPkg.DescribeAutoScalingGroupsInput{
				AutoScalingGroupNames: batch,
				NextToken:             token,
			})
			if err != nil {
				return nil, nil, err
			}
			return out.AutoScalingGroups, out.NextToken, nil
		}))
	}) {
		read = joinReads(read, pagedRead(got.answer.complete, got.err))
		for _, asg := range got.answer.items {
			for _, id := range asgMembers(asg) {
				seen[id] = struct{}{}
			}
		}
	}
	return read
}
