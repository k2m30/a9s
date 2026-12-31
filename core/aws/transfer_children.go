// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// transfer_children.go — Transfer Family Agreements child view. Agreements
// are the only server-scoped child (DescribedAgreement.ServerId;
// ListAgreements(ServerId)). Profiles and
// certificates are account-scoped (ListedProfile/ListedCertificate carry no
// ServerId), so they are not separate child views; each agreement's
// LocalProfileId/PartnerProfileId and their certificates are resolved on
// demand by enrichTransferAgreement (the existing DetailEnrich hook), not
// eagerly at list-fetch time — keeps the child list itself a plain N+1
// (ListAgreements + DescribeAgreement), the same in-fetcher shape
// FetchTransferServersPage already uses (transfer.go).
package aws

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/transfer"
	transfertypes "github.com/aws/aws-sdk-go-v2/service/transfer/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// transfer.* agreement/certificate FindingCodes.
const (
	transferCodeAgreementInactive     domain.FindingCode = "transfer.warn.agreement_inactive"
	transferCodeAgreementUnrecognised domain.FindingCode = "transfer.warn.agreement_unrecognised"
	transferCodeCertExpired           domain.FindingCode = "transfer.broken.cert_expired"
	transferCodeCertExpiring          domain.FindingCode = "transfer.warn.cert_expiring"
)

// transferCertExpiringWindow is the "expires soon" lookahead window.
const transferCertExpiringWindow = 30 * 24 * time.Hour

// FetchTransferAgreements fetches one server's agreements: ListAgreements +
// DescribeAgreement N+1, the same in-fetcher N+1
// shape as FetchTransferServersPage. Only the agreement's own Status drives
// a Wave-1 finding here — LocalProfileId/PartnerProfileId and their
// certificates are account-scoped lookups with no server link, resolved on
// demand by enrichTransferAgreement instead of eagerly on every list fetch.
func FetchTransferAgreements(ctx context.Context, api TransferAPI, serverID string, continuationToken string) (resource.FetchResult, error) {
	if serverID == "" {
		return resource.FetchResult{}, nil
	}

	input := &transfer.ListAgreementsInput{
		ServerId:   aws.String(serverID),
		MaxResults: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.NextToken = aws.String(continuationToken)
	}

	listOutput, err := api.ListAgreements(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("listing Transfer agreements for %s: %w", serverID, err)
	}

	var tally describeTally
	idOf := func(listed transfertypes.ListedAgreement) string { return aws.ToString(listed.AgreementId) }
	resources := describeEach(ctx, &tally, "DescribeAgreement", listOutput.Agreements, idOf, func(ctx context.Context, listed transfertypes.ListedAgreement) (*resource.Resource, error) {
		out, err := api.DescribeAgreement(ctx, &transfer.DescribeAgreementInput{
			AgreementId: listed.AgreementId,
			ServerId:    aws.String(serverID),
		})
		if err != nil {
			return nil, err
		}
		if out.Agreement == nil {
			return nil, UnusableAnswerErr{Call: "DescribeAgreement", Field: "agreement"}
		}
		r := buildTransferAgreementResource(out.Agreement, serverID)
		return &r, nil
	}, func(listed transfertypes.ListedAgreement, err error) resource.Resource {
		return buildTransferAgreementDegradedResource(listed, serverID, err)
	})

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: listOutput.NextToken != nil,
			NextToken:   aws.ToString(listOutput.NextToken),
			PageSize:    len(resources),
			TotalHint:   -1,
		},
	}, tally.err("transfer: DescribeAgreement")
}

// buildTransferAgreementResource constructs a Resource from a
// DescribeAgreement response. LocalProfileId/PartnerProfileId are stored
// raw (the bare profile id); enrichTransferAgreement resolves their As2Id
// fact and certificate expiry on demand — an ACTIVE agreement carries zero
// findings until then. serverID
// is threaded through to Fields["server_id"] so the console-link builder can
// deep-link to the parent server's page.
func buildTransferAgreementResource(agreement *transfertypes.DescribedAgreement, serverID string) resource.Resource {
	id := aws.ToString(agreement.AgreementId)

	return withWave1(resource.Resource{
		ID:   id,
		Name: id,
		Fields: map[string]string{
			"agreement_id":    id,
			"description":     aws.ToString(agreement.Description),
			"status":          string(agreement.Status),
			"local_profile":   aws.ToString(agreement.LocalProfileId),
			"partner_profile": aws.ToString(agreement.PartnerProfileId),
			"base_directory":  aws.ToString(agreement.BaseDirectory),
			"server_id":       serverID,
		},
		RawStruct: agreement,
	}, withState("transfer_agreements", string(agreement.Status), nil)...)
}

