// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fixtures provides AWS Transfer Family fixture data for the Transfer fake.
package fixtures

import (
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	transfertypes "github.com/aws/aws-sdk-go-v2/service/transfer/types"
)

// TransferFixtures holds typed fixture data for AWS Transfer Family.
type TransferFixtures struct {
	// ListedServers backs transfer:ListServers — includes every demo server,
	// including WarnTransferDetailsDeniedID. List and describe access are
	// separate IAM permissions in the real API, so a server can be listed
	// while its describe call is denied.
	ListedServers []transfertypes.ListedServer
	// Servers backs transfer:DescribeServer, keyed by ServerId. Deliberately
	// excludes WarnTransferDetailsDeniedID — DeniedServerIDs names it instead.
	Servers map[string]transfertypes.DescribedServer
	// DeniedServerIDs are present in ListedServers but DescribeServer denies
	// them — the fetcher keeps these as rich degraded rows built from the
	// list fields (transfer.warn.details_denied finding), unlike MWAA's
	// name-only degradation (MWAA's ListEnvironments carries no rich fields).
	DeniedServerIDs []string

	// ListedAgreementsByServer backs transfer:ListAgreements(ServerId), keyed
	// by ServerId — Agreements are the only server-scoped child view
	// (docs/resources/transfer.md).
	ListedAgreementsByServer map[string][]transfertypes.ListedAgreement
	// Agreements backs transfer:DescribeAgreement, keyed by AgreementId
	// (agreement ids are unique across the whole demo account).
	Agreements map[string]transfertypes.DescribedAgreement
	// DeniedAgreementIDs are listed by ListAgreements but DescribeAgreement
	// answers AccessDeniedException: the role may list a server's agreements
	// without reading one, so each is built from its ListedAgreement.
	DeniedAgreementIDs []string

	// Profiles backs transfer:DescribeProfile, keyed by ProfileId. Profiles
	// are account-scoped (ListedProfile/DescribedProfile carry no ServerId)
	// — deliberately not a server child; resolved inline from an agreement's
	// LocalProfileId/PartnerProfileId (docs/resources/transfer.md).
	Profiles map[string]transfertypes.DescribedProfile
	// Certificates backs transfer:DescribeCertificate, keyed by
	// CertificateId — resolved inline from a profile's CertificateIds.
	Certificates map[string]transfertypes.DescribedCertificate
	// DeniedCertificateIDs are named by a profile's CertificateIds but
	// DescribeCertificate answers AccessDeniedException, so an agreement
	// detail resolves its other certificates and reports this lookup.
	DeniedCertificateIDs []string
}

// Exported server-id constants — referenced by sibling fixture files (ec2.go's
// VpcEndpoint entry, cwlogs.go's log groups) and by tests.
const (
	ProdAS2GatewayID                 = "prod-as2-gateway"
	SftpUsersProdID                  = "sftp-users-prod"
	SftpLambdaAuthID                 = "sftp-lambda-auth"
	WarnTransferOfflineID            = "warn-transfer-offline"
	WarnTransferStartingID           = "warn-transfer-starting"
	WarnTransferStoppingID           = "warn-transfer-stopping"
	BrokenTransferStartFailedID      = "broken-transfer-start-failed"
	WarnTransferStopFailedID         = "warn-transfer-stop-failed"
	WarnTransferLegacyPolicyID       = "warn-transfer-legacy-policy"
	WarnTransferNoLoggingID          = "warn-transfer-no-logging"
	WarnTransferMultiID              = "warn-transfer-multi"
	WarnTransferDetailsDeniedID      = "warn-transfer-details-denied"
	WarnTransferDetailsUnavailableID = "warn-transfer-details-unavailable"
)

// ProdAS2GatewayVpcEndpointID is the auto-created VPC endpoint backing the
// graph root's VPC-hosted server; referenced from ec2.go's VpcEndpoint
// fixture list so the vpce related-panel pivot drills through to a real row.
const ProdAS2GatewayVpcEndpointID = "vpce-0transfer1111a"

