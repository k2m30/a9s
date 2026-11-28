// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// predicates.go holds the membership predicates a relationship is read
// through. Both directions of a pivot call the same one, so the two ends of
// a relationship cannot disagree about who belongs to it.
package aws

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	eventbridgetypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// imageRefersToRepo reports whether a container image URI names the ECR
// repository whose RepositoryUri is repoURI. An image URI is
// "<registry>/<repository>[:<tag>|@<digest>]", where the registry is
// "<account>.dkr.ecr.<region>.amazonaws.com" and the repository path may
// itself contain "/". Registry and repository must both be equal: "api" is
// neither "api-worker" nor "team/api", and the same repository name in
// another account or region is another repository.
func imageRefersToRepo(imageURI, repoURI string) bool {
	if repoURI == "" {
		return false
	}
	registry, repo, ok := strings.Cut(imageURI, "/")
	if !ok {
		return false
	}
	repo, _, _ = strings.Cut(repo, "@")
	if tag := strings.LastIndex(repo, ":"); tag >= 0 {
		repo = repo[:tag]
	}
	return registry+"/"+repo == repoURI
}

// routeGatewayTarget returns the id of the target of the given family
// ("igw", "nat", "tgw", "pcx", "eni") that the route sends traffic to, and "" when
// it names none. A blackhole route carries no traffic: AWS leaves the target
// id on the route after the gateway or connection is detached or deleted, so
// it names no live target. GatewayId also carries "local" and virtual
// private gateways, which are no internet gateway.
func routeGatewayTarget(route ec2types.Route, family string) string {
	if route.State == ec2types.RouteStateBlackhole {
		return ""
	}
	switch family {
	case "nat":
		return aws.ToString(route.NatGatewayId)
	case "tgw":
		return aws.ToString(route.TransitGatewayId)
	case "pcx":
		return aws.ToString(route.VpcPeeringConnectionId)
	case "eni":
		return aws.ToString(route.NetworkInterfaceId)
	case "igw":
		if id := aws.ToString(route.GatewayId); strings.HasPrefix(id, "igw-") {
			return id
		}
	}
	return ""
}

// routeTargetsGateway reports whether route sends traffic to targetID. The
// id's own prefix names the family, and so the field it sits in.
func routeTargetsGateway(route ec2types.Route, targetID string) bool {
	family, _, _ := strings.Cut(targetID, "-")
	return targetID != "" && routeGatewayTarget(route, family) == targetID
}

// rtbLiveRouteTarget is the Resolve of a route table's route-target fields:
// the target value names when a route of the table that is not blackholed
// sends traffic to it, as the related checkers read the routes, and "" for a
// target only a blackholed route still names, or for "local" and a virtual
// private gateway in GatewayId.
func rtbLiveRouteTarget(src resource.Resource, value string, _ []resource.Resource) string {
	table, ok := assertStruct[ec2types.RouteTable](src.RawStruct)
	if !ok || !slices.ContainsFunc(table.Routes, func(r ec2types.Route) bool { return routeTargetsGateway(r, value) }) {
		return ""
	}
	return value
}

// refNamesResource reports whether ref — an ARN a service records, such as an
// sqs-protocol subscription's Endpoint or a RedrivePolicy's
// deadLetterTargetArn — names the resource with arn / name. A known ARN is
// the answer, whole: one queue's ARN is the prefix of another's ("…:orders"
// of "…:orders-dlq"), and a queue of the same name in another Region or
// account is another queue. Only a row whose ARN is not known falls back to
// the ARN's last ":" field.
func refNamesResource(ref, arn, name string) bool {
	if arn != "" {
		return ref == arn
	}
	return name != "" && lastSegment(ref, ":") == name
}

// nameUnder reports whether name is parent itself or sits below it at a sep
// boundary: log group "/aws/rds/instance/db-1/error" is under
// "/aws/rds/instance/db-1" and "/aws/rds/instance/db-10/error" is not.
func nameUnder(name, parent, sep string) bool {
	return parent != "" && (name == parent || strings.HasPrefix(name, parent+sep))
}

// logGroupsUnder is the ids of the log groups that sit under one of dirs on a
// "/" boundary; an empty dir names none.
func logGroupsUnder(groups []resource.Resource, dirs ...string) []string {
	var ids []string
	for _, g := range groups {
		if slices.ContainsFunc(dirs, func(dir string) bool { return nameUnder(g.ID, dir, "/") }) {
			ids = append(ids, g.ID)
		}
	}
	return ids
}

