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

	var resources []resource.Resource
	var tally describeTally
	for i := range listOutput.Agreements {
		listed := listOutput.Agreements[i]
		id := aws.ToString(listed.AgreementId)
		rows := tally.one("DescribeAgreement", id, id, func() (*resource.Resource, error) {
			out, err := api.DescribeAgreement(ctx, &transfer.DescribeAgreementInput{
				AgreementId: aws.String(id),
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
		}, func(err error) resource.Resource {
			return buildTransferAgreementDegradedResource(listed, serverID, err)
		})
		resources = append(resources, rows...)
	}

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
// place they can be resolved. clients must
// be the session's *DetailEnrichmentCtx, the production shape the runtime
// always passes.
func enrichTransferAgreement(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	dctx, ok := clients.(*DetailEnrichmentCtx)
	if !ok || dctx == nil {
		return res, fmt.Errorf("invalid detail-enrichment context")
	}

	// Same contract and same check ORDER as the generic engine's guard
	// (detail_enrich_engine.go): a disk-cache-seeded row carries Fields only,
	// no RawStruct, until the live refetch lands, and pre-connect the session
	// caches exist while Clients is still nil — so the thin-row skip must run
	// before requiring Clients, or a pre-connect open of a seeded row flashes
	// an error for a transient, self-healing state.
	if res.RawStruct == nil {
		return res, nil
	}
	if dctx.Clients == nil {
		return res, fmt.Errorf("invalid detail-enrichment context")
	}
	transferAPI, ok := serviceClient(dctx.Clients, func(c *ServiceClients) TransferAPI { return c.Transfer })
	if !ok {
		return res, errClientMissing
	}

	var localProfileID, partnerProfileID string
	if agreement, ok := assertStruct[transfertypes.DescribedAgreement](res.RawStruct); ok {
		localProfileID, partnerProfileID = aws.ToString(agreement.LocalProfileId), aws.ToString(agreement.PartnerProfileId)
	} else if listed, ok := assertStruct[transfertypes.ListedAgreement](res.RawStruct); ok {
		localProfileID, partnerProfileID = aws.ToString(listed.LocalProfileId), aws.ToString(listed.PartnerProfileId)
	} else {
		return res, fmt.Errorf("unexpected RawStruct type: %T", res.RawStruct)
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

	enriched := res
	enriched.Fields = make(map[string]string, len(res.Fields))
	maps.Copy(enriched.Fields, res.Fields)
	// The detail declares these two rows in Key form (defaults_networking.go),
	// so the rendered detail reads the same Fields key the list column does.
	if localAs2ID != "" {
		enriched.Fields["local_profile"] = localAs2ID
	}
	if partnerAs2ID != "" {
		enriched.Fields["partner_profile"] = partnerAs2ID
	}

	enriched = rebuiltWave1(enriched, slices.Concat(res.Findings, localCertFindings, partnerCertFindings)...)

	// The enriched detail is returned either way — a profile that did not
	// resolve must not blank the agreement. The error travels with it so the
	// operator is told a certificate check did not run, rather than reading an
	// agreement with no expiry warning as one with no expiring certificate.
	err := JoinAggregates(
		AggregateFailures("DescribeProfile", profileFailures, profiles),
		AggregateFailures("DescribeCertificate", certFailures, localCerts+partnerCerts),
	)
	if err != nil {
		return enriched, domain.PartialDetailErr{Err: err}
	}
	return enriched, nil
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
	for _, certID := range out.Profile.CertificateIds {
		if certID != "" {
			certs++
		}
		f, ok, certErr := transferCertificateFinding(ctx, api, certID)
		if certErr != nil {
			*certFailures = append(*certFailures, FailedCall(certID, certErr))
		}
		if ok {
			findings = append(findings, f)
		}
	}
	return aws.ToString(out.Profile.As2Id), findings, certs
}

// transferCertificateFinding evaluates one certificate for expiry via
// DescribeCertificate: InactiveDate past or Status INACTIVE is Broken
// "expired"; within 30 days is Warning "expires in <N>d" — the child-row
// signal, never bubbled to the server
// row. A lookup that did not answer returns (zero, false) AND the reason: an
// absent expiry warning must not read as a certificate that is not expiring.
func transferCertificateFinding(ctx context.Context, api TransferAPI, certID string) (domain.Finding, bool, error) {
	// no finding: an empty certificate id names nothing to describe.
	if certID == "" {
		return domain.Finding{}, false, nil
	}
	out, err := api.DescribeCertificate(ctx, &transfer.DescribeCertificateInput{CertificateId: aws.String(certID)})
	if err != nil {
		return domain.Finding{}, false, err
	}
	if out.Certificate == nil {
		return domain.Finding{}, false, UnusableAnswerErr{Call: "DescribeCertificate", Field: "certificate"}
	}
	cert := out.Certificate

	expired := cert.Status == transfertypes.CertificateStatusTypeInactive
	if !expired && cert.InactiveDate != nil && cert.InactiveDate.Before(time.Now()) {
		expired = true
	}
	if expired {
		return wave1Finding(transferCodeCertExpired), true, nil
	}

	if cert.InactiveDate != nil {
		remaining := time.Until(*cert.InactiveDate)
		if remaining > 0 && remaining <= transferCertExpiringWindow {
			// Round up: a certificate with any time left has at least one day
			// on it, and truncation would report the last hours as "0d".
			days := int(math.Ceil(remaining.Hours() / 24))
			return wave1Finding(transferCodeCertExpiring, strconv.Itoa(days)), true, nil
		}
	}
	// no finding: the certificate was read and is neither expired nor inside
	// the expiring window, which is an answer.
	return domain.Finding{}, false, nil
}