// Agreement, profile, and certificate constants — agr-old-partner is
// INACTIVE ("inactive: partner traffic rejected" child-row finding); the
// profiles and certificates back the agreement-detail inline resolution
// (docs/resources/transfer.md).
const (
	AgreementProdPartnerID = "agr-prod-partner"
	AgreementOldPartnerID  = "agr-old-partner"

	LocalProfileID   = "lp-1"
	PartnerProfileID = "pp-1"

	certFreshID    = "cert-fresh"
	CertExpiringID = "cert-expiring"
	CertExpiredID  = "cert-expired"

	// The agreements of WarnTransferDetailsDeniedID, listed but never
	// described: the same role that cannot describe the server cannot
	// describe its agreements. The inactive one keeps its warning.
	AgreementDeniedActiveID   = "agr-denied-active"
	AgreementDeniedInactiveID = "agr-denied-inactive"

	// OldPartnerProfileID is agr-old-partner's partner profile: its expired
	// certificate resolves and CertDeniedID's lookup is refused.
	OldPartnerProfileID = "pp-old"
	CertDeniedID        = "cert-denied"
)

const (
	transferRegion    = "us-east-1"
	transferAccountID = "123456789012"

	transferModernPolicy = "TransferSecurityPolicy-2024-01"
	transferLegacyPolicy = "TransferSecurityPolicy-2018-11"

	// transferLogGroupPrimaryName / transferLogGroupPartnerAuditName are the
	// graph root's two structured-log destinations — required so the logs
	// related-panel pivot counts ≥2 (subnet and logs are the only list-valued
	// pivot fields on this server; the rest are 1:1 by API shape).
	transferLogGroupPrimaryName      = "/aws/transfer/prod-as2-gateway"
	transferLogGroupPartnerAuditName = "/aws/transfer/prod-as2-gateway/partner-audit"
)

func transferServerArn(id string) string {
	return "arn:aws:transfer:" + transferRegion + ":" + transferAccountID + ":server/" + id
}

// transferLogGroupArn builds the CloudWatch log-group ARN AWS reports on
// StructuredLogDestinations (trailing ":*" wildcard, matching the documented
// example shape — mirrors mwaaLogGroupArn in mwaa.go).
func transferLogGroupArn(name string) string {
	return "arn:aws:logs:" + transferRegion + ":" + transferAccountID + ":log-group:" + name + ":*"
}

func transferAgreementArn(serverID, agreementID string) string {
	return "arn:aws:transfer:" + transferRegion + ":" + transferAccountID + ":agreement/" + serverID + "/" + agreementID
}

func transferProfileArn(profileID string) string {
	return "arn:aws:transfer:" + transferRegion + ":" + transferAccountID + ":profile/" + profileID
}

func transferCertificateArn(certID string) string {
	return "arn:aws:transfer:" + transferRegion + ":" + transferAccountID + ":certificate/" + certID
}

// transferBaseServer returns the common healthy-shape DescribedServer;
// callers override the fields that vary per fixture. Defaults model an SFTP,
// service-managed, publicly-reachable server on a current security policy
// with logging configured — the "no signal fires" baseline.
func transferBaseServer(id string, state transfertypes.State, hostKeyFingerprint string) transfertypes.DescribedServer {
	return transfertypes.DescribedServer{
		Arn:                  aws.String(transferServerArn(id)),
		ServerId:             aws.String(id),
		State:                state,
		Domain:               transfertypes.DomainS3,
		EndpointType:         transfertypes.EndpointTypePublic,
		IdentityProviderType: transfertypes.IdentityProviderTypeServiceManaged,
		LoggingRole:          aws.String(fixtIAMProdLambdaRoleARN),
		UserCount:            aws.Int32(0),
		SecurityPolicyName:   aws.String(transferModernPolicy),
		Protocols:            []transfertypes.Protocol{transfertypes.ProtocolSftp},
		IpAddressType:        transfertypes.IpAddressTypeIpv4,
		HostKeyFingerprint:   aws.String(hostKeyFingerprint),
	}
}