// textNames reports whether text holds token as a whole: where token starts
// or ends with a character a name is spelled with, the text around it is not
// one. "acme-npm" is in "token for acme-npm" but not in "acme-npm-internal".
func textNames(text, token string) bool {
	if token == "" {
		return false
	}
	nameChar := func(c byte) bool {
		return c == '-' || c == '_' || c == '.' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	for from := 0; ; {
		i := strings.Index(text[from:], token)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(token)
		if (start == 0 || !nameChar(token[0]) || !nameChar(text[start-1])) &&
			(end == len(text) || !nameChar(token[len(token)-1]) || !nameChar(text[end])) {
			return true
		}
		from = start + 1
	}
}

// sesRecipientMatches reports whether a receipt rule's recipient condition
// applies to the SES identity: an email address, or a domain and the mail of
// its subdomains. A condition is an address, which also matches the address
// with a "+label" added; a domain, which matches its own addresses "but not
// those within its subdomains"; or ".domain", which matches every subdomain
// "but not those within the parent domain".
// https://docs.aws.amazon.com/ses/latest/dg/receiving-email-receipt-rules-console-walkthrough.html
func sesRecipientMatches(recipient, identity string) bool {
	recipient = strings.ToLower(strings.TrimSpace(recipient))
	identity = strings.ToLower(identity)
	subdomains := strings.HasPrefix(recipient, ".")
	rDomain := strings.TrimPrefix(recipient, ".")
	rLocal := ""
	if at := strings.LastIndex(recipient, "@"); at >= 0 {
		rLocal, rDomain = recipient[:at], recipient[at+1:]
	}
	at := strings.LastIndex(identity, "@")
	if at < 0 {
		// A domain identity receives for itself and its subdomains.
		return dnsZoneHosts(identity, rDomain) || subdomains && dnsZoneHosts(rDomain, identity)
	}
	local, domain := identity[:at], identity[at+1:]
	switch {
	case rLocal != "":
		base, _, _ := strings.Cut(local, "+")
		return domain == rDomain && (local == rLocal || !strings.Contains(rLocal, "+") && base == rLocal)
	case subdomains:
		return domain != rDomain && dnsZoneHosts(rDomain, domain)
	}
	return domain == rDomain
}

// publicZoneHolding is the public hosted zone a record called name is written
// in: the innermost zone that hosts it, since a subdomain delegated to a zone
// of its own is answered from that zone and not its parent. A private zone
// answers only inside its VPCs, never for the public DNS a certificate or an
// identity is verified in. Two public zones of the same name are both
// returned: which one the registrar delegates to is not in either.
func publicZoneHolding(zones []resource.Resource, name string) []string {
	var ids []string
	best := -1
	for _, z := range zones {
		zn := canonicalDNS(cmp.Or(z.Fields["name"], z.Name))
		if z.Fields["private_zone"] == "true" || !dnsZoneHosts(zn, name) || len(zn) < best {
			continue
		}
		if len(zn) > best {
			ids, best = nil, len(zn)
		}
		ids = append(ids, z.ID)
	}
	return ids
}

// namesLaunchTemplate reports whether a launch-template specification, which
// carries an id or a name, names the template with ltID / ltName. The Auto
// Scaling and EKS APIs require either of the two on a specification, so a
// group that launches from a template may carry only its name.
func namesLaunchTemplate(specID, specName, ltID, ltName string) bool {
	return (specID != "" && specID == ltID) || (specName != "" && specName == ltName)
}

// dnsZoneHosts reports whether the hosted zone called zoneName is where the
// record called name is written: the zone's name is the record's own name,
// or its parent at a label boundary. "app.notexample.com" ends in the
// characters of "example.com" while being a name in another domain.
func dnsZoneHosts(zoneName, name string) bool {
	zoneName, name = canonicalDNS(zoneName), canonicalDNS(name)
	return zoneName != "" && (name == zoneName || strings.HasSuffix(name, "."+zoneName))
}

// isLambdaENI reports whether the ENI is a Lambda hyperplane ENI, the one
// EC2 creates for a VPC-attached function. EC2 types it "lambda"; its
// RequesterId is an account or service alias that varies, and its
// Description mentions Lambda only by convention.
func isLambdaENI(eni ec2types.NetworkInterface) bool {
	return eni.InterfaceType == ec2types.NetworkInterfaceTypeLambda
}

// efsFileSystemID matches the file system id EFS writes into a mount-target
// ENI's description, in either the documented form "Mount target fsmt-… for
// file system fs-…" or the console's "EFS mount target for fs-… (fsmt-…)".
// The id is taken as a whole token, since the mount target's own id starts
// "fsmt-" and one file system's id can be the prefix of another's; what the
// token is spelled with is not part of the rule.
var efsFileSystemID = regexp.MustCompile(`\bfs-[0-9a-z]+\b`) //nolint:gochecknoglobals // compiled once: intentional package-level var

// efsIDFromENIDescription returns the file system id a mount-target ENI's
// description names.
func efsIDFromENIDescription(desc string) (string, bool) {
	id := efsFileSystemID.FindString(desc)
	return id, id != ""
}

// hyperplaneENIServes reports whether the Lambda Hyperplane ENI is one the
// function uses. "Hyperplane ENIs are associated with a particular
// combination of security groups and VPC subnets": Lambda creates one "the
// first time you attach a function to a VPC using a particular subnet and
// security group combination", and "other functions in your account that use
// the same subnet and security group combination can also use this ENI". The
// ENI's subnet is one of the function's, and its security groups are the
// function's, all of them. The description names only the function the ENI
// was first created for.
// https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc.html
func hyperplaneENIServes(eni ec2types.NetworkInterface, fn lambdatypes.FunctionConfiguration) bool {
	if !isLambdaENI(eni) || fn.VpcConfig == nil || !slices.Contains(fn.VpcConfig.SubnetIds, aws.ToString(eni.SubnetId)) {
		return false
	}
	groups := make([]string, 0, len(eni.Groups))
	for _, g := range eni.Groups {
		groups = append(groups, aws.ToString(g.GroupId))
	}
	want := slices.Clone(fn.VpcConfig.SecurityGroupIds)
	slices.Sort(groups)
	slices.Sort(want)
	return slices.Equal(slices.Compact(groups), slices.Compact(want))
}

// eniMountsFileSystem reports whether the ENI is a mount target of the file
// system with fsID.
func eniMountsFileSystem(eni ec2types.NetworkInterface, fsID string) bool {
	id, ok := efsIDFromENIDescription(aws.ToString(eni.Description))
	return ok && id == fsID
}

// dnsAliasNames reports whether name, as written in a Route 53 alias target
// or a CloudFront origin, names host. DNS is case-insensitive, Route 53
// writes an alias target fully qualified with a trailing dot, and an alias
// to a load balancer's dual-stack name carries a "dualstack." prefix.
func dnsAliasNames(name, host string) bool {
	host = canonicalDNS(host)
	return host != "" && strings.TrimPrefix(canonicalDNS(name), "dualstack.") == host
}

// maybeELBDNS reports whether name could be a load balancer's own DNS name.
// Every one of them carries an "elb" label: before the region for a network
// or gateway load balancer, after it for an application or classic one.
func maybeELBDNS(name string) bool {
	return strings.Contains(canonicalDNS(name), ".elb.")
}

// elbDNSRegion is the Region a load balancer's own DNS name names: the label
// after "elb" in "{name}-{id}.elb.{region}.amazonaws.com"
// (https://docs.aws.amazon.com/elasticloadbalancing/latest/application/application-load-balancers.html#dns-name),
// the one before it in "{name}-{id}.{region}.elb.amazonaws.com"
// (docs/resources/cf.md §elb). "" when the name names none.
func elbDNSRegion(name string) string {
	labels := strings.Split(canonicalDNS(name), ".")
	for i, label := range labels {
		if label != "elb" || i+1 >= len(labels) {
			continue
		}
		if next := labels[i+1]; next != "amazonaws" {
			return next
		}
		if i >= 2 {
			return labels[i-1]
		}
	}
	return ""
}

// lambdaRefNamesFunction reports whether ref — an EventBridge target ARN, an
// SNS subscription endpoint, an S3 notification destination, a registered ALB
// target or a Lambda@Edge association — names the Lambda function row fnID.
// Those services all accept an alias- or version-qualified ARN, which names
// the function the alias or version belongs to; a row of this type is a
// function of the session's own account and Region, so a reference AWS
// attributes to another one names a different function of the same name.
func lambdaRefNamesFunction(ref, fnID string, rc domain.RefContext) bool {
	if ref == "" || fnID == "" {
		return false
	}
	id, local := resource.ResolveRef("lambda", ref, rc)
	return local && id == fnID
}

// ngOwnsInstance reports whether an EC2 instance carrying tags is a node of
// the managed node group nodegroupName of cluster clusterName. EKS writes
// eks:nodegroup-name, and eks:cluster-name beside it, on every instance a
// managed node group launches, so an instance missing the tag is a node of
// no group rather than a node of every group of that name. Both directions
// of the ec2 ↔ ng pair read it.
func ngOwnsInstance(tags []ec2types.Tag, nodegroupName, clusterName string) bool {
	if nodegroupName == "" || tagValue(tags, "eks:nodegroup-name") != nodegroupName {
		return false
	}
	return clusterName == "" || tagValue(tags, "eks:cluster-name") == clusterName
}

// amiSnapshotIDs is the snapshots the AMI's EBS block devices are created
// from, Image.BlockDeviceMappings[].Ebs.SnapshotId
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_EbsBlockDevice.html).
// AWS refuses to delete a snapshot a registered AMI is created from, so the
// ebs-snap findings that advise deleting one read the same relation.
func amiSnapshotIDs(img ec2types.Image) []string {
	var ids []string
	for _, bdm := range img.BlockDeviceMappings {
		if bdm.Ebs != nil && aws.ToString(bdm.Ebs.SnapshotId) != "" {
			ids = append(ids, *bdm.Ebs.SnapshotId)
		}
	}
	return ids
}