// buildTransferAgreementDegradedResource: the listed Status still raises the
// agreement's state finding, and RawStruct is the *ListedAgreement, so the detail
// renders the listed fields and enrichTransferAgreement still resolves both
// profiles.
func buildTransferAgreementDegradedResource(listed transfertypes.ListedAgreement, serverID string, err error) resource.Resource {
	id := aws.ToString(listed.AgreementId)

	return markDegraded(withWave1(resource.Resource{
		ID:   id,
		Name: id,
		Fields: map[string]string{
			"agreement_id":    id,
			"description":     aws.ToString(listed.Description),
			"status":          string(listed.Status),
			"local_profile":   aws.ToString(listed.LocalProfileId),
			"partner_profile": aws.ToString(listed.PartnerProfileId),
			"server_id":       serverID,
		},
		RawStruct: &listed,
	}, withState("transfer_agreements", string(listed.Status), nil)...), err)
}

// enrichTransferAgreement is the on-demand DetailEnrich for the Agreements
// child type (registered as DetailEnrich on the transfer_agreements catalog
// entry, catalog_networking.go): resolves LocalProfileId/PartnerProfileId
// to their As2Id fact (DescribeProfile) and evaluates each profile's
// certificates for expiry (DescribeCertificate) — both account-scoped
// lookups with no server link, so this detail-open enrichment is the only
// place they can be resolved.
func enrichTransferAgreement(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[resource.Resource]{
		id: func(_, res resource.Resource) (string, error) {
			_, _, err := transferAgreementProfiles(res.RawStruct)
			return res.ID, err
		},
		reads: []detailRead[resource.Resource]{{
			op: "DescribeProfile", members: []string{"Fields", "Findings"},
			read: readWith(func(c *ServiceClients) any { return c.Transfer }, resolveTransferAgreement),
		}},
	})
}

// transferAgreementProfiles is the local and partner profile IDs of a
// described or a listed agreement.
func transferAgreementProfiles(raw any) (local, partner string, err error) {
	if agreement, ok := assertStruct[transfertypes.DescribedAgreement](raw); ok {
		return aws.ToString(agreement.LocalProfileId), aws.ToString(agreement.PartnerProfileId), nil
	}
	if listed, ok := assertStruct[transfertypes.ListedAgreement](raw); ok {
		return aws.ToString(listed.LocalProfileId), aws.ToString(listed.PartnerProfileId), nil
	}
	return "", "", fmt.Errorf("unexpected RawStruct type: %T", raw)
}

func resolveTransferAgreement(ctx context.Context, transferAPI TransferAPI, _ string, res *resource.Resource) error {
	localProfileID, partnerProfileID, err := transferAgreementProfiles(res.RawStruct)
	if err != nil {
		return err
	}
	var profileFailures, certFailures []Failure
	localAs2ID, localCertFindings, localCerts := resolveTransferProfile(ctx, transferAPI, localProfileID, &profileFailures, &certFailures)
	partnerAs2ID, partnerCertFindings, partnerCerts := resolveTransferProfile(ctx, transferAPI, partnerProfileID, &profileFailures, &certFailures)
	profiles := 0
	for _, id := range []string{localProfileID, partnerProfileID} {
		if id != "" {
			profiles++
		}
	}

	fields := make(map[string]string, len(res.Fields))
	maps.Copy(fields, res.Fields)
	// The detail declares these two rows in Key form (defaults_networking.go),
	// so the rendered detail reads the same Fields key the list column does.
	if localAs2ID != "" {
		fields["local_profile"] = localAs2ID
	}
	if partnerAs2ID != "" {
		fields["partner_profile"] = partnerAs2ID
	}

	res.Fields = fields
	*res = rebuiltWave1(*res, slices.Concat(res.Findings, localCertFindings, partnerCertFindings)...)

	// What resolved is shown either way — a profile that did not resolve must
	// not blank the agreement. The error travels with it so the
	// operator is told a certificate check did not run, rather than reading an
	// agreement with no expiry warning as one with no expiring certificate.
	err = JoinAggregates(
		AggregateFailures("DescribeProfile", profileFailures, profiles),
		AggregateFailures("DescribeCertificate", certFailures, localCerts+partnerCerts),
	)
	if err != nil {
		return domain.PartialDetailErr{Err: err}
	}
	return nil
}

