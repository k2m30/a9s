// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
)

// ELBv2DescribeLoadBalancersAPI defines the interface for the ELBv2 DescribeLoadBalancers operation.
type ELBv2DescribeLoadBalancersAPI interface {
	DescribeLoadBalancers(ctx context.Context, params *elbv2.DescribeLoadBalancersInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeLoadBalancersOutput, error)
}

// ELBv2DescribeTargetGroupsAPI defines the interface for the ELBv2 DescribeTargetGroups operation.
type ELBv2DescribeTargetGroupsAPI interface {
	DescribeTargetGroups(ctx context.Context, params *elbv2.DescribeTargetGroupsInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeTargetGroupsOutput, error)
}

// ELBv2DescribeTargetHealthAPI defines the interface for the ELBv2 DescribeTargetHealth operation.
type ELBv2DescribeTargetHealthAPI interface {
	DescribeTargetHealth(ctx context.Context, params *elbv2.DescribeTargetHealthInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeTargetHealthOutput, error)
}

// ELBv2DescribeListenersAPI defines the interface for the ELBv2 DescribeListeners operation.
type ELBv2DescribeListenersAPI interface {
	DescribeListeners(ctx context.Context, params *elbv2.DescribeListenersInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeListenersOutput, error)
}

// ELBv2DescribeListenerCertificatesAPI defines the interface for the ELBv2
// DescribeListenerCertificates operation, which answers for the SNI
// certificates of an HTTPS or TLS listener beside its default one.
type ELBv2DescribeListenerCertificatesAPI interface {
	DescribeListenerCertificates(ctx context.Context, params *elbv2.DescribeListenerCertificatesInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeListenerCertificatesOutput, error)
}

// ELBv2DescribeSSLPoliciesAPI defines the interface for the ELBv2
// DescribeSSLPolicies operation, which states the protocols each security
// policy negotiates. Standalone rather than part of the aggregate: the elb
// enricher type-asserts for it, and a partial client that lacks it reads no
// policy instead of panicking on an inherited nil method.
type ELBv2DescribeSSLPoliciesAPI interface {
	DescribeSSLPolicies(ctx context.Context, params *elbv2.DescribeSSLPoliciesInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeSSLPoliciesOutput, error)
}

// ELBv2DescribeRulesAPI defines the interface for the ELBv2 DescribeRules operation.
type ELBv2DescribeRulesAPI interface {
	DescribeRules(ctx context.Context, params *elbv2.DescribeRulesInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeRulesOutput, error)
}

// ELBv2DescribeLoadBalancerAttributesAPI defines the interface for the ELBv2
// DescribeLoadBalancerAttributes operation.
// Used by EnrichELBAttributes (Wave 2 enrichment).
type ELBv2DescribeLoadBalancerAttributesAPI interface {
	DescribeLoadBalancerAttributes(ctx context.Context, params *elbv2.DescribeLoadBalancerAttributesInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeLoadBalancerAttributesOutput, error)
}

// ELBv2DescribeTargetGroupAttributesAPI defines the interface for the ELBv2
// DescribeTargetGroupAttributes operation. Standalone like
// ELBv2DescribeSSLPoliciesAPI: the tg detail type-asserts for it.
type ELBv2DescribeTargetGroupAttributesAPI interface {
	DescribeTargetGroupAttributes(ctx context.Context, params *elbv2.DescribeTargetGroupAttributesInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeTargetGroupAttributesOutput, error)
}

// ELBv2DescribeTagsAPI lists tags on one or more ELB/TG/listener/rule ARNs.
type ELBv2DescribeTagsAPI interface {
	DescribeTags(ctx context.Context, params *elbv2.DescribeTagsInput, optFns ...func(*elbv2.Options)) (*elbv2.DescribeTagsOutput, error)
}

// ELBv2API is the aggregate interface covering all ELBv2 operations used by a9s fetchers.
// *elbv2.Client structurally satisfies this interface.
type ELBv2API interface {
	ELBv2DescribeLoadBalancersAPI
	ELBv2DescribeTargetGroupsAPI
	ELBv2DescribeTargetHealthAPI
	ELBv2DescribeListenersAPI
	ELBv2DescribeRulesAPI
	ELBv2DescribeLoadBalancerAttributesAPI // Wave 2 enrichment
}
