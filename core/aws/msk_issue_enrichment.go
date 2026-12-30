// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// msk_issue_enrichment.go — Wave 2 issue enrichment for the msk resource type.
package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	kafkasvc "github.com/aws/aws-sdk-go-v2/service/kafka"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// msk canonical FindingCodes.
const (
	mskCodeBrokerOutdated   domain.FindingCode = "msk.broker-outdated"
	mskCodeEncryptionNotTLS domain.FindingCode = "msk.encryption-not-tls"
	mskCodePublicAccess     domain.FindingCode = "msk.public-access"
	mskCodeUnauthenticated  domain.FindingCode = "msk.unauthenticated"
)

// EnrichMSKCluster runs mskSignals: DescribeClusterV2 per provisioned MSK
// cluster, and ListKafkaVersions once for the account. They raise findings for:
//   - a broker Kafka version ListKafkaVersions reports DEPRECATED → "~"
//     "broker software outdated"; a version it does not list, or a failed
//     read, leaves the cluster not inspected (versionSupportIn)
//   - EncryptionInTransit.ClientBroker not "TLS" → "~" "encryption in transit not enforced"
//
// Serverless clusters (Provisioned==nil) are skipped.
func EnrichMSKCluster(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, mskSignals...)
}

// mskClusterARN is what DescribeClusterV2 requires. The msk fetcher (msk.go)
// sets ID = cluster name and stores the ARN in Fields["cluster_arn"]; passing
// r.ID errors with ValidationError.
func mskClusterARN(r resource.Resource) string { return r.Fields["cluster_arn"] }

var mskSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[*kafkatypes.Provisioned]{
		Name:    "DescribeClusterV2",
		Codes:   []domain.FindingCode{mskCodeEncryptionNotTLS, mskCodePublicAccess, mskCodeUnauthenticated},
		Applies: func(_ SignalPass, r resource.Resource) bool { return mskClusterARN(r) != "" },
		Read:    mskDescribeCluster,
		Judge: func(out *IssueEnricherResult, r resource.Resource, prov *kafkatypes.Provisioned) error {
			if prov == nil {
				return nil
			}
			// Either hop in cleartext is the same exposure: client to broker, or
			// broker to broker (InCluster, which defaults to true when unset).
			if prov.EncryptionInfo != nil && prov.EncryptionInfo.EncryptionInTransit != nil {
				eit := prov.EncryptionInfo.EncryptionInTransit
				var rows []domain.DetailRow
				if eit.ClientBroker != kafkatypes.ClientBrokerTls {
					rows = append(rows, domain.DetailRow{Label: "Client to broker", Value: mskClientBrokerWord(eit.ClientBroker), Tier: "~"})
				}
				if eit.InCluster != nil && !*eit.InCluster {
					rows = append(rows, domain.DetailRow{Label: "Broker to broker", Value: "plaintext", Tier: "~"})
				}
				if len(rows) > 0 {
					setWave2Finding(out, r.ID, mskCodeEncryptionNotTLS, rows)
				}
			}
			// A nil anywhere down either chain is unknown, not misconfigured.
			if bng := prov.BrokerNodeGroupInfo; bng != nil &&
				bng.ConnectivityInfo != nil &&
				bng.ConnectivityInfo.PublicAccess != nil &&
				aws.ToString(bng.ConnectivityInfo.PublicAccess.Type) == mskPublicAccessOn {
				setWave2Finding(out, r.ID, mskCodePublicAccess, nil)
			}
			if ca := prov.ClientAuthentication; ca != nil &&
				ca.Unauthenticated != nil &&
				aws.ToBool(ca.Unauthenticated.Enabled) {
				setWave2Finding(out, r.ID, mskCodeUnauthenticated, nil)
			}
			return nil
		},
	},
	// The status belongs to the version, not to a cluster, so one listing
	// answers every cluster. The version is the broker software the
	// cluster's own describe states, read once for both signals.
	&Signal[versionSupport]{
		Name:    "ListKafkaVersions",
		Codes:   []domain.FindingCode{mskCodeBrokerOutdated},
		Applies: func(_ SignalPass, r resource.Resource) bool { return mskClusterARN(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (versionSupport, error) {
			prov, err := mskDescribeCluster(ctx, p, r)
			if err != nil {
				return versionSupported, err
			}
			// no finding: a serverless cluster, or one whose describe names no
			// broker version, has no version to judge.
			if prov == nil || prov.CurrentBrokerSoftwareInfo == nil || aws.ToString(prov.CurrentBrokerSoftwareInfo.KafkaVersion) == "" {
				return versionSupported, nil
			}
			api, ok := p.Clients.MSK.(KafkaListKafkaVersionsAPI)
			if !ok {
				return versionSupported, notInspected("ListKafkaVersions")
			}
			listed, err := passOnce(ctx, p, "msk/kafka-versions", func(ctx context.Context) (map[string]kafkatypes.KafkaVersionStatus, error) {
				return mskKafkaVersions(ctx, api)
			})
			if err != nil {
				return versionSupported, err
			}
			return versionSupportIn(listed, nil, *prov.CurrentBrokerSoftwareInfo.KafkaVersion, func(s kafkatypes.KafkaVersionStatus) bool {
				return s == kafkatypes.KafkaVersionStatusDeprecated
			}), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, support versionSupport) error {
			switch support {
			case versionEnded:
				setWave2Finding(out, r.ID, mskCodeBrokerOutdated, nil)
			case versionUnlisted:
				return notInspected(checkVersionUnlisted)
			}
			return nil
		},
	},
}

// mskDescribeCluster is a provisioned cluster's DescribeClusterV2 answer, read
// once per cluster for every signal that judges it; a serverless cluster
// answers nil.
func mskDescribeCluster(ctx context.Context, p SignalPass, r resource.Resource) (*kafkatypes.Provisioned, error) {
	return passOnce(ctx, p, "msk/describe/"+r.ID, func(ctx context.Context) (*kafkatypes.Provisioned, error) {
		if p.Clients.MSK == nil {
			return nil, nil
		}
		out, err := p.Clients.MSK.DescribeClusterV2(ctx, &kafkasvc.DescribeClusterV2Input{ClusterArn: aws.String(mskClusterARN(r))})
		if err != nil {
			return nil, err
		}
		if out.ClusterInfo == nil {
			return nil, UnusableAnswerErr{Call: "DescribeClusterV2", Field: "cluster info"}
		}
		return out.ClusterInfo.Provisioned, nil
	})
}

// mskKafkaVersions reads every Apache Kafka version MSK lists, with its
// status, keyed by version. One call for the whole run: the status belongs to
// the version, not to a cluster.
func mskKafkaVersions(ctx context.Context, api KafkaListKafkaVersionsAPI) (map[string]kafkatypes.KafkaVersionStatus, error) {
	versions, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]kafkatypes.KafkaVersion, *string, error) {
		out, err := api.ListKafkaVersions(ctx, &kafkasvc.ListKafkaVersionsInput{NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.KafkaVersions, out.NextToken, nil
	})
	if err == nil && !complete {
		err = errPageCap
	}
	listed := make(map[string]kafkatypes.KafkaVersionStatus, len(versions))
	for _, v := range versions {
		if key := aws.ToString(v.Version); key != "" && v.Status != "" {
			listed[key] = v.Status
		}
	}
	return listed, err
}

// mskClientBrokerWord names a client-broker setting that is not TLS only.
func mskClientBrokerWord(cb kafkatypes.ClientBroker) string {
	switch cb {
	case kafkatypes.ClientBrokerPlaintext:
		return "plaintext"
	case kafkatypes.ClientBrokerTlsPlaintext:
		return "TLS or plaintext"
	default:
		return "not set"
	}
}

// mskPublicAccessOn is the one PublicAccess.Type value that means the brokers
// carry their own public addresses; every other value, including DISABLED,
// keeps them inside the VPC.
const mskPublicAccessOn = "SERVICE_PROVIDED_EIPS"
