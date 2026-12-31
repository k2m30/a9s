// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// VPCEnriched wraps ec2types.Vpc with the two attributes that decide whether a
// private DNS name resolves in it.
type VPCEnriched struct {
	ec2types.Vpc
	EnableDnsSupport   *bool `json:"EnableDnsSupport,omitempty" yaml:"EnableDnsSupport,omitempty"`
	EnableDnsHostnames *bool `json:"EnableDnsHostnames,omitempty" yaml:"EnableDnsHostnames,omitempty"`
}

func enrichVPC(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[VPCEnriched]{
		id: func(v VPCEnriched, _ resource.Resource) (string, error) {
			return firstID("VPC has no ID", v.VpcId)
		},
		reads: []detailRead[VPCEnriched]{
			vpcAttributeRead("EnableDnsSupport", ec2types.VpcAttributeNameEnableDnsSupport,
				func(v *VPCEnriched, out *ec2.DescribeVpcAttributeOutput) {
					if out.EnableDnsSupport != nil {
						v.EnableDnsSupport = out.EnableDnsSupport.Value
					}
				}),
			vpcAttributeRead("EnableDnsHostnames", ec2types.VpcAttributeNameEnableDnsHostnames,
				func(v *VPCEnriched, out *ec2.DescribeVpcAttributeOutput) {
					if out.EnableDnsHostnames != nil {
						v.EnableDnsHostnames = out.EnableDnsHostnames.Value
					}
				}),
		},
	})
}

// vpcAttributeRead reads one attribute: DescribeVpcAttribute takes one a call.
func vpcAttributeRead(member string, attr ec2types.VpcAttributeName, take func(*VPCEnriched, *ec2.DescribeVpcAttributeOutput)) detailRead[VPCEnriched] {
	return detailRead[VPCEnriched]{
		op: "DescribeVpcAttribute", members: []string{member},
		read: readWith(func(c *ServiceClients) any { return c.EC2 }, func(ctx context.Context, api EC2DescribeVpcAttributeAPI, id string, v *VPCEnriched) error {
			out, err := api.DescribeVpcAttribute(ctx, &ec2.DescribeVpcAttributeInput{VpcId: &id, Attribute: attr})
			if err == nil {
				take(v, out)
			}
			return err
		}),
	}
}
