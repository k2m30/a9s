// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// msk_issue_enrichment.go — Wave 2 issue enrichment for the msk resource type.
package aws

import (
	"context"
	"errors"
	"sync"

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

// EnrichMSKCluster calls DescribeClusterV2 per provisioned MSK cluster (cap EnrichmentCap)
// and raises findings for:
//   - a broker Kafka version ListKafkaVersions reports DEPRECATED → "~"
//     "broker software outdated"; a version it does not list, or a failed
//     read, leaves the cluster not inspected (versionSupportIn)
//   - EncryptionInTransit.ClientBroker not "TLS" → "~" "encryption in transit not enforced"
//
// Serverless clusters (Provisioned==nil) are skipped. Per-cluster errors → Truncated.
func EnrichMSKCluster(ctx context.Context, clients *ServiceClients, resources []resource.Resource, _ resource.ResourceCache) (IssueEnricherResult, error) {
	result := IssueEnricherResult{
		Findings:     make(map[string][]domain.Finding),
		TruncatedIDs: make(map[string]string),
	}
	if clients.MSK == nil {
		return result, nil
	}
	var failures, versionFailures []Failure
	total := 0
	resources = capAtEnrichmentCap(&result, resources, nil, resourceIDsOf)
	versionsAPI, hasVersionsAPI := clients.MSK.(KafkaListKafkaVersionsAPI)
	var kafkaVersions map[string]kafkatypes.KafkaVersionStatus
	var versionsErr error
	if hasVersionsAPI && len(resources) > 0 {
		kafkaVersions, versionsErr = mskKafkaVersions(ctx, versionsAPI)
	}
	var mu sync.Mutex
	loopErr := ForEachRow(ctx, &result, resourceIDs(resources), EnrichmentParallelism, func(i int) {
		r := resources[i]
		// DescribeClusterV2 requires the cluster ARN. The msk fetcher (msk.go)
		// sets ID = cluster name and stores the ARN in Fields["cluster_arn"].
		// Passing r.ID errors with ValidationError.
		clusterARN := r.Fields["cluster_arn"]
		if clusterARN == "" {
			return
		}
		mu.Lock()
		total++
		mu.Unlock()
		out, err := clients.MSK.DescribeClusterV2(ctx, &kafkasvc.DescribeClusterV2Input{
			ClusterArn: aws.String(clusterARN),
		})
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			MarkSkipped(&result, r.ID, &failures, err)
			return
		}
		if out.ClusterInfo == nil {
			MarkSkipped(&result, r.ID, &failures, UnusableAnswerErr{Call: "DescribeClusterV2", Field: "cluster info"})
			return
		}
		prov := out.ClusterInfo.Provisioned
		if prov == nil {
			return
		}
		if sw := prov.CurrentBrokerSoftwareInfo; sw != nil && aws.ToString(sw.KafkaVersion) != "" {
			switch versionSupportIn(kafkaVersions, versionsErr, *sw.KafkaVersion, func(s kafkatypes.KafkaVersionStatus) bool {
				return s == kafkatypes.KafkaVersionStatusDeprecated
			}) {
			case versionEnded:
				setWave2Finding(&result, r.ID, mskCodeBrokerOutdated, nil)
			case versionUnread:
				if versionsErr == nil {
					markUninspected(&result, r.ID, "ListKafkaVersions")
				} else {
					MarkSkipped(&result, r.ID, &versionFailures, versionsErr)
				}
			case versionUnlisted:
				markUninspected(&result, r.ID, checkVersionUnlisted)
			}
		}
		// Check encryption in transit — independently evaluated from the broker
		// version check above; setWave2Finding is append-style, so both
		// conditions surface as separate findings when both hold.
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
				setWave2Finding(&result, r.ID, mskCodeEncryptionNotTLS, rows)
			}
		}
		// A nil anywhere down either chain is unknown, not misconfigured.
		if bng := prov.BrokerNodeGroupInfo; bng != nil &&
			bng.ConnectivityInfo != nil &&
			bng.ConnectivityInfo.PublicAccess != nil &&
			aws.ToString(bng.ConnectivityInfo.PublicAccess.Type) == mskPublicAccessOn {
			setWave2Finding(&result, r.ID, mskCodePublicAccess, nil)
		}
		if ca := prov.ClientAuthentication; ca != nil &&
			ca.Unauthenticated != nil &&
			aws.ToBool(ca.Unauthenticated.Enabled) {
			setWave2Finding(&result, r.ID, mskCodeUnauthenticated, nil)
		}
	})

	return result, errors.Join(loopErr, AggregateFailures("DescribeClusterV2", failures, total), AggregateFailures("ListKafkaVersions", versionFailures, total))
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
