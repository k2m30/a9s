// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbv2types "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// ELBFake implements the ELBv2 interfaces against fixture data.
type ELBFake struct {
	fix *fixtures.ELBFixtures
}

// NewELB constructs an ELBFake backed by fixture data.
func NewELB() *ELBFake {
	return &ELBFake{fix: fixtures.NewELBFixtures()}
}

func (f *ELBFake) DescribeLoadBalancers(_ context.Context, _ *elbv2.DescribeLoadBalancersInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeLoadBalancersOutput, error) {
	return &elbv2.DescribeLoadBalancersOutput{LoadBalancers: f.fix.LoadBalancers}, nil
}

func (f *ELBFake) DescribeTargetGroups(_ context.Context, _ *elbv2.DescribeTargetGroupsInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeTargetGroupsOutput, error) {
	return &elbv2.DescribeTargetGroupsOutput{TargetGroups: f.fix.TargetGroups}, nil
}

func (f *ELBFake) DescribeTargetHealth(_ context.Context, input *elbv2.DescribeTargetHealthInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeTargetHealthOutput, error) {
	if input.TargetGroupArn == nil {
		return &elbv2.DescribeTargetHealthOutput{}, nil
	}
	if err := validateARN(*input.TargetGroupArn); err != nil {
		return nil, err
	}
	// Only error if the target group itself does not exist. A TG with no
	// registered targets legitimately returns an empty health list on the
	// real AWS API, not an error.
	if !f.hasTargetGroup(*input.TargetGroupArn) {
		return nil, fmt.Errorf("target group %q not found", *input.TargetGroupArn)
	}
	health := f.fix.TargetHealth[*input.TargetGroupArn]
	return &elbv2.DescribeTargetHealthOutput{TargetHealthDescriptions: health}, nil
}

func (f *ELBFake) hasTargetGroup(arn string) bool {
	for _, tg := range f.fix.TargetGroups {
		if tg.TargetGroupArn != nil && *tg.TargetGroupArn == arn {
			return true
		}
	}
	return false
}

// DescribeSSLPolicies answers the predefined security policies with the
// protocols AWS states for each, narrowed to Names when the request gives them.
func (f *ELBFake) DescribeSSLPolicies(_ context.Context, input *elbv2.DescribeSSLPoliciesInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeSSLPoliciesOutput, error) {
	if len(input.Names) == 0 {
		return &elbv2.DescribeSSLPoliciesOutput{SslPolicies: fixtures.ELBSSLPolicies}, nil
	}
	var out []elbv2types.SslPolicy
	for _, p := range fixtures.ELBSSLPolicies {
		if slices.Contains(input.Names, aws.ToString(p.Name)) {
			out = append(out, p)
		}
	}
	return &elbv2.DescribeSSLPoliciesOutput{SslPolicies: out}, nil
}

func (f *ELBFake) DescribeListeners(_ context.Context, input *elbv2.DescribeListenersInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeListenersOutput, error) {
	if input.LoadBalancerArn == nil {
		var all []elbv2types.Listener
		for _, ls := range f.fix.Listeners {
			all = append(all, ls...)
		}
		return &elbv2.DescribeListenersOutput{Listeners: all}, nil
	}
	if err := validateARN(*input.LoadBalancerArn); err != nil {
		return nil, err
	}
	listeners, ok := f.fix.Listeners[*input.LoadBalancerArn]
	if !ok {
		return &elbv2.DescribeListenersOutput{}, nil
	}
	return &elbv2.DescribeListenersOutput{Listeners: listeners}, nil
}

// DescribeListenerCertificates answers with the listener's default
// certificate and the certificates it serves by SNI, which is what the real
// API returns for an HTTPS or TLS listener.
func (f *ELBFake) DescribeListenerCertificates(_ context.Context, input *elbv2.DescribeListenerCertificatesInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeListenerCertificatesOutput, error) {
	if input.ListenerArn == nil {
		return nil, fmt.Errorf("DescribeListenerCertificates: listener ARN is required")
	}
	if err := validateARN(*input.ListenerArn); err != nil {
		return nil, err
	}
	var certs []elbv2types.Certificate
	for _, listeners := range f.fix.Listeners {
		for _, ls := range listeners {
			if aws.ToString(ls.ListenerArn) != *input.ListenerArn {
				continue
			}
			for _, cert := range ls.Certificates {
				certs = append(certs, elbv2types.Certificate{CertificateArn: cert.CertificateArn, IsDefault: aws.Bool(true)})
			}
		}
	}
	for _, arn := range f.fix.ListenerSNICerts[*input.ListenerArn] {
		certs = append(certs, elbv2types.Certificate{CertificateArn: aws.String(arn), IsDefault: aws.Bool(false)})
	}
	return &elbv2.DescribeListenerCertificatesOutput{Certificates: certs}, nil
}