// transferListedFromDescribed projects the subset of fields ListServers
// actually returns. Real ListedServer/DescribedServer report identical
// values for every field they share, so building the listed row from the
// described one (rather than maintaining two parallel literals) keeps them
// from ever drifting apart.
func transferListedFromDescribed(d transfertypes.DescribedServer) transfertypes.ListedServer {
	return transfertypes.ListedServer{
		Arn:                  d.Arn,
		ServerId:             d.ServerId,
		State:                d.State,
		Domain:               d.Domain,
		EndpointType:         d.EndpointType,
		IdentityProviderType: d.IdentityProviderType,
		LoggingRole:          d.LoggingRole,
		UserCount:            d.UserCount,
	}
}

// listedAgreementFromDescribed projects the subset of fields ListAgreements
// actually returns, the transferListedFromDescribed precedent — building the
// listed row from the described one keeps them from ever drifting apart.
func listedAgreementFromDescribed(d transfertypes.DescribedAgreement) transfertypes.ListedAgreement {
	return transfertypes.ListedAgreement{
		AgreementId:      d.AgreementId,
		Arn:              d.Arn,
		Description:      d.Description,
		LocalProfileId:   d.LocalProfileId,
		PartnerProfileId: d.PartnerProfileId,
		ServerId:         d.ServerId,
		Status:           d.Status,
	}
}

// withNoLogging clears both logging signals — the transfer.warn.no_logging
// finding requires LoggingRole nil AND StructuredLogDestinations empty.
func withNoLogging(s transfertypes.DescribedServer) transfertypes.DescribedServer {
	s.LoggingRole = nil
	s.StructuredLogDestinations = nil
	return s
}

func withSecurityPolicy(s transfertypes.DescribedServer, policy string) transfertypes.DescribedServer {
	s.SecurityPolicyName = aws.String(policy)
	return s
}

