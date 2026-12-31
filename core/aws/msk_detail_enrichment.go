// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"reflect"

	"github.com/aws/aws-sdk-go-v2/service/kafka"
	kafkatypes "github.com/aws/aws-sdk-go-v2/service/kafka/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// MSKClusterEnriched wraps kafkatypes.Cluster with the addresses a client
// connects to, by the name AWS gives each.
type MSKClusterEnriched struct {
	kafkatypes.Cluster
	BootstrapBrokers map[string]string `json:"BootstrapBrokers,omitempty" yaml:"BootstrapBrokers,omitempty"`
}

func enrichMSK(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[MSKClusterEnriched]{
		id: func(c MSKClusterEnriched, _ resource.Resource) (string, error) {
			return firstID("cluster has no ARN", c.ClusterArn)
		},
		reads: []detailRead[MSKClusterEnriched]{{
			op: "GetBootstrapBrokers", members: []string{"BootstrapBrokers"},
			read: readWith(func(c *ServiceClients) any { return c.MSK }, func(ctx context.Context, api MSKGetBootstrapBrokersAPI, id string, c *MSKClusterEnriched) error {
				out, err := api.GetBootstrapBrokers(ctx, &kafka.GetBootstrapBrokersInput{ClusterArn: &id})
				if err == nil {
					c.BootstrapBrokers = stringMembers(*out)
				}
				return err
			}),
		}},
	})
}

// stringMembers is every *string member of an SDK struct that holds a
// non-empty string.
func stringMembers(out any) map[string]string {
	v := reflect.ValueOf(out)
	found := map[string]string{}
	for i := range v.NumField() {
		if !v.Type().Field(i).IsExported() {
			continue
		}
		if s, ok := v.Field(i).Interface().(*string); ok && s != nil && *s != "" {
			found[v.Type().Field(i).Name] = *s
		}
	}
	return found
}
