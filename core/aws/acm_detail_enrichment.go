// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// CertificateEnriched wraps acmtypes.CertificateSummary with what says why a
// certificate is not issued or not renewed.
type CertificateEnriched struct {
	acmtypes.CertificateSummary
	DomainValidationOptions []acmtypes.DomainValidation `json:"DomainValidationOptions,omitempty" yaml:"DomainValidationOptions,omitempty"`
	FailureReason           acmtypes.FailureReason      `json:"FailureReason,omitempty" yaml:"FailureReason,omitempty"`
	RenewalSummary          *acmtypes.RenewalSummary    `json:"RenewalSummary,omitempty" yaml:"RenewalSummary,omitempty"`
}

func enrichACM(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[CertificateEnriched]{
		id: func(c CertificateEnriched, _ resource.Resource) (string, error) {
			return firstID("certificate has no ARN", c.CertificateArn)
		},
		reads: []detailRead[CertificateEnriched]{{
			op: "DescribeCertificate", members: []string{"DomainValidationOptions", "FailureReason", "RenewalSummary"},
			read: readWith(func(c *ServiceClients) any { return c.ACM }, func(ctx context.Context, api ACMDescribeCertificateAPI, id string, c *CertificateEnriched) error {
				out, err := api.DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: &id})
				if err == nil && out.Certificate != nil {
					d := out.Certificate
					c.DomainValidationOptions, c.FailureReason, c.RenewalSummary = d.DomainValidationOptions, d.FailureReason, d.RenewalSummary
				}
				return err
			}),
		}},
	})
}
