// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// ACMFake implements aws.ACMAPI against fixture data loaded at construction time.
type ACMFake struct {
	fix *fixtures.ACMFixtures
}

// NewACM constructs an ACMFake backed by fixture data from the fixtures package.
func NewACM() *ACMFake {
	return &ACMFake{fix: fixtures.NewACMFixtures()}
}

func (f *ACMFake) ListCertificates(_ context.Context, in *acm.ListCertificatesInput, _ ...func(*acm.Options)) (*acm.ListCertificatesOutput, error) {
	// As AWS does, an unnamed origin answers AWS_MANAGED and CUSTOMER_PROVIDED
	// only, leaving out ACME-issued certificates.
	origins := in.CertificateKeyPairOrigins
	if len(origins) == 0 {
		origins = []acmtypes.CertificateKeyPairOrigin{acmtypes.CertificateKeyPairOriginAwsManaged, acmtypes.CertificateKeyPairOriginCustomerProvided}
	}
	var certs []acmtypes.CertificateSummary
	for _, c := range f.fix.Certificates {
		if slices.Contains(origins, c.CertificateKeyPairOrigin) {
			certs = append(certs, c)
		}
	}
	return &acm.ListCertificatesOutput{CertificateSummaryList: certs}, nil
}

// DescribeCertificate returns a CertificateDetail derived from the matching
// CertificateSummary fixture (Status, NotAfter — required for
// EnrichACMCertificate's expiry/orphan Wave-2 issue checks) plus InUseBy +
// DomainValidationOptions for known demo certs so the acm:elb / acm:apigw /
// acm:r53 related-panel checkers (which call this API directly) resolve real
// certificate users. ARN validation is enforced so
// that callers passing a bare certificate name are caught early.
func (f *ACMFake) DescribeCertificate(_ context.Context, input *acm.DescribeCertificateInput, _ ...func(*acm.Options)) (*acm.DescribeCertificateOutput, error) {
	if input == nil || input.CertificateArn == nil {
		return &acm.DescribeCertificateOutput{}, nil
	}
	certARN := *input.CertificateArn
	if err := validateARN(certARN); err != nil {
		return nil, err
	}
	if !f.hasCertificate(certARN) {
		return nil, &acmtypes.ResourceNotFoundException{Message: notFoundMessage("Certificate", certARN)}
	}
	detail := &acmtypes.CertificateDetail{CertificateArn: &certARN}
	for _, summary := range f.fix.Certificates {
		if summary.CertificateArn == nil || *summary.CertificateArn != certARN {
			continue
		}
		detail.Status = summary.Status
		detail.NotAfter = summary.NotAfter
		detail.NotBefore = summary.NotBefore
		detail.DomainName = summary.DomainName
		detail.Type = summary.Type
		detail.KeyAlgorithm = summary.KeyAlgorithm
		detail.SubjectAlternativeNames = summary.SubjectAlternativeNameSummaries
		break
	}
	detail.InUseBy = f.fix.InUseBy[certARN]
	detail.DomainValidationOptions = f.fix.DomainValidationOptions[certARN]
	detail.FailureReason = f.fix.FailureReasons[certARN]
	detail.RenewalSummary = f.fix.RenewalSummaries[certARN]
	return &acm.DescribeCertificateOutput{Certificate: detail}, nil
}

// hasCertificate reports whether the fixtures register this certificate ARN.
func (f *ACMFake) hasCertificate(arn string) bool {
	return slices.ContainsFunc(f.fix.Certificates, func(c acmtypes.CertificateSummary) bool {
		return aws.ToString(c.CertificateArn) == arn
	})
}