func (f *ELBFake) DescribeRules(_ context.Context, input *elbv2.DescribeRulesInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeRulesOutput, error) {
	if input.ListenerArn == nil {
		return &elbv2.DescribeRulesOutput{}, nil
	}
	if err := validateARN(*input.ListenerArn); err != nil {
		return nil, err
	}
	rules, ok := f.fix.Rules[*input.ListenerArn]
	if !ok {
		return nil, fmt.Errorf("listener %q not found", *input.ListenerArn)
	}
	return &elbv2.DescribeRulesOutput{Rules: rules}, nil
}

// DescribeLoadBalancerAttributes returns the access-log S3 destination for
// known demo load balancers, backing the elb→s3 related-panel pivot
// (checkELBS3). Returns an empty attribute set for everything else so Wave 2
// enrichment produces no findings for those load balancers in demo mode.
func (f *ELBFake) DescribeLoadBalancerAttributes(_ context.Context, input *elbv2.DescribeLoadBalancerAttributesInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeLoadBalancerAttributesOutput, error) {
	if input == nil || input.LoadBalancerArn == nil {
		return &elbv2.DescribeLoadBalancerAttributesOutput{}, nil
	}
	if !f.hasLoadBalancer(*input.LoadBalancerArn) {
		return nil, &elbv2types.LoadBalancerNotFoundException{
			Message: notFoundMessage("Load balancer", *input.LoadBalancerArn),
		}
	}
	return &elbv2.DescribeLoadBalancerAttributesOutput{
		Attributes: f.fix.LoadBalancerAttributes[*input.LoadBalancerArn],
	}, nil
}

// DescribeTargetGroupAttributes returns the fixture's attributes of the target
// group; one it does not model has AWS's defaults.
func (f *ELBFake) DescribeTargetGroupAttributes(_ context.Context, input *elbv2.DescribeTargetGroupAttributesInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeTargetGroupAttributesOutput, error) {
	arn := aws.ToString(input.TargetGroupArn)
	if !slices.ContainsFunc(f.fix.TargetGroups, func(g elbv2types.TargetGroup) bool { return aws.ToString(g.TargetGroupArn) == arn }) {
		return nil, &elbv2types.TargetGroupNotFoundException{Message: notFoundMessage("Target group", arn)}
	}
	if attrs, ok := f.fix.TargetGroupAttributes[arn]; ok {
		return &elbv2.DescribeTargetGroupAttributesOutput{Attributes: attrs}, nil
	}
	return &elbv2.DescribeTargetGroupAttributesOutput{Attributes: fixtures.TargetGroupDefaults("300", "0", "false")}, nil
}

// DescribeTags returns resource tags for known demo ELB/TG ARNs, backing the
// elb→cfn and tg→cfn related-panel pivots (checkELBCFN / checkTGCFN).
func (f *ELBFake) DescribeTags(_ context.Context, input *elbv2.DescribeTagsInput, _ ...func(*elbv2.Options)) (*elbv2.DescribeTagsOutput, error) {
	if input == nil {
		return &elbv2.DescribeTagsOutput{}, nil
	}
	var descriptions []elbv2types.TagDescription
	for _, arn := range input.ResourceArns {
		if err := validateARN(arn); err != nil {
			return nil, err
		}
		tags, ok := f.fix.ResourceTags[arn]
		if !ok {
			continue
		}
		a := arn
		descriptions = append(descriptions, elbv2types.TagDescription{ResourceArn: &a, Tags: tags})
	}
	return &elbv2.DescribeTagsOutput{TagDescriptions: descriptions}, nil
}

// hasLoadBalancer reports whether the fixtures register this load balancer ARN.
func (f *ELBFake) hasLoadBalancer(arn string) bool {
	return slices.ContainsFunc(f.fix.LoadBalancers, func(lb elbv2types.LoadBalancer) bool {
		return aws.ToString(lb.LoadBalancerArn) == arn
	})
}
