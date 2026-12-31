// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fakes

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"

	"github.com/k2m30/a9s/v3/core/demo/fixtures"
)

// MSKFake implements aws.MSKAPI against fixture data loaded at construction time.
type MSKFake struct {
	fix *fixtures.MSKFixtures
}

// NewMSK constructs an MSKFake backed by fixture data from the fixtures package.
func NewMSK() *MSKFake {
	return &MSKFake{fix: fixtures.NewMSKFixtures()}
}

func (f *MSKFake) ListClustersV2(_ context.Context, _ *kafka.ListClustersV2Input, _ ...func(*kafka.Options)) (*kafka.ListClustersV2Output, error) {
	return &kafka.ListClustersV2Output{ClusterInfoList: f.fix.Clusters}, nil
}

// DescribeClusterV2 returns the fixture-registered cluster matching the
// requested ClusterArn, backing EnrichMSKCluster's broker-version and
// encryption-in-transit checks (msk.broker-outdated / msk.encryption-not-tls).
func (f *MSKFake) DescribeClusterV2(_ context.Context, input *kafka.DescribeClusterV2Input, _ ...func(*kafka.Options)) (*kafka.DescribeClusterV2Output, error) {
	if input == nil || input.ClusterArn == nil {
		return &kafka.DescribeClusterV2Output{}, nil
	}
	for _, cluster := range f.fix.Clusters {
		if cluster.ClusterArn != nil && *cluster.ClusterArn == *input.ClusterArn {
			c := cluster
			return &kafka.DescribeClusterV2Output{ClusterInfo: &c}, nil
		}
	}
	return nil, &kafkatypes.NotFoundException{
		Message: notFoundMessage("Cluster", *input.ClusterArn),
	}
}

// GetBootstrapBrokers answers the cluster's broker strings.
func (f *MSKFake) GetBootstrapBrokers(_ context.Context, input *kafka.GetBootstrapBrokersInput, _ ...func(*kafka.Options)) (*kafka.GetBootstrapBrokersOutput, error) {
	arn := aws.ToString(input.ClusterArn)
	for _, cluster := range f.fix.Clusters {
		if aws.ToString(cluster.ClusterArn) != arn {
			continue
		}
		if out, ok := f.fix.BootstrapBrokers[arn]; ok {
			return out, nil
		}
		return &kafka.GetBootstrapBrokersOutput{
			BootstrapBrokerStringTls: aws.String("b-1." + aws.ToString(cluster.ClusterName) + ".q7x2ab.c3.kafka.us-east-1.amazonaws.com:9094"),
		}, nil
	}
	return nil, &kafkatypes.NotFoundException{Message: notFoundMessage("Cluster", arn)}
}

// ListKafkaVersions returns the fixture's Kafka versions and their status,
// backing EnrichMSKCluster's broker-version check (msk.broker-outdated).
func (f *MSKFake) ListKafkaVersions(_ context.Context, _ *kafka.ListKafkaVersionsInput, _ ...func(*kafka.Options)) (*kafka.ListKafkaVersionsOutput, error) {
	return &kafka.ListKafkaVersionsOutput{KafkaVersions: f.fix.KafkaVersions}, nil
}

// ListScramSecrets returns SCRAM secret ARNs for the given cluster from
// fixture data. Backs the msk:secrets related-panel pivot (checkMSKSecrets).
func (f *MSKFake) ListScramSecrets(_ context.Context, input *kafka.ListScramSecretsInput, _ ...func(*kafka.Options)) (*kafka.ListScramSecretsOutput, error) {
	var clusterArn string
	if input != nil && input.ClusterArn != nil {
		clusterArn = *input.ClusterArn
	}
	return &kafka.ListScramSecretsOutput{SecretArnList: f.fix.ScramSecretsByCluster[clusterArn]}, nil
}