// resolveTransferProfile resolves a profile id to its As2Id fact
// (DescribeProfile) and evaluates each of its certificates for expiry
// (DescribeCertificate).
//
// A resolution failure must not break the agreement detail it is enriching, so
// the As2Id and the findings come back empty and the caller renders what it
// has. It is recorded in profileFailures or certFailures all the same, naming
// the profile or certificate: the certificate checks that did not run are the
// difference between "no certificate is expiring" and "a9s did not look", and
// only the second one is true here.
func resolveTransferProfile(ctx context.Context, api TransferAPI, profileID string, profileFailures, certFailures *[]Failure) (as2ID string, findings []domain.Finding, certs int) {
	// no finding: an agreement that names no profile has none to resolve.
	if profileID == "" {
		return "", nil, 0
	}
	out, err := api.DescribeProfile(ctx, &transfer.DescribeProfileInput{ProfileId: aws.String(profileID)})
	if err == nil && out.Profile == nil {
		err = UnusableAnswerErr{Call: "DescribeProfile", Field: "profile"}
	}
	if err != nil {
		*profileFailures = append(*profileFailures, FailedCall(profileID, err))
		return "", nil, 0
	}
	certIDs := without(out.Profile.CertificateIds, []string{""})
	for _, got := range readEach(ctx, certIDs, func(ctx context.Context, certID string) (*domain.Finding, error) {
		return transferCertificateFinding(ctx, api, certID)
	}) {
		if got.err != nil {
			*certFailures = append(*certFailures, FailedCall(got.item, got.err))
		}
		if got.answer != nil {
			findings = append(findings, *got.answer)
		}
	}
	return aws.ToString(out.Profile.As2Id), findings, len(certIDs)
}

// transferCertificateFinding evaluates one certificate for expiry via
// DescribeCertificate: InactiveDate past or Status INACTIVE is Broken
// "expired"; within 30 days is Warning "expires in <N>d" — the child-row
// signal, never bubbled to the server
// row. A lookup that did not answer returns nil AND the reason: an
// absent expiry warning must not read as a certificate that is not expiring.
func transferCertificateFinding(ctx context.Context, api TransferAPI, certID string) (*domain.Finding, error) {
	out, err := api.DescribeCertificate(ctx, &transfer.DescribeCertificateInput{CertificateId: aws.String(certID)})
	if err != nil {
		return nil, err
	}
	if out.Certificate == nil {
		return nil, UnusableAnswerErr{Call: "DescribeCertificate", Field: "certificate"}
	}
	cert := out.Certificate

	expired := cert.Status == transfertypes.CertificateStatusTypeInactive
	if !expired && cert.InactiveDate != nil && cert.InactiveDate.Before(time.Now()) {
		expired = true
	}
	if expired {
		f := wave1Finding(transferCodeCertExpired)
		return &f, nil
	}

	if cert.InactiveDate != nil {
		remaining := time.Until(*cert.InactiveDate)
		if remaining > 0 && remaining <= transferCertExpiringWindow {
			// Round up: a certificate with any time left has at least one day
			// on it, and truncation would report the last hours as "0d".
			days := int(math.Ceil(remaining.Hours() / 24))
			f := wave1Finding(transferCodeCertExpiring, strconv.Itoa(days))
			return &f, nil
		}
	}
	// no finding: the certificate was read and is neither expired nor inside
	// the expiring window, which is an answer.
	return nil, nil
}