// snapshotsOfVolume is the rows of snaps taken from the volume volumeID: the
// snapshots whose VolumeId names it. A copied snapshot names a placeholder
// volume rather than its source (ebsSnapParentIsLocal), so it is none of them.
func snapshotsOfVolume(snaps []resource.Resource, volumeID string) []resource.Resource {
	var out []resource.Resource
	for _, s := range snaps {
		if volumeID != "" && s.Fields["volume_id"] == volumeID && ebsSnapParentIsLocal(s.RawStruct) {
			out = append(out, s)
		}
	}
	return out
}

// trailLogGroup is the log group the trail delivers its events to, as an id
// of rc's logs list: the group its CloudWatchLogsLogGroupArn names, whatever
// the group is called. ok is false when the trail names none, or names a group
// of another account or Region.
func trailLogGroup(trail cloudtrailtypes.Trail, rc domain.RefContext) (string, bool) {
	arn := aws.ToString(trail.CloudWatchLogsLogGroupArn)
	if arn == "" {
		return "", false
	}
	return resource.ResolveRef("logs", arn, rc)
}

// sqsDeadLetterSources is the ids of the queues whose redrive policy makes
// the queue with arn / name their dead-letter queue (deadLetterTargetArn).
func sqsDeadLetterSources(queues []resource.Resource, arn, name string) []string {
	var ids []string
	for _, q := range queues {
		raw, ok := assertStruct[SQSQueueAttributesRow](q.RawStruct)
		if !ok || q.ID == name {
			continue
		}
		if refNamesResource(sqsRedriveTarget(raw.Attributes["RedrivePolicy"]), arn, name) {
			ids = append(ids, q.ID)
		}
	}
	return ids
}