// sharedTransferFixtures constructs the canonical demo data once per process.
var sharedTransferFixtures = shared(func() *TransferFixtures {
	now := time.Now().UTC()

	servers := make(map[string]transfertypes.DescribedServer, 11)
	var listedServers []transfertypes.ListedServer
	addServer := func(s transfertypes.DescribedServer) {
		servers[aws.ToString(s.ServerId)] = s
		listedServers = append(listedServers, transferListedFromDescribed(s))
	}

	// GRAPH ROOT — AS2+FTPS gateway. Countable pivots: role 1, vpc 1,
	// subnet 3, vpce 1, logs 2, acm 1, eip 3 = 7, with ≥2 on subnet+logs+eip
	// (VpcId/VpcEndpointId/Certificate/LoggingRole are 1:1 by API shape).
	// AllocationIds
	// match ec2.go's buildAddresses eipalloc-0a1b2c3d4e5f60a1{a,b,c} entries.
	gateway := transferBaseServer(ProdAS2GatewayID, transfertypes.StateOnline, "SHA256:6b1f9c9e2a4d4e8f91a37d5c8e2f4b6a70c1d2e3f4a5")
	gateway.EndpointType = transfertypes.EndpointTypeVpc
	gateway.Protocols = []transfertypes.Protocol{transfertypes.ProtocolAs2, transfertypes.ProtocolFtps}
	gateway.EndpointDetails = &transfertypes.EndpointDetails{
		VpcId:                aws.String(fixtProdVPCID),
		VpcEndpointId:        aws.String(ProdAS2GatewayVpcEndpointID),
		SubnetIds:            []string{fixtProdPublicSubnetA, fixtProdPublicSubnetB, fixtProdPrivateSubnetA},
		AddressAllocationIds: []string{"eipalloc-0a1b2c3d4e5f60a1a", "eipalloc-0a1b2c3d4e5f60a1b", "eipalloc-0a1b2c3d4e5f60a1c"},
	}
	gateway.Certificate = aws.String(ProdACMCertARN1)
	gateway.StructuredLogDestinations = []string{
		transferLogGroupArn(transferLogGroupPrimaryName),
		transferLogGroupArn(transferLogGroupPartnerAuditName),
	}
	gateway.As2ServiceManagedEgressIpAddresses = []string{"44.192.42.10", "44.192.42.11", "44.192.42.12"}
	addServer(gateway)

	// PUBLIC endpoint (EndpointDetails nil, the transferBaseServer default)
	// — the conditional pivots resolve to none.
	sftpUsers := transferBaseServer(SftpUsersProdID, transfertypes.StateOnline, "SHA256:8b2d4f6a1c3e4a7b9d5f2e4c6a8b0d1f2a3b4c5d6e7f")
	sftpUsers.UserCount = aws.Int32(12)
	addServer(sftpUsers)

	// AWS_LAMBDA custom authorizer — reuses the lambda.go api-gateway-authorizer
	// fixture (already graph-connected by literal ARN across sfn.go/apigw.go/
	// cloudfront.go/cloudwatch.go, following the same convention here).
	lambdaAuth := transferBaseServer(SftpLambdaAuthID, transfertypes.StateOnline, "SHA256:1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d6e7f8091a2b3")
	lambdaAuth.IdentityProviderType = transfertypes.IdentityProviderTypeAwsLambda
	lambdaAuth.IdentityProviderDetails = &transfertypes.IdentityProviderDetails{
		Function: aws.String("arn:aws:lambda:" + transferRegion + ":" + transferAccountID + ":function:api-gateway-authorizer"),
	}
	addServer(lambdaAuth)

	addServer(transferBaseServer(WarnTransferOfflineID, transfertypes.StateOffline, "SHA256:2b3c4d5e6f7a4b8c9d0e1f2a3b4c5d6e7f8091a2b3c4"))
	addServer(transferBaseServer(WarnTransferStartingID, transfertypes.StateStarting, "SHA256:3c4d5e6f7a8b4c9d0e1f2a3b4c5d6e7f8091a2b3c4d5"))
	addServer(transferBaseServer(WarnTransferStoppingID, transfertypes.StateStopping, "SHA256:4d5e6f7a8b9c4d0e1f2a3b4c5d6e7f8091a2b3c4d5e6"))
	addServer(transferBaseServer(BrokenTransferStartFailedID, transfertypes.StateStartFailed, "SHA256:5e6f7a8b9c0d4e1f2a3b4c5d6e7f8091a2b3c4d5e6f7"))
	addServer(transferBaseServer(WarnTransferStopFailedID, transfertypes.StateStopFailed, "SHA256:6f7a8b9c0d1e4f2a3b4c5d6e7f8091a2b3c4d5e6f7a8"))

	addServer(withSecurityPolicy(
		transferBaseServer(WarnTransferLegacyPolicyID, transfertypes.StateOnline, "SHA256:7a8b9c0d1e2f4a3b4c5d6e7f8091a2b3c4d5e6f7a8b9"),
		transferLegacyPolicy,
	))

	addServer(withNoLogging(
		transferBaseServer(WarnTransferNoLoggingID, transfertypes.StateOnline, "SHA256:8b9c0d1e2f3a4b4c5d6e7f8091a2b3c4d5e6f7a8b9c0"),
	))

	// OFFLINE + legacy policy + no logging — three findings stack on one row
	// ("offline: not accepting transfers (+2)").
	multi := transferBaseServer(WarnTransferMultiID, transfertypes.StateOffline, "SHA256:9c0d1e2f3a4b4c5d6e7f8091a2b3c4d5e6f7a8b9c0d1")
	multi = withSecurityPolicy(multi, transferLegacyPolicy)
	multi = withNoLogging(multi)
	addServer(multi)

	// Listed but DescribeServer-denied — rich degraded row: kept via list
	// fields (State ONLINE, so only the details-denied finding fires),
	// deliberately never added to the Servers map.
	denied := transferBaseServer(WarnTransferDetailsDeniedID, transfertypes.StateOnline, "SHA256:0d1e2f3a4b4c4d5e6f708091a2b3c4d5e6f7a8b9c0d1e")
	listedServers = append(listedServers, transferListedFromDescribed(denied))

	// Listed but absent from DescribeServer — the neutral failure, kept as a
	// rich degraded row from the list fields; never added to the Servers map.
	unavailable := transferBaseServer(WarnTransferDetailsUnavailableID, transfertypes.StateOnline, "SHA256:1e2f3a4b5c5d5e6f70819203a4b5c6d7e8f9a0b1c2d3e4f")
	listedServers = append(listedServers, transferListedFromDescribed(unavailable))

	// Agreements — server-scoped, both hang off the graph root.
	agreements := map[string]transfertypes.DescribedAgreement{
		AgreementProdPartnerID: {
			Arn:                   aws.String(transferAgreementArn(ProdAS2GatewayID, AgreementProdPartnerID)),
			AgreementId:           aws.String(AgreementProdPartnerID),
			ServerId:              aws.String(ProdAS2GatewayID),
			LocalProfileId:        aws.String(LocalProfileID),
			PartnerProfileId:      aws.String(PartnerProfileID),
			BaseDirectory:         aws.String("/" + HealthyBucketName + "/inbound"),
			AccessRole:            aws.String(fixtIAMProdLambdaRoleARN),
			Status:                transfertypes.AgreementStatusTypeActive,
			Description:           aws.String("ACME Corp AS2 partner exchange"),
			EnforceMessageSigning: transfertypes.EnforceMessageSigningTypeDisabled,
			PreserveFilename:      transfertypes.PreserveFilenameTypeDisabled,
		},
		AgreementOldPartnerID: {
			Arn:                   aws.String(transferAgreementArn(ProdAS2GatewayID, AgreementOldPartnerID)),
			AgreementId:           aws.String(AgreementOldPartnerID),
			ServerId:              aws.String(ProdAS2GatewayID),
			LocalProfileId:        aws.String(LocalProfileID),
			PartnerProfileId:      aws.String(OldPartnerProfileID),
			BaseDirectory:         aws.String("/" + HealthyBucketName + "/archive/old-partner"),
			AccessRole:            aws.String(fixtIAMProdLambdaRoleARN),
			Status:                transfertypes.AgreementStatusTypeInactive,
			Description:           aws.String("Decommissioned partner — traffic rejected"),
			EnforceMessageSigning: transfertypes.EnforceMessageSigningTypeDisabled,
			PreserveFilename:      transfertypes.PreserveFilenameTypeDisabled,
		},
	}

	deniedAgreement := func(id string, status transfertypes.AgreementStatusType, description string) transfertypes.ListedAgreement {
		return listedAgreementFromDescribed(transfertypes.DescribedAgreement{
			Arn:              aws.String(transferAgreementArn(WarnTransferDetailsDeniedID, id)),
			AgreementId:      aws.String(id),
			ServerId:         aws.String(WarnTransferDetailsDeniedID),
			LocalProfileId:   aws.String(LocalProfileID),
			PartnerProfileId: aws.String(PartnerProfileID),
			Status:           status,
			Description:      aws.String(description),
		})
	}
	listedAgreements := map[string][]transfertypes.ListedAgreement{
		ProdAS2GatewayID: {
			listedAgreementFromDescribed(agreements[AgreementProdPartnerID]),
			listedAgreementFromDescribed(agreements[AgreementOldPartnerID]),
		},
		WarnTransferDetailsDeniedID: {
			deniedAgreement(AgreementDeniedActiveID, transfertypes.AgreementStatusTypeActive, "Partner exchange this role may list but not read"),
			deniedAgreement(AgreementDeniedInactiveID, transfertypes.AgreementStatusTypeInactive, "Retired partner exchange this role may list but not read"),
		},
	}

	// Profiles — account-scoped; certificates are split across both so the
	// agreement detail's inline profile/cert resolution covers all three.
	profiles := map[string]transfertypes.DescribedProfile{
		LocalProfileID: {
			Arn:            aws.String(transferProfileArn(LocalProfileID)),
			ProfileId:      aws.String(LocalProfileID),
			As2Id:          aws.String("ACME-LOCAL"),
			ProfileType:    transfertypes.ProfileTypeLocal,
			CertificateIds: []string{certFreshID, CertExpiringID},
		},
		PartnerProfileID: {
			Arn:            aws.String(transferProfileArn(PartnerProfileID)),
			ProfileId:      aws.String(PartnerProfileID),
			As2Id:          aws.String("PARTNER-CO"),
			ProfileType:    transfertypes.ProfileTypePartner,
			CertificateIds: []string{CertExpiredID},
		},
		OldPartnerProfileID: {
			Arn:            aws.String(transferProfileArn(OldPartnerProfileID)),
			ProfileId:      aws.String(OldPartnerProfileID),
			As2Id:          aws.String("OLD-PARTNER"),
			ProfileType:    transfertypes.ProfileTypePartner,
			CertificateIds: []string{CertExpiredID, CertDeniedID},
		},
	}

	// Certificates — InactiveDate anchored relative to time.Now().UTC() so the
	// expiry findings (Broken "expired" / Warning "expires in <N>d") stay
	// hold regardless of when the demo/tests run
	// (mirrors dbi-snap.go/redshift.go's now-relative date pattern).
	certificates := map[string]transfertypes.DescribedCertificate{
		certFreshID: {
			Arn:           aws.String(transferCertificateArn(certFreshID)),
			CertificateId: aws.String(certFreshID),
			Description:   aws.String("ACME Corp AS2 signing certificate"),
			Status:        transfertypes.CertificateStatusTypeActive,
			Type:          transfertypes.CertificateTypeCertificate,
			Usage:         transfertypes.CertificateUsageTypeSigning,
			NotBeforeDate: aws.Time(now.Add(-365 * 24 * time.Hour)),
			InactiveDate:  aws.Time(now.Add(2 * 365 * 24 * time.Hour)),
		},
		CertExpiringID: {
			Arn:           aws.String(transferCertificateArn(CertExpiringID)),
			CertificateId: aws.String(CertExpiringID),
			Description:   aws.String("ACME Corp AS2 encryption certificate"),
			Status:        transfertypes.CertificateStatusTypeActive,
			Type:          transfertypes.CertificateTypeCertificate,
			Usage:         transfertypes.CertificateUsageTypeEncryption,
			NotBeforeDate: aws.Time(now.Add(-300 * 24 * time.Hour)),
			InactiveDate:  aws.Time(now.Add(20 * 24 * time.Hour)),
		},
		CertExpiredID: {
			Arn:           aws.String(transferCertificateArn(CertExpiredID)),
			CertificateId: aws.String(CertExpiredID),
			Description:   aws.String("Partner Co AS2 TLS certificate"),
			Status:        transfertypes.CertificateStatusTypeInactive,
			Type:          transfertypes.CertificateTypeCertificate,
			Usage:         transfertypes.CertificateUsageTypeTls,
			NotBeforeDate: aws.Time(now.Add(-400 * 24 * time.Hour)),
			InactiveDate:  aws.Time(now.Add(-10 * 24 * time.Hour)),
		},
	}

	return &TransferFixtures{
		ListedServers:            listedServers,
		Servers:                  servers,
		DeniedServerIDs:          []string{WarnTransferDetailsDeniedID},
		ListedAgreementsByServer: listedAgreements,
		Agreements:               agreements,
		DeniedAgreementIDs:       []string{AgreementDeniedActiveID, AgreementDeniedInactiveID},
		Profiles:                 profiles,
		Certificates:             certificates,
		DeniedCertificateIDs:     []string{CertDeniedID},
	}
})

// NewTransferFixtures constructs TransferFixtures from the canonical demo data.
func NewTransferFixtures() *TransferFixtures {
	return sharedTransferFixtures()
}

func init() {
	// dim: colorTransfer (core/aws/catalog_networking.go) is
	// colorFromAnyFinding-only with no SevDim finding registered, and
	// DescribeServer's State enum (OFFLINE|ONLINE|STARTING|STOPPING|
	// START_FAILED|STOP_FAILED) has no terminal deleted value to model.
	Register(Pin{ShortName: "transfer", Rows: 13, Issues: 9, CoverageGaps: []string{"dim"}})
}
