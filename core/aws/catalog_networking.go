// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"reflect"

	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"
	transfertypes "github.com/aws/aws-sdk-go-v2/service/transfer/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func colorTG(r domain.Resource) domain.Color {
	if c, ok := colorFromAnyFinding(r); ok {
		return c
	}
	return domain.ColorHealthy
}

var networkingTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:          "Load Balancers",
		ShortName:     "elb",
		RowTypes:      []reflect.Type{reflect.TypeFor[elbv2types.LoadBalancer]()},
		RefToID:       elbRefToID,
		Aliases:       []string{"elb", "alb", "nlb", "loadbalancers", "load-balancers"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["load_balancer_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "ec2/home?region="+region+"#LoadBalancer:loadBalancerArn="+arn)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 32},
			{Key: "dns_name", Title: "DNS Name", Width: 48},
			{Key: "type", Title: "Type", Width: 12},
			{Key: "scheme", Title: "Scheme", Width: 14},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "elb_listeners",
			Key:            "enter",
			ContextKeys:    map[string]string{"load_balancer_arn": "load_balancer_arn", "lb_name": "Name"},
			DisplayNameKey: "lb_name",
		}},
		ComputedDetailPaths: []string{"Attributes"},
		DetailEnrich:        enrichELB,
		Color:               colorAnyFindingOrHealthy,
		Kind:                elbKind,
		Kinds:               enumValues[elbv2types.LoadBalancerTypeEnum](),
		StateEnum:           enumValues[elbv2types.LoadBalancerStateEnum](),
		NormalStates:        []string{string(elbv2types.LoadBalancerStateEnumActive)},
		UnknownState:        CodeELBUnrecognisedState,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.ELBv2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchLoadBalancersPage(ctx, c.ELBv2, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: elbSignals},
		FieldKeys: []string{"name", "dns_name", "type", "scheme", "state", "vpc_id", "load_balancer_arn"},
		Related: []domain.RelatedDef{
			{TargetType: "tg", DisplayName: "Target Groups", Checker: checkELBTargetGroups, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "alarm", DisplayName: "CW Alarms", Checker: checkELBAlarms, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkELBSG, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkELBVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkELBCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "acm", DisplayName: "ACM Certificates", Checker: checkELBACM, Truncated: true, Mirror: true},
			{TargetType: "cf", DisplayName: "CloudFront", Checker: checkELBCF, Truncated: true, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkELBENI, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "s3", DisplayName: "S3 Buckets", Checker: checkELBS3, NeedsTargetCache: true, Truncated: true},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkELBSubnet, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "waf", DisplayName: "WAF Web ACLs", Checker: checkELBWAF, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("elb")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
			{FieldPath: "SecurityGroups", TargetType: "sg"},
			{FieldPath: "AvailabilityZones.SubnetId", TargetType: "subnet"},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeELBUnrecognisedState, "<state>", "wave1", "AWS reports a load balancer state a9s does not recognise, so a9s cannot tell whether it routes traffic. Check it in the AWS console before relying on it."),
			{Code: CodeELBStateProvisioning, Phrase: "provisioning", Severity: domain.SevWarn, Source: "wave1", Detail: "The load balancer is still being built and is not yet accepting traffic. This normally clears in a few minutes; if it does not, its subnets are usually out of free IP addresses.", States: []string{"provisioning"}, Class: catalog.LifecycleTransitional},
			{Code: CodeELBStateActiveImpaired, Phrase: "active impaired", Severity: domain.SevWarn, Source: "wave1", Detail: "The load balancer is serving traffic but could not set up or scale in at least one availability zone, so capacity there is degraded. Check that every attached subnet has spare IP addresses.", States: []string{"active_impaired"}, Class: catalog.LifecycleFailedLive, SeverityDeviates: true},
			{Code: CodeELBStateFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The load balancer could not be created and will not recover on its own. It has to be deleted and recreated; nothing routes through it in the meantime.", States: []string{"failed"}, Class: catalog.LifecycleFailedLive},
			{Code: elbCodeMisconfigured, Phrase: "deletion protection or access logs disabled", Severity: domain.SevWarn, Source: "wave2", Detail: "This load balancer can be deleted with a single call, or is not writing access logs, so an outage is one call away, or leaves no record of the requests that hit it. Turn deletion protection on and point access logs at a bucket."},
			{Code: elbCodeDesyncMitigationOff, Phrase: "HTTP desync mitigation off", Severity: domain.SevWarn, Source: "wave2", OnlyKinds: []string{string(elbv2types.LoadBalancerTypeEnumApplication)}, Detail: "The load balancer forwards requests it knows are ambiguous instead of rejecting them, so a crafted request can be interpreted one way by the balancer and another by the target. Set the desync mitigation mode to defensive or strictest."},
			{Code: elbCodeInvalidHeadersKept, Phrase: "invalid HTTP headers not dropped", Severity: domain.SevWarn, Source: "wave2", OnlyKinds: []string{string(elbv2types.LoadBalancerTypeEnumApplication)}, Detail: "Headers that are not valid HTTP are passed through to the targets instead of being dropped, which is how request smuggling reaches an application. Turn on dropping of invalid header fields."},
			{Code: elbCodePlainHTTPListener, Phrase: "<port(s) LIST> in the clear", Severity: domain.SevWarn, Source: "wave2", Detail: "A listener on this load balancer carries traffic in the clear, so credentials and session cookies cross the network readable by anyone on the path; the ports are listed below. Terminate TLS on the listener, or redirect it to an HTTPS listener."},
			{Code: elbCodeWeakTLSPolicy, Phrase: "weak TLS policy on <port(s) LIST>", Severity: domain.SevWarn, Source: "wave2", Detail: "A listener's security policy still negotiates TLS 1.0 or 1.1, so a client can be steered onto a breakable connection; the ports are listed below. Move the listener to a security policy whose protocols start at TLS 1.2."},
		},
	},
	{
		Name:      "Target Groups",
		ShortName: "tg",
		FieldKinds: map[string]domain.Kind{
			"port": domain.KindCount,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[elbv2types.TargetGroup]()},
		RefToID:        tgRefToID,
		LifecycleKey:   "health_summary",
		HumanizeFields: []string{"protocol", "ProtocolVersion"},
		Aliases:        []string{"tg", "targetgroups", "target-groups"},
		Category:       "NETWORKING",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["target_group_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "ec2/home?region="+region+"#TargetGroup:targetGroupArn="+arn)
		},
		Columns: []domain.Column{
			{Key: "target_group_name", Title: "Target Group", Width: 32},
			{Key: "port", Title: "Port", Width: 8},
			{Key: "protocol", Title: "Protocol", Width: 10},
			{Key: "health_summary", Title: "Status", Width: 14},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "target_type", Title: "Target Type", Width: 12},
			{Key: "health_check_path", Title: "Health Check", Width: 24},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "tg_health",
			Key:            "enter",
			ContextKeys:    map[string]string{"target_group_arn": "target_group_arn"},
			DisplayNameKey: "Name",
		}},
		ComputedDetailPaths: []string{"Attributes"},
		DetailEnrich:        enrichTargetGroup,
		Color:               colorTG,
		FetcherClients:      clientsOf(func(c *ServiceClients) []any { return []any{c.ELBv2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchTargetGroupsPage(ctx, c.ELBv2, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 10, Signals: tgSignals},
		IssueEnricherFieldKeys: signalFields(tgSignals...),
		// checkLambdaTG (the lambda:tg pivot) calls DescribeTargetHealth with
		// target_group_arn read off tg rows replayed from the disk cache,
		// which carries Fields but no RawStruct.
		FieldKeys: []string{"target_group_name", "target_group_arn", "port", "protocol", "vpc_id", "target_type", "health_check_path"},
		Related: []domain.RelatedDef{
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkTGELB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ecs-svc", DisplayName: "ECS Services", Checker: checkTGECSSvc, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "asg", DisplayName: "Auto Scaling Groups", Checker: checkTGASG, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "alarm", DisplayName: "CW Alarms", Checker: checkTGAlarm, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkTGVPC, NeedsTargetCache: true, Truncated: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkTGCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkTGEC2, Distinct: "the instances registered as targets, from DescribeTargetHealth"},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkTGLambda, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("tg")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
			{FieldPath: "LoadBalancerArns", TargetType: "elb"},
		},
		Findings: []catalog.FindingDef{
			{Code: tgCodeAllTargetsUnhealthy, Phrase: "all <N target(s)> unhealthy", Severity: domain.SevBroken, Source: "wave2", Detail: "Every registered target is failing its health check, so the load balancer has nowhere to send a request and whatever sits in front of this group is down. Check the targets themselves, then the health-check path, port and matcher the group is configured with."},
			{Code: tgCodeUnhealthyTargets, Phrase: "unhealthy targets: <N>/<M>", Severity: domain.SevWarn, Source: "wave2", Detail: "Some of this group's targets are failing their health checks, so every request is landing on the ones that are left. Each failing target is listed with the reason its health check gave; fix or replace them before the remaining targets run out of headroom."},
		},
	},
	{
		Name:      "Security Groups",
		ShortName: "sg",
		FieldKinds: map[string]domain.Kind{
			"wide_open": domain.KindBool,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.SecurityGroup]()},
		RefToID:       sgRefToID,
		LifecycleKey:  "risk_summary",
		Aliases:       []string{"sg", "securitygroups", "security-groups"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#SecurityGroup:groupId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "group_name", Title: "Group Name", Width: 28},
			{Key: "group_id", Title: "Group ID", Width: 24},
			{Key: "risk_summary", Title: "Status", Width: 22},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "description", Title: "Description", Width: 36},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchSecurityGroupsPage(ctx, c.EC2, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Reads: []string{"eni", "lt", "sg"}, Signals: sgSignals},
		FieldKeys: []string{"group_id", "group_name", "vpc_id", "description", "dangerous_open_count", "wide_open", "open_ports"},
		Related: []domain.RelatedDef{
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkSGVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkSGEC2, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkSGENI, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkSGELB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkSGLambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkSGCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "sg", DisplayName: "Referenced SGs", Checker: checkSGSG, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("sg")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
		},
		Findings: []catalog.FindingDef{
			{Code: sgCodeWideOpen, Phrase: "all ports open to <range>", Severity: domain.SevBroken, Source: "wave1", Detail: "One ingress rule opens every port and protocol to the whole internet, so nothing this group protects is reachable only from where you intended. Replace it with rules naming the ports each workload actually serves and the addresses allowed to reach them."},
			{Code: sgCodeDangerousPorts, Phrase: "<port(s) LIST> open to <range>", Severity: domain.SevBroken, Source: "wave1", Detail: "An administrative or database port on this group accepts connections from any address on the internet, which is how credential-stuffing and direct database access start. Narrow the rule to the addresses that need it, or move the access behind a bastion or private link."},
			{Code: sgCodeDefaultWithRules, Phrase: sgDefaultWithRulesPhrase, Severity: domain.SevWarn, Source: "wave1", Detail: "The VPC's default security group still carries rules, and AWS attaches it to any resource launched without an explicit group. Remove every ingress rule and every egress rule other than the AWS-created allow-all, and give each workload its own group."},
			{Code: sgCodeUnused, Phrase: sgUnusedPhrase, Severity: domain.SevWarn, Source: "wave2", Detail: "No network interface, launch template or other security group in this account names this group, so its rules protect nothing and its name still gets picked from the console list. Delete it, or attach it to the workload it was written for."},
		},
	},
	{
		Name:          "VPCs",
		ShortName:     "vpc",
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.Vpc]()},
		RefToID:       vpcRefToID,
		Aliases:       []string{"vpc", "vpcs"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#VpcDetails:VpcId="+r.ID)
		},
		FieldKinds: map[string]domain.Kind{
			"is_default":        domain.KindBool,
			"flow_logs":         domain.KindBool,
			"subnet_ids_unread": domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 24},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "cidr_block", Title: "CIDR Block", Width: 18},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "is_default", Title: "Default", Width: 9},
			{Key: "flow_logs", Title: "Flow Logs", Width: 10},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ec2types.VpcState](),
		NormalStates:   []string{string(ec2types.VpcStateAvailable)},
		UnknownState:   CodeVPCUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchVPCsPage(ctx, c.EC2, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: vpcSignals},
		IssueEnricherFieldKeys: signalFields(vpcSignals...),
		FieldKeys:              []string{"vpc_id", "name", "cidr_block", "state", "is_default", "subnet_ids", "subnet_ids_unread"},
		Related: []domain.RelatedDef{
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkVPCSubnet, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkVPCSG, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkVPCEC2, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkVPCELB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "nat", DisplayName: "NAT Gateways", Checker: checkVPCNAT, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "igw", DisplayName: "Internet Gateways", Checker: checkVPCIGW, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkVPCRTB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "vpce", DisplayName: "VPC Endpoints", Checker: checkVPCVPCE, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkVPCCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkVPCENI, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "tgw", DisplayName: "Transit Gateways", Checker: checkVPCTGW, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("vpc")},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeVPCUnrecognisedState, "<state>", "wave1", "AWS reports a VPC state a9s does not recognise, so a9s cannot tell whether resources can be placed in it. Check it in the AWS console before relying on it."),
			{Code: CodeVPCStateDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The VPC is being deleted. Anything still placed in it has to be gone before the deletion completes; if this was not intended, recreate it from its infrastructure code before workloads need it.", States: []string{"deleting"}, Class: catalog.LifecycleTearingDown},
			{Code: CodeVPCStatePending, Phrase: "pending", Severity: domain.SevWarn, Source: "wave1", Detail: "The VPC is still being created, so subnets, gateways and endpoints cannot be attached to it yet. Wait for it to become available before building into it.", States: []string{"pending"}, Class: catalog.LifecycleTransitional},
			{Code: vpcCodeNoFlowLogs, Phrase: "no active VPC flow logs", Severity: domain.SevWarn, Source: "wave2", Detail: "No delivering flow log covers this VPC — none on the VPC itself, and not one on every subnet; a flow log whose delivery fails writes nothing — so there is no record of what connected to what, and during an incident that question cannot be answered afterwards. Enable a flow log on the VPC, to CloudWatch Logs or to S3, and fix any failing delivery named below."},
		},
	},
	{
		Name:      "Subnets",
		ShortName: "subnet",
		FieldKinds: map[string]domain.Kind{
			"auto_public_ip": domain.KindBool,
			"available_ips":  domain.KindCount,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.Subnet]()},
		RefToID:       subnetRefToID,
		Aliases:       []string{"subnet", "subnets"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#SubnetDetails:subnetId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 28},
			{Key: "subnet_id", Title: "Subnet ID", Width: 26},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "cidr_block", Title: "CIDR Block", Width: 18},
			{Key: "availability_zone", Title: "AZ", Width: 14},
			{Key: "state", Title: "Status", Width: 12},
			{Title: "Public", Path: "MapPublicIpOnLaunch", Width: 8},
			{Key: "available_ips", Title: "Available IPs", Width: 14},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ec2types.SubnetState](),
		NormalStates:   []string{string(ec2types.SubnetStateAvailable)},
		UnknownState:   CodeSubnetUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchSubnetsPage(ctx, c.EC2, continuationToken)
		}),
		FieldKeys: []string{"subnet_id", "name", "vpc_id", "cidr_block", "availability_zone", "state", "available_ips", "auto_public_ip"},
		Related: []domain.RelatedDef{
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkSubnetEC2, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkSubnetENI, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "nat", DisplayName: "NAT Gateways", Checker: checkSubnetNAT, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkSubnetELB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkSubnetRTB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkSubnetCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkSubnetVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "asg", DisplayName: "Auto Scaling Groups", Checker: checkSubnetASG, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "efs", DisplayName: "EFS File Systems", Checker: checkSubnetEFS, Truncated: true, Mirror: true},
			{TargetType: "eks", DisplayName: "EKS Clusters", Checker: checkSubnetEKS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "vpce", DisplayName: "VPC Endpoints", Checker: checkSubnetVPCE, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("subnet")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeSubnetUnrecognisedState, "<state>", "wave1", "AWS reports a subnet state a9s does not recognise, so a9s cannot tell whether launches into it can get an address. Check it in the AWS console before relying on it."),
			{Code: CodeSubnetStatePending, Phrase: "pending", Severity: domain.SevWarn, Source: "wave1", Detail: "The subnet is still being created and cannot host network interfaces yet. Wait for it to become available before launching into it.", States: []string{"pending"}, Class: catalog.LifecycleTransitional},
			{Code: CodeSubnetStateUnavailable, Phrase: "unavailable", Severity: domain.SevBroken, Source: "wave1", Detail: "The subnet is not usable, so anything scheduled into it fails to get an address — which presents as launch failures rather than as a subnet problem. Check the Availability Zone's status and the subnet's configuration, and place workloads elsewhere meanwhile.", States: []string{"unavailable"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSubnetStateFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The subnet could not be created, so any launch template, node group or service that names it will fail. Recreate it, or repoint the resources that reference it at a working subnet.", States: []string{"failed"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSubnetStateFailedInsufficientCapacity, Phrase: "failed-insufficient-capacity", Severity: domain.SevBroken, Source: "wave1", Detail: "AWS had no capacity in this Availability Zone to create the subnet, so nothing can be placed here. Use another zone, and spread the workload's subnets across zones so one zone's capacity cannot block it again.", States: []string{"failed-insufficient-capacity"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeSubnetAutoPublicIP, Phrase: SubnetAutoPublicIPPhrase, Severity: domain.SevWarn, Source: "wave1", Detail: "Every instance launched into this subnet is given a public address by default, so a workload reaches the internet whether or not its owner intended it to. Turn the subnet's auto-assign public address setting off and attach an elastic address to the instances that genuinely need one."},
		},
	},
	{
		Name:      "Route Tables",
		ShortName: "rtb",
		FieldKinds: map[string]domain.Kind{
			"is_main":                domain.KindBool,
			"associations_count":     domain.KindCount,
			"blackhole_routes_count": domain.KindCount,
			"routes_count":           domain.KindCount,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.RouteTable]()},
		Aliases:       []string{"rtb", "routetables", "route-tables"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#RouteTableDetails:RouteTableId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 28},
			{Key: "route_table_id", Title: "Route Table ID", Width: 26},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "state", Title: "Status", Width: 8},
			{Key: "routes_count", Title: "Routes", Width: 8},
			{Key: "associations_count", Title: "Assoc.", Width: 8},
			{Key: "blackhole_routes_count", Title: "Blackholes", Width: 10},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchRouteTablesPage(ctx, c.EC2, continuationToken)
		}),
		FieldKeys: []string{"route_table_id", "name", "vpc_id", "routes_count", "associations_count", "blackhole_routes_count", "is_main"},
		Related: []domain.RelatedDef{
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkRTBSubnet, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "nat", DisplayName: "NAT Gateways", Checker: checkRTBNAT, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "igw", DisplayName: "Internet Gateways", Checker: checkRTBIGW, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkRTBCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkRTBVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkRTBENI},
			{TargetType: "tgw", DisplayName: "Transit Gateways", Checker: checkRTBTGW, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "vpce", DisplayName: "VPC Endpoints", Checker: checkRTBVPCE, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("rtb")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
			{FieldPath: "Associations.SubnetId", TargetType: "subnet"},
			{FieldPath: "Routes.NatGatewayId", TargetType: "nat", Resolve: rtbLiveRouteTarget},
			{FieldPath: "Routes.GatewayId", TargetType: "igw", Resolve: rtbLiveRouteTarget},
			{FieldPath: "Routes.NetworkInterfaceId", TargetType: "eni", Resolve: rtbLiveRouteTarget},
			{FieldPath: "Routes.TransitGatewayId", TargetType: "tgw", Resolve: rtbLiveRouteTarget},
			{FieldPath: "Routes.VpcPeeringConnectionId", TargetType: "vpc-peer", Resolve: rtbLiveRouteTarget},
		},
		Findings: []catalog.FindingDef{
			{Code: rtbCodeBlackholeRoute, Phrase: "blackhole route (target deleted)", Severity: domain.SevBroken, Source: "wave1", Detail: "A route in this table points at a gateway or interface that no longer exists, so traffic matching it is dropped silently — from the instance's side it looks like a firewall problem. Repoint the route at a live target or remove it."},
			{Code: rtbCodeOrphanUnassociated, Phrase: "no subnet associations", Severity: domain.SevWarn, Source: "wave1", Detail: "No subnet uses this route table, so the routes in it affect nothing; if it was meant to carry traffic somewhere, that traffic is following the main table instead. Associate the subnets it was written for, or delete it."},
		},
	},
	{
		Name:          "NAT Gateways",
		ShortName:     "nat",
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.NatGateway]()},
		Aliases:       []string{"nat", "natgateways", "nat-gateways"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#NatGatewayDetails:natGatewayId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 24},
			{Key: "nat_gateway_id", Title: "NAT Gateway ID", Width: 26},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "subnet_id", Title: "Subnet ID", Width: 26},
			{Key: "state", Title: "Status", Width: 12},
			{Title: "Failure", Path: "FailureCode", Width: 22},
			{Key: "public_ip", Title: "Public IP", Width: 16},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ec2types.NatGatewayState](),
		NormalStates:   []string{string(ec2types.NatGatewayStateAvailable)},
		UnknownState:   CodeNATUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchNatGatewaysPage(ctx, c.EC2, continuationToken)
		}),
		FieldKeys: []string{"nat_gateway_id", "name", "vpc_id", "subnet_id", "state", "public_ip"},
		Related: []domain.RelatedDef{
			{TargetType: "vpc", DisplayName: "VPCs", Checker: checkNATVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkNATSubnet, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkNATRTB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkNATAlarm, NeedsTargetCache: true, Truncated: true},
			{TargetType: "eip", DisplayName: "Elastic IPs", Checker: checkNATEIP, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkNATENI, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("nat")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
			{FieldPath: "SubnetId", TargetType: "subnet"},
			{FieldPath: "NatGatewayAddresses.AllocationId", TargetType: "eip"},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeNATUnrecognisedState, "<state>", "wave1", "AWS reports a NAT gateway state a9s does not recognise, so a9s cannot tell whether private subnets have an outbound path through it. Check it in the AWS console before relying on it."),
			{Code: CodeNATStatePending, Phrase: "pending", Severity: domain.SevWarn, Source: "wave1", Detail: "The gateway is still being created, so private subnets routed at it have no outbound path yet. Wait for it to become available before expecting egress to work.", States: []string{"pending"}, Class: catalog.LifecycleTransitional},
			{Code: CodeNATStateDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The gateway is going away, and once it does every subnet routed through it loses outbound internet access. Confirm the replacement exists and the route tables point at it before this finishes.", States: []string{"deleting"}, Class: catalog.LifecycleTearingDown},
			{Code: CodeNATStateFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The gateway could not be created, so the private subnets routing through it have no path out and their workloads fail on any external call. Check the Elastic IP and the public subnet it was placed in, then create it again.", States: []string{"failed"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeNATStateDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: []string{"deleted"}, Class: catalog.LifecycleEnded},
		},
	},
	{
		Name:          "Internet Gateways",
		ShortName:     "igw",
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.InternetGateway]()},
		RefToID:       igwRefToID,
		Aliases:       []string{"igw", "internetgateways", "internet-gateways"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#InternetGateway:internetGatewayId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 28},
			{Key: "igw_id", Title: "IGW ID", Width: 26},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "state", Title: "Status", Width: 12},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      igwAttachmentStates,
		NormalStates:   []string{"available", "attached"},
		UnknownState:   CodeIGWUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchInternetGatewaysPage(ctx, c.EC2, continuationToken)
		}),
		FieldKeys: []string{"igw_id", "name", "vpc_id", "state", "attachments_count"},
		Related: []domain.RelatedDef{
			{TargetType: "vpc", DisplayName: "VPCs", Checker: checkIGWVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkIGWRTB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("igw")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "Attachments.VpcId", TargetType: "vpc"},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeIGWUnrecognisedState, "<state>", "wave1", "AWS reports an internet gateway attachment state a9s does not recognise, so a9s cannot tell whether the VPC has an internet path. Check it in the AWS console before relying on it."),
			{Code: CodeIGWStateAttaching, Phrase: "attaching", Severity: domain.SevWarn, Source: "wave1", Detail: "The gateway is still being attached, so the VPC has no internet path through it yet. Wait for the attachment to complete before testing egress or public addressing.", States: []string{"attaching"}, Class: catalog.LifecycleTransitional},
			{Code: CodeIGWStateDetaching, Phrase: "detaching", Severity: domain.SevWarn, Source: "wave1", Detail: "The gateway is being detached and the call cannot be taken back. When it completes the VPC loses its internet path: public instances stop being reachable and outbound calls fail. If this was not intended, reattach it once the detachment finishes and check the route tables still point at it.", States: []string{"detaching"}, Class: catalog.LifecycleTransitional},
			{Code: CodeIGWNoAttachments, Phrase: "no VPC attachments", Severity: domain.SevWarn, Source: "wave1", Detail: "This gateway belongs to no VPC, so it routes nothing. Attach it to the VPC it was created for, or delete it so it stops appearing as available infrastructure.", States: []string{"detached"}, Class: catalog.LifecyclePaused, SeverityDeviates: true},
		},
	},
	{
		Name:           "Elastic IPs",
		ShortName:      "eip",
		RowTypes:       []reflect.Type{reflect.TypeFor[ec2types.Address]()},
		LifecycleKey:   "status",
		HumanizeFields: []string{"status"},
		Aliases:        []string{"eip", "elastic-ips", "elasticips"},
		Category:       "NETWORKING",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#ElasticIpDetails:AllocationId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 24},
			{Key: "allocation_id", Title: "Allocation ID", Width: 26},
			{Key: "public_ip", Title: "Public IP", Width: 16},
			{Key: "status", Title: "Status", Width: 12},
			{Key: "association_id", Title: "Association", Width: 26},
			{Key: "instance_id", Title: "Instance", Width: 20},
			{Key: "domain", Title: "Domain", Width: 8},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, _ string) (resource.FetchResult, error) {
			resources, err := FetchElasticIPs(ctx, c.EC2)
			if err != nil {
				return resource.FetchResult{}, err
			}
			return resource.FetchResult{
				Resources:  resources,
				Pagination: &resource.PaginationMeta{IsTruncated: false, TotalHint: len(resources), PageSize: len(resources)},
			}, nil
		}),
		FieldKeys: []string{"allocation_id", "name", "public_ip", "association_id", "instance_id", "domain", "status"},
		Related: []domain.RelatedDef{
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkEIPEC2, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkEIPENI, Mirror: true},
			{TargetType: "nat", DisplayName: "NAT Gateways", Checker: checkEIPNAT, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "asg", DisplayName: "Auto Scaling Groups", Checker: checkEIPASG, NeedsTargetCache: true, Truncated: true},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkEIPCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ecs", DisplayName: "ECS Clusters", Checker: checkEIPECS, Truncated: true},
			{TargetType: "ecs-svc", DisplayName: "ECS Services", Checker: checkEIPECSSvc, Truncated: true},
			{TargetType: "ecs-task", DisplayName: "ECS Tasks", Checker: checkEIPECSTask, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("eip")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "InstanceId", TargetType: "ec2"},
			{FieldPath: "NetworkInterfaceId", TargetType: "eni"},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeEIPUnassociated, Phrase: "unassociated", Severity: domain.SevWarn, Source: "wave1", Detail: "The address is allocated but attached to nothing, so AWS bills for it by the hour while it does no work — and it stays reserved, which only helps if something is about to claim it. Release it, or attach it to the instance or gateway it was held for."},
		},
	},
	{
		Name:      "VPC Endpoints",
		ShortName: "vpce",
		FieldKinds: map[string]domain.Kind{
			"type": domain.KindEnum,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[ec2types.VpcEndpoint]()},
		HumanizeFields: []string{"state"},
		Aliases:        []string{"vpce", "vpc-endpoints", "vpcendpoints"},
		Category:       "NETWORKING",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#EndpointDetails:vpcEndpointId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "service_name", Title: "Service Name", Width: 40},
			{Key: "vpce_id", Title: "Endpoint ID", Width: 26},
			{Key: "type", Title: "Type", Width: 12},
			{Key: "state", Title: "Status", Width: 12},
			{Title: "Last Error", Path: "LastError.Message", Width: 32},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      vpceStates,
		NormalStates:   []string{"available"},
		UnknownState:   CodeVPCEUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchVPCEndpointsPage(ctx, c.EC2, continuationToken)
		}),
		FieldKeys: []string{"vpce_id", "service_name", "type", "state", "vpc_id"},
		Related: []domain.RelatedDef{
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkVPCESubnet, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkVPCESG, NeedsTargetCache: true, Truncated: true},
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkVPCERTB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "eni", DisplayName: "Network Interfaces", Checker: checkVPCEENI, NeedsTargetCache: false, Mirror: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkVPCEVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "alarm", DisplayName: "CloudWatch Alarms", Checker: checkVPCEAlarm, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkVPCELogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "r53", DisplayName: "Route 53 Zones", Checker: checkVPCER53, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("vpce")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
			{FieldPath: "SubnetIds", TargetType: "subnet"},
			{FieldPath: "NetworkInterfaceIds", TargetType: "eni"},
			{FieldPath: "Groups.GroupId", TargetType: "sg"},
			{FieldPath: "RouteTableIds", TargetType: "rtb"},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeVPCEUnrecognisedState, "<state>", "wave1", "AWS reports an endpoint state a9s does not recognise, so a9s cannot tell whether the service is reachable through it. Check it in the AWS console before relying on it."),
			{Code: CodeVPCEStatePendingAcceptance, Phrase: "pending acceptance", Severity: domain.SevWarn, Source: "wave1", Detail: "The endpoint is waiting for the service owner to accept the connection, so it carries no traffic and callers see timeouts. Ask the service's owner to accept the request.", States: []string{"pendingAcceptance"}, Class: catalog.LifecycleTransitional},
			{Code: CodeVPCEStatePending, Phrase: "pending", Severity: domain.SevWarn, Source: "wave1", Detail: "The endpoint is still being set up, so its interfaces or route entries are not in place and the service is not reachable through it yet. Wait for it to become available.", States: []string{"pending"}, Class: catalog.LifecycleTransitional},
			{Code: CodeVPCEStateDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The endpoint is being removed, and traffic that used it falls back to whatever other path exists — usually none, for a private-only service. Confirm nothing still depends on it.", States: []string{"deleting"}, Class: catalog.LifecycleTearingDown},
			{Code: CodeVPCEStateFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The endpoint could not be created, so the service it was meant to reach privately is unreachable from this VPC. Check the subnets, the security groups and the service name, then create it again.", States: []string{"failed"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeVPCEStateRejected, Phrase: "rejected", Severity: domain.SevBroken, Source: "wave1", Detail: "The service owner refused this connection, so the endpoint exists and carries nothing. Sort out access with the owning account before recreating it.", States: []string{"rejected"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeVPCEStateExpired, Phrase: "expired", Severity: domain.SevBroken, Source: "wave1", Detail: "The connection request was never answered and has lapsed, so the endpoint is dead and its traffic has nowhere to go. Delete it, and raise a new request once the service owner is ready to accept.", States: []string{"expired"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeVPCEStatePartial, Phrase: "partial", Severity: domain.SevBroken, Source: "wave1", Detail: "The endpoint works in only some of the Availability Zones it was created for, so traffic from the others fails while the endpoint itself looks present. Check which subnets are missing an interface, and whether the service is offered in those zones.", States: []string{"partial"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeVPCEStateDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: []string{"deleted"}, Class: catalog.LifecycleEnded},
		},
		Policy: &catalog.PolicyDecl{Kind: catalog.PolicyEndpoint, Noun: "endpoint", Subject: "endpoint", Public: CodeVPCEPolicyOpen, PublicSeverity: domain.SevWarn, Unread: CodeVPCEPolicyUnread, Source: "wave1"},
	},
	{
		Name:      "Transit Gateways",
		ShortName: "tgw",
		FieldKinds: map[string]domain.Kind{
			"auto_accept": domain.KindBool,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.TransitGateway]()},
		RefToID:       tgwRefToID,
		Aliases:       []string{"tgw", "transit-gateways", "transitgateways"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#TransitGateways:filter="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 28},
			{Key: "tgw_id", Title: "TGW ID", Width: 26},
			{Key: "state", Title: "Status", Width: 12},
			{Key: "att_status", Title: "Att Issues", Width: 10},
			{Key: "owner_id", Title: "Owner", Width: 14},
			{Key: "description", Title: "Description", Width: 30},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ec2types.TransitGatewayState](),
		NormalStates:   []string{string(ec2types.TransitGatewayStateAvailable)},
		UnknownState:   CodeTGWUnrecognisedState,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchTransitGatewaysPage(ctx, c.EC2, continuationToken)
		}),
		Wave2:                  IssueEnricher{Priority: 100, Signals: tgwSignals},
		IssueEnricherFieldKeys: signalFields(tgwSignals...),
		FieldKeys:              []string{"tgw_id", "name", "state", "owner_id", "description", "auto_accept"},
		Related: []domain.RelatedDef{
			{TargetType: "vpc", DisplayName: "VPCs", Checker: checkTGWVPC, NeedsTargetCache: false, Truncated: true, Mirror: true},
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkTGWRTB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "role", DisplayName: "IAM Role", Checker: checkTGWRole, NeedsTargetCache: false},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkTGWSubnet, NeedsTargetCache: false, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("tgw")},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeTGWUnrecognisedState, "<state>", "wave1", "AWS reports a transit gateway state a9s does not recognise, so a9s cannot tell whether it routes between its attachments. Check it in the AWS console before relying on it."),
			{Code: CodeTGWStatePending, Phrase: "pending", Severity: domain.SevWarn, Source: "wave1", Detail: "The gateway is still being created and does not route yet. Attachments created now stay pending until it comes up.", States: []string{"pending"}, Class: catalog.LifecycleTransitional},
			{Code: CodeTGWStateModifying, Phrase: "modifying", Severity: domain.SevWarn, Source: "wave1", Detail: "A configuration change is being applied. Routing across the gateway can be inconsistent until it settles.", States: []string{"modifying"}, Class: catalog.LifecycleTransitional},
			{Code: CodeTGWStateDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The gateway is being torn down. Every attachment on it goes away and any traffic still routed through it will stop.", States: []string{"deleting"}, Class: catalog.LifecycleTearingDown},
			{Code: CodeTGWStateDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: []string{"deleted"}, Class: catalog.LifecycleEnded},
			{Code: tgwCodeAttachmentFailed, Phrase: "attachment failed", Severity: domain.SevBroken, Source: "wave2", Detail: "The network behind this attachment has no path across the gateway. Failed attachments do not retry; delete and recreate the attachment."},
			{Code: tgwCodeAttachmentTransitional, Phrase: "attachment between states", Severity: domain.SevWarn, Source: "wave2", Detail: "The attachment is between states — being modified, rolled back, or waiting for the gateway owner to accept it — and traffic across it is not reliable until it settles. Pending acceptance is the one state that needs a person: the owning account has to approve it."},
			{Code: CodeTGWAutoAccept, Phrase: TGWAutoAcceptPhrase, Severity: domain.SevWarn, Source: "wave1", Detail: "Any account this gateway is shared with can attach a VPC to it without review, putting that VPC on your routed network the moment it asks. Turn auto-accept off and approve each attachment explicitly."},
		},
	},
	{
		Name:      "Network Interfaces",
		ShortName: "eni",
		FieldKinds: map[string]domain.Kind{
			"requester_managed": domain.KindBool,
			"type":              domain.KindEnum,
		},
		RowTypes:      []reflect.Type{reflect.TypeFor[ec2types.NetworkInterface]()},
		Aliases:       []string{"eni", "network-interfaces", "nis"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		LifecycleKey:  "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "ec2/home?region="+region+"#NetworkInterface:networkInterfaceId="+r.ID)
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 24},
			{Key: "eni_id", Title: "ENI ID", Width: 26},
			{Key: "status", Title: "Status", Width: 12},
			{Key: "type", Title: "Type", Width: 14},
			{Key: "vpc_id", Title: "VPC ID", Width: 24},
			{Key: "private_ip", Title: "Private IP", Width: 16},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ec2types.NetworkInterfaceStatus](),
		NormalStates:   []string{string(ec2types.NetworkInterfaceStatusAvailable), string(ec2types.NetworkInterfaceStatusAssociated), string(ec2types.NetworkInterfaceStatusInUse)},
		UnknownState:   CodeENIUnrecognisedStatus,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchNetworkInterfacesPage(ctx, c.EC2, continuationToken)
		}),
		FetchByIDs: fetchByIDsWithClients(func(ctx context.Context, c *ServiceClients, ids []string) ([]resource.Resource, error) {
			return FetchNetworkInterfacesByIDs(ctx, c.EC2, ids)
		}),
		FieldKeys: []string{"eni_id", "name", "status", "type", "vpc_id", "private_ip", "requester_managed", "description", "requester_id", "security_groups"},
		Related: []domain.RelatedDef{
			{TargetType: "ec2", DisplayName: "EC2 Instances", Checker: checkENIEC2, Mirror: true},
			{TargetType: "sg", DisplayName: "Security Groups", Checker: checkENISG, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "eip", DisplayName: "Elastic IPs", Checker: checkENIEIP, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkENIVPC, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "subnet", DisplayName: "Subnet", Checker: checkENISubnet, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "elb", DisplayName: "Load Balancers", Checker: checkENIELB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkENILambda, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "nat", DisplayName: "NAT Gateways", Checker: checkENINAT, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "vpce", DisplayName: "VPC Endpoints", Checker: checkENIVPCE, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("eni")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "VpcId", TargetType: "vpc"},
			{FieldPath: "SubnetId", TargetType: "subnet"},
			{FieldPath: "Groups.GroupId", TargetType: "sg"},
			{FieldPath: "Attachment.InstanceId", TargetType: "ec2"},
			{FieldPath: "Association.AllocationId", TargetType: "eip"},
			{FieldPath: "PrivateIpAddresses.Association.AllocationId", TargetType: "eip"},
		},
		Findings: []catalog.FindingDef{
			unrecognisedStateDef(CodeENIUnrecognisedStatus, "<status>", "wave1", "AWS reports a network interface status a9s does not recognise, so a9s cannot tell whether the interface carries traffic. Check it in the AWS console before relying on it."),
			{Code: CodeENIStateAttaching, Phrase: "attaching", Severity: domain.SevWarn, Source: "wave1", Detail: "The interface is still being attached, so the instance it belongs to does not have this network path yet. If it stays here, read the attachment's error: the usual causes are the interface and the instance being in different Availability Zones, the device index already in use, or the instance type having no room for another interface.", States: []string{"attaching"}, Class: catalog.LifecycleTransitional},
			{Code: CodeENIStateDetaching, Phrase: "detaching", Severity: domain.SevWarn, Source: "wave1", Detail: "The interface is being removed from its instance, so the addresses on it stop working there. Confirm nothing is still bound to those addresses.", States: []string{"detaching"}, Class: catalog.LifecycleTransitional},
			{Code: CodeENIStateAvailable, Phrase: "available", Severity: domain.SevWarn, Source: "wave1", Detail: "The interface is attached to nothing, which normally means the resource that owned it was deleted and left it behind; it holds addresses in the subnet and can block the subnet's deletion. Delete it once you have confirmed nothing is about to claim it.", AppliesInStates: []string{string(ec2types.NetworkInterfaceStatusAvailable)}},
		},
	},
	{
		Name:      "Transfer Family",
		ShortName: "transfer",
		FieldKinds: map[string]domain.Kind{
			"user_count": domain.KindCount,
		},
		RowTypes:       []reflect.Type{reflect.TypeFor[*transfertypes.DescribedServer](), reflect.TypeFor[*transfertypes.ListedServer]()},
		HumanizeFields: []string{"endpoint_type", "identity_provider_type", "domain", "status"},
		Aliases:        []string{"transfer", "sftp", "as2", "ftps"},
		Category:       "NETWORKING",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "transfer/home#/servers/"+r.ID)
		},
		Columns: []domain.Column{
			{Key: "server_id", Title: "Server Id", Width: 32},
			{Key: "status", Title: "Status", Width: 32},
			{Key: "domain", Title: "Domain", Width: 10},
			{Key: "endpoint_type", Title: "Endpoint", Width: 14},
			{Key: "identity_provider_type", Title: "Identity Provider", Width: 20},
			{Key: "user_count", Title: "Users", Width: 8},
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "transfer_agreements",
			Key:            "e",
			ContextKeys:    map[string]string{"server_id": "ID"},
			DisplayNameKey: "server_id",
		}},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[transfertypes.State](),
		NormalStates:   []string{string(transfertypes.StateOnline)},
		UnknownState:   transferCodeUnrecognised,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.Transfer} }),
		Fetcher:        fetcherWithClients(FetchTransferServersPage),
		Wave2:          IssueEnricher{Priority: 100, Signals: transferSignals},
		FieldKeys: []string{
			"server_id", "status", "domain", "endpoint_type",
			"identity_provider_type", "user_count", "arn", "degraded_finding",
		},
		Related: []domain.RelatedDef{
			{TargetType: "acm", DisplayName: "ACM Certificates", Checker: checkTransferACM, NeedsTargetCache: true, Truncated: true},
			{TargetType: "eip", DisplayName: "Elastic IPs", Checker: checkTransferEIP, NeedsTargetCache: true, Truncated: true},
			{TargetType: "lambda", DisplayName: "Lambda Functions", Checker: checkTransferLambda, NeedsTargetCache: true, Truncated: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkTransferLogs, NeedsTargetCache: true, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkTransferRole},
			{TargetType: "subnet", DisplayName: "Subnets", Checker: checkTransferSubnet, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkTransferVPC, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpce", DisplayName: "VPC Endpoints", Checker: checkTransferVPCE, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("transfer")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "LoggingRole", TargetType: "role"},
			{FieldPath: "Certificate", TargetType: "acm"},
			{FieldPath: "EndpointDetails.VpcId", TargetType: "vpc"},
			{FieldPath: "EndpointDetails.SubnetIds", TargetType: "subnet"},
			{FieldPath: "EndpointDetails.AddressAllocationIds", TargetType: "eip"},
			{FieldPath: "EndpointDetails.VpcEndpointId", TargetType: "vpce"},
			{FieldPath: "IdentityProviderDetails.Function", TargetType: "lambda"},
		},
		Findings: []catalog.FindingDef{
			{Code: transferCodeOffline, Phrase: "offline: not accepting transfers", Severity: domain.SevWarn, Source: "wave1", Detail: "The server is not accepting connections, so partners fail to connect rather than seeing an error they can act on. Start it if that was not deliberate, and tell the partners if it is going to stay down.", States: []string{string(transfertypes.StateOffline)}, Class: catalog.LifecyclePaused, SeverityDeviates: true},
			{Code: transferCodeStarting, Phrase: "starting", Severity: domain.SevWarn, Source: "wave1", Detail: "The server is coming up and is not answering yet, so a partner connecting now is refused. Wait for it to come online before rerunning a failed transfer.", States: []string{string(transfertypes.StateStarting)}, Class: catalog.LifecycleTransitional},
			{Code: transferCodeStopping, Phrase: "stopping", Severity: domain.SevWarn, Source: "wave1", Detail: "The server is draining and will stop accepting connections shortly, so in-flight transfers are finishing and new ones are not. Confirm nothing is scheduled into the window before it goes down.", States: []string{string(transfertypes.StateStopping)}, Class: catalog.LifecycleTransitional},
			{Code: transferCodeStartFailed, Phrase: "start failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The server could not come online, so every partner connecting to it is being refused and any transfer schedule behind it has stopped. Check the endpoint's VPC and address configuration and its identity provider, then start it again.", States: []string{string(transfertypes.StateStartFailed)}, Class: catalog.LifecycleFailedLive},
			{Code: transferCodeStopFailed, Phrase: "stop failed", Severity: domain.SevWarn, Source: "wave1", Detail: "The stop did not take, so the server may still be accepting connections while its state says otherwise, and anything relying on it being down is wrong. Try the stop again and confirm the state before assuming it is off.", States: []string{string(transfertypes.StateStopFailed)}, Class: catalog.LifecycleFailedLive, SeverityDeviates: true},
			unrecognisedStateDef(transferCodeUnrecognised, "<state>", "wave1", "AWS Transfer Family reports a server state a9s does not recognise, so a9s cannot tell whether the server accepts partner connections. Check it in the Transfer Family console before relying on it."),
			{Code: transferCodeLegacyPolicy, Phrase: "legacy security policy", Severity: domain.SevWarn, Source: "wave2", Detail: "The server's security policy still offers key exchanges, message checks or TLS cipher suites that are no longer safe, so a client can settle on one that does not protect the session. Move the server to a current security policy."},
			{Code: transferCodeNoLogging, Phrase: "no activity logging", Severity: domain.SevWarn, Source: "wave1", Detail: "The server records nothing about who connected or what moved, so a disputed or missing transfer cannot be reconstructed afterwards. Attach a logging role or configure a structured log destination."},
			DetailsDeniedFindingDef("transfer", "Reading this server was denied, so its endpoint, logging and identity-provider settings are unjudged rather than clean. Grant the role you browse with permission to describe the server, then refresh."),
			DetailsUnavailableFindingDef("transfer"),
		},
	},
	{
		Name:          "VPC Peering",
		ShortName:     "vpc-peer",
		RowTypes:      []reflect.Type{reflect.TypeFor[*ec2types.VpcPeeringConnection]()},
		ReplayKeys:    map[string]string{"Status.Code": "status"},
		Aliases:       []string{"vpc-peer", "pcx", "peering"},
		Category:      "NETWORKING",
		CloudTrailKey: "ResourceName:ID",
		LifecycleKey:  "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "vpc/home?region="+region+"#PeeringConnectionDetails:VpcPeeringConnectionId="+r.ID)
		},
		FieldKinds: map[string]domain.Kind{
			"expires": domain.KindTime,
		},
		Columns: []domain.Column{
			{Key: "pcx_id", Title: "Pcx Id", Width: 24},
			{Key: "status", Title: "Status", Width: 34},
			{Key: "requester_vpc", Title: "Requester VPC", Width: 22},
			{Key: "requester_owner", Title: "Requester Owner", Width: 14},
			{Key: "accepter_vpc", Title: "Accepter VPC", Width: 22},
			{Key: "accepter_owner", Title: "Accepter Owner", Width: 14},
			{Key: "expires", Title: "Expires", Width: 17},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      enumValues[ec2types.VpcPeeringConnectionStateReasonCode](),
		NormalStates:   []string{string(ec2types.VpcPeeringConnectionStateReasonCodeActive)},
		UnknownState:   vpcPeerCodeUnrecognised,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.EC2} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchVpcPeeringConnectionsPage(ctx, c.EC2, continuationToken)
		}),
		Wave2:     IssueEnricher{Priority: 100, Reads: []string{"rtb"}, Signals: vpcPeerSignals},
		FieldKeys: []string{"pcx_id", "status", "requester_vpc", "requester_owner", "accepter_vpc", "accepter_owner", "expires"},
		Related: []domain.RelatedDef{
			{TargetType: "rtb", DisplayName: "Route Tables", Checker: checkVpcPeerRTB, NeedsTargetCache: true, Truncated: true},
			{TargetType: "vpc", DisplayName: "VPC", Checker: checkVpcPeerVPC, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("vpc-peer")},
		},
		Findings: []catalog.FindingDef{
			{Code: vpcPeerCodeProvisioning, Phrase: "provisioning", Severity: domain.SevWarn, Source: "wave1", Detail: "The connection is being set up and does not carry traffic yet. Wait for it to become active, then add routes on both sides before expecting anything to cross.", States: []string{"provisioning"}, Class: catalog.LifecycleTransitional},
			{Code: vpcPeerCodeInitiating, Phrase: "initiating", Severity: domain.SevWarn, Source: "wave1", Detail: "AWS is still initiating the request and has not moved it to pending acceptance, so the accepter cannot accept it yet and nothing crosses between the two VPCs. Wait for it to reach pending acceptance; if it moves to failed instead, its status message says why.", States: []string{"initiating-request"}, Class: catalog.LifecycleTransitional},
			{Code: vpcPeerCodePendingAcceptance, Phrase: "pending acceptance: expires in <N>d", Severity: domain.SevWarn, Source: "wave1", Detail: "The peer has not accepted this request yet, and AWS expires it a week after creation; the countdown is in the status and the date is listed below. Ask the accepter to approve it.", States: []string{"pending-acceptance"}, Class: catalog.LifecycleTransitional},
			{Code: vpcPeerCodeExpired, Phrase: "expired: never accepted", Severity: domain.SevWarn, Source: "wave1", Detail: "The peering request was not accepted within a week and has lapsed, so no traffic crosses and the connection cannot be accepted now. AWS keeps the expired record listed for a time on its own; the next step is a new request once the other account is ready to accept.", States: []string{"expired"}, Class: catalog.LifecycleEnded, SeverityDeviates: true},
			{Code: vpcPeerCodeRejected, Phrase: "rejected", Severity: domain.SevBroken, Source: "wave1", Detail: "The accepter rejected this peering request, so nothing routes across it. AWS keeps the rejected record listed for a time on its own; the next step is a new request once the other side agrees.", States: []string{"rejected"}, Class: catalog.LifecycleEnded, SeverityDeviates: true},
			{Code: vpcPeerCodeFailed, Phrase: "failed", Severity: domain.SevBroken, Source: "wave1", Detail: "The peering connection failed to establish and will not recover on its own; the status message is listed below. AWS keeps the failed record listed for a time on its own; the next step is a new request once the cause in the status message is fixed.", States: []string{"failed"}, Class: catalog.LifecycleEnded, SeverityDeviates: true},
			{Code: vpcPeerCodeDeleting, Phrase: "deleting", Severity: domain.SevWarn, Source: "wave1", Detail: "The connection is being torn down, and when it goes, traffic between the two VPCs stops and every route pointing at it becomes a silent drop. Remove those routes, or recreate the peering if this was not intended.", States: []string{"deleting"}, Class: catalog.LifecycleTearingDown},
			{Code: vpcPeerCodeDeleted, Phrase: "deleted", Severity: domain.SevDim, Source: "wave1", States: []string{"deleted"}, Class: catalog.LifecycleEnded},
			unrecognisedStateDef(vpcPeerCodeUnrecognised, "<status>", "wave1", "AWS reports a peering connection status a9s does not recognise, so a9s cannot tell whether traffic crosses it. Check the connection in the AWS console before relying on it."),
			{Code: vpcPeerCodeCidrOverlap, Phrase: "CIDR overlap with peer", Severity: domain.SevWarn, Source: "wave1", Detail: "The requester and accepter VPCs have overlapping address ranges, so routes into the overlap are blackholed; the range is listed below. Re-address one side, or peer a VPC that does not overlap.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: vpcPeerCodeNoLocalRoute, Phrase: "no local route to peer", Severity: domain.SevWarn, Source: "wave2", Detail: "The connection is active but no loaded route table sends anything to it, so it carries no traffic and looks connected while behaving as if it were not. Add a route to the peer's address range in the route tables of the subnets that need it.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
			{Code: vpcPeerCodeRouteBlackholed, Phrase: "route to peer blackholed", Severity: domain.SevWarn, Source: "wave2", Detail: "A route points at this connection and its state is blackhole, so packets matching it are dropped silently, which reads as a firewall problem from the instance's side. Repoint the route at a live target or remove it.", AppliesIn: []catalog.LifecycleClass{catalog.LifecycleNormal}},
		},
	},
}

var networkingChildTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:      "ELB Listeners",
		ShortName: "elb_listeners",
		FieldKinds: map[string]domain.Kind{
			"port": domain.KindCount,
		},
		RowTypes: []reflect.Type{reflect.TypeFor[elbv2types.Listener]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			if r.ID == "" {
				return ""
			}
			return consolelink.Regional(region, "ec2/home?region="+region+"#ELBListenerV2:listenerArn="+r.ID)
		},
		Columns: resource.ELBListenerColumns(),
		Color:   colorAnyFindingOrHealthy,
		FieldKeys: []string{
			"port", "protocol", "default_action_type", "default_action_target",
			"ssl_policy", "certificate_short", "listener_display",
		},
		Children: []domain.ChildViewDef{{
			ChildType:      "elb_listener_rules",
			Key:            "enter",
			ContextKeys:    map[string]string{"listener_arn": "ID"},
			DisplayNameKey: "listener_display",
		}},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchELBListeners(ctx, c.ELBv2, parentCtx, continuationToken)
		}),
		Findings: []catalog.FindingDef{
			{Code: CodeELBListenerNoCertificate, Phrase: "no certificate configured", Severity: domain.SevBroken, Source: "wave1", Detail: "The listener terminates TLS but has no certificate attached, so every handshake against it fails and the service behind it is unreachable on that port. Attach a certificate from Certificate Manager to the listener."},
		},
	},
	{
		Name:      "Listener Rules",
		ShortName: "elb_listener_rules",
		RowTypes:  []reflect.Type{reflect.TypeFor[elbv2types.Rule]()},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			if r.ID == "" {
				return ""
			}
			return consolelink.Regional(region, "ec2/home?region="+region+"#ListenerRuleDetails:ruleArn="+r.ID)
		},
		Columns:   resource.ELBListenerRuleColumns(),
		CopyField: "conditions_summary",
		FieldKeys: []string{
			"priority", "conditions_summary", "action_type", "action_target", "is_default",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchELBListenerRules(ctx, c.ELBv2, parentCtx, continuationToken)
		}),
	},
	{
		Name:      "Target Health",
		ShortName: "tg_health",
		FieldKinds: map[string]domain.Kind{
			"port": domain.KindCount,
		},
		RowTypes: []reflect.Type{reflect.TypeFor[elbv2types.TargetHealthDescription]()},
		ReplayKeys: map[string]string{
			"Target.Id": "target_id", "Target.Port": "port", "Target.AvailabilityZone": "az",
			"TargetHealth.State": "health", "TargetHealth.Reason": "reason", "TargetHealth.Description": "description",
		},
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			arn := r.Fields["target_group_arn"]
			if arn == "" {
				return ""
			}
			return consolelink.Regional(region, "ec2/home?region="+region+"#TargetGroup:targetGroupArn="+arn)
		},
		Columns:      resource.TargetHealthColumns(),
		Color:        colorAnyFindingOrHealthy,
		LifecycleKey: "health",
		StateEnum:    enumValues[elbv2types.TargetHealthStateEnum](),
		NormalStates: stateValues(elbv2types.TargetHealthStateEnumHealthy),
		UnknownState: CodeTGHealthUnrecognised,
		FieldKeys:    []string{"target_id", "port", "az", "health", "reason", "description", "target_group_arn"},
		Findings: []catalog.FindingDef{
			{Code: CodeTGHealthUnhealthy, Phrase: "unhealthy", Severity: domain.SevBroken, Source: "wave1", Detail: "This target is failing the group's health check, so the load balancer stops sending it requests while other targets are still passing. If every target in the group is failing, the load balancer routes to all of them rather than serving nothing, so a whole group in this state is already taking traffic it cannot serve. Fix the reported reason, or the check's path, port and matcher if the target is actually well.", States: stateValues(elbv2types.TargetHealthStateEnumUnhealthy, elbv2types.TargetHealthStateEnumUnhealthyDraining), Class: catalog.LifecycleFailedLive},
			{Code: CodeTGHealthUnavailable, Phrase: "target unavailable", Severity: domain.SevDim, Source: "wave1", States: stateValues(elbv2types.TargetHealthStateEnumUnavailable), Class: catalog.LifecyclePaused},
			{Code: CodeTGHealthDraining, Phrase: "draining", Severity: domain.SevWarn, Source: "wave1", Detail: "The target is deregistering and finishing the requests it already holds. It stops receiving new ones and leaves the group when the deregistration delay elapses.", States: stateValues(elbv2types.TargetHealthStateEnumDraining), Class: catalog.LifecycleTearingDown},
			{Code: CodeTGHealthInitial, Phrase: "initial health check pending", Severity: domain.SevWarn, Source: "wave1", Detail: "The load balancer is still running the first health checks on this target, so it takes no requests until enough of them pass. A target that stays here is failing them; read the reason once it turns unhealthy.", States: stateValues(elbv2types.TargetHealthStateEnumInitial), Class: catalog.LifecycleTransitional},
			{Code: CodeTGHealthUnused, Phrase: "not in use", Severity: domain.SevDim, Source: "wave1", States: stateValues(elbv2types.TargetHealthStateEnumUnused), Class: catalog.LifecyclePaused},
			unrecognisedStateDef(CodeTGHealthUnrecognised, "<state>", "wave1", "Elastic Load Balancing reports a target health state a9s does not recognise, so a9s cannot tell whether this target takes traffic. Check the target in the EC2 console before relying on it."),
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchTargetHealth(ctx, c.ELBv2, parentCtx["target_group_arn"], continuationToken)
		}),
	},
	{
		Name:         "Agreements",
		ShortName:    "transfer_agreements",
		RowTypes:     []reflect.Type{reflect.TypeFor[*transfertypes.DescribedAgreement](), reflect.TypeFor[*transfertypes.ListedAgreement]()},
		LifecycleKey: "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			sid := r.Fields["server_id"]
			if sid == "" {
				return ""
			}
			return consolelink.Regional(region, "transfer/home#/servers/"+sid)
		},
		Columns: []domain.Column{
			{Key: "agreement_id", Title: "Agreement Id", Width: 24},
			{Key: "description", Title: "Description", Width: 32},
			{Key: "status", Title: "Status", Width: 24},
			{Key: "local_profile", Title: "Local Profile", Width: 16},
			{Key: "partner_profile", Title: "Partner Profile", Width: 16},
			{Key: "base_directory", Title: "Base Directory", Width: 30},
		},
		Color:        colorAnyFindingOrHealthy,
		StateEnum:    enumValues[transfertypes.AgreementStatusType](),
		NormalStates: stateValues(transfertypes.AgreementStatusTypeActive),
		UnknownState: transferCodeAgreementUnrecognised,
		FieldKeys: []string{
			"agreement_id", "description", "status", "local_profile", "partner_profile", "base_directory", "server_id",
		},
		ChildFetcher: childFetcherWithClients(func(ctx context.Context, c *ServiceClients, parentCtx resource.ParentContext, continuationToken string) (resource.FetchResult, error) {
			return FetchTransferAgreements(ctx, c.Transfer, parentCtx["server_id"], continuationToken)
		}),
		DetailEnrich: enrichTransferAgreement,
		Findings: []catalog.FindingDef{
			{Code: transferCodeAgreementInactive, Phrase: "inactive: partner traffic rejected", Severity: domain.SevWarn, Source: "wave1", Detail: "The agreement is inactive, so traffic from this partner is rejected while the server itself is healthy and everything else about the configuration looks correct. Activate it, or tell the partner it is deliberate.", States: stateValues(transfertypes.AgreementStatusTypeInactive), Class: catalog.LifecyclePaused, SeverityDeviates: true},
			unrecognisedStateDef(transferCodeAgreementUnrecognised, "<status>", "wave1", "Transfer Family reports an agreement status a9s does not recognise, so a9s cannot tell whether this partner's traffic is accepted. Check the agreement in the Transfer Family console before relying on it."),
			{Code: transferCodeCertExpired, Phrase: "expired", Severity: domain.SevBroken, Source: "wave1", Detail: "The certificate has expired, so partner connections that present or verify it now fail. Import a renewed certificate and point the profile at it."},
			{Code: transferCodeCertExpiring, Phrase: "expires in <N>d", Severity: domain.SevWarn, Source: "wave1", Detail: "The certificate expires soon; once it does, partner connections that present or verify it will fail. Import a renewed certificate before the inactive date."},
			DetailsDeniedFindingDef("transfer_agreements", "Reading this agreement was denied, so its base directory, access role and signing settings are unjudged rather than clean. Grant the role you browse with permission to describe the agreement, then refresh."),
			DetailsUnavailableFindingDef("transfer_agreements"),
		},
	},
}