// lambdaDeadLetterTarget is the queue or topic ARN a function's
// DeadLetterConfig.TargetArn names, which ListFunctions returns and the
// lambda fetcher keeps in Fields["dlq_target_arn"].
func lambdaDeadLetterTarget(fn resource.Resource) string { return fn.Fields["dlq_target_arn"] }

// ebTargetDeadLetterQueue is the queue ARN an EventBridge target's
// DeadLetterConfig.Arn names: "the ARN of the SQS queue specified as the
// target for the dead-letter queue"
// (https://docs.aws.amazon.com/eventbridge/latest/APIReference/API_DeadLetterConfig.html).
func ebTargetDeadLetterQueue(t eventbridgetypes.Target) string {
	if t.DeadLetterConfig == nil {
		return ""
	}
	return aws.ToString(t.DeadLetterConfig.Arn)
}

// snsSubDeadLetterQueue is the queue ARN an SNS subscription's RedrivePolicy
// attribute names (deadLetterTargetArn), the queue SNS moves undeliverable
// messages to (https://docs.aws.amazon.com/sns/latest/dg/sns-configure-dead-letter-queue.html).
func snsSubDeadLetterQueue(attrs map[string]string) string {
	return sqsRedriveTarget(attrs["RedrivePolicy"])
}

// ltSecurityGroupIDs is the security groups a launch template version
// launches with: SecurityGroupIds and NetworkInterfaces[].Groups, which the
// API keeps mutually exclusive. SecurityGroups holds EC2-Classic names.
func ltSecurityGroupIDs(data *ec2types.ResponseLaunchTemplateData) []string {
	if data == nil {
		return nil
	}
	ids := slices.Clone(data.SecurityGroupIds)
	for _, ni := range data.NetworkInterfaces {
		ids = append(ids, ni.Groups...)
	}
	return ids
}

// sgRuleGroupIDs is the other groups the group's own rules name: the
// UserIdGroupPairs[].GroupId of its IpPermissions and IpPermissionsEgress
// (https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_UserIdGroupPair.html).
// foreign is set when a pair names a group of another account, which no row
// of this account's list is.
func sgRuleGroupIDs(sg ec2types.SecurityGroup) (refs []string, foreign bool) {
	self := aws.ToString(sg.GroupId)
	for _, p := range append(slices.Clone(sg.IpPermissions), sg.IpPermissionsEgress...) {
		for _, pair := range p.UserIdGroupPairs {
			switch id := aws.ToString(pair.GroupId); {
			case pair.UserId != nil && sg.OwnerId != nil && *pair.UserId != *sg.OwnerId:
				foreign = true
			case id != self:
				refs = append(refs, id)
			}
		}
	}
	return refs, foreign
}
