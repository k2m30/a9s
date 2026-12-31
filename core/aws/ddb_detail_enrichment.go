// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// TableEnriched wraps ddbtypes.TableDescription with what it can be restored
// to and who else its policy lets in.
type TableEnriched struct {
	*ddbtypes.TableDescription
	PointInTimeRecoveryDescription *ddbtypes.PointInTimeRecoveryDescription `json:"PointInTimeRecoveryDescription,omitempty" yaml:"PointInTimeRecoveryDescription,omitempty"`
	Policy                         any                                      `json:"Policy,omitempty" yaml:"Policy,omitempty"`
}

func enrichDDB(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[TableEnriched]{
		id: func(t TableEnriched, _ resource.Resource) (string, error) {
			if t.TableDescription == nil {
				return "", errors.New("table has no description")
			}
			return firstID("table has no name", t.TableName)
		},
		reads: []detailRead[TableEnriched]{
			{
				op: "DescribeContinuousBackups", members: []string{"PointInTimeRecoveryDescription"},
				read: readWith(func(c *ServiceClients) any { return c.DynamoDB }, func(ctx context.Context, api DynamoDBDescribeContinuousBackupsAPI, id string, t *TableEnriched) error {
					out, err := api.DescribeContinuousBackups(ctx, &dynamodb.DescribeContinuousBackupsInput{TableName: &id})
					if err == nil && out.ContinuousBackupsDescription != nil {
						t.PointInTimeRecoveryDescription = out.ContinuousBackupsDescription.PointInTimeRecoveryDescription
					}
					return err
				}),
			},
			{
				op: "GetResourcePolicy", members: []string{"Policy"}, absent: []string{"PolicyNotFoundException"},
				read: readWith(func(c *ServiceClients) any { return c.DynamoDB }, func(ctx context.Context, api DynamoDBGetResourcePolicyAPI, _ string, t *TableEnriched) error {
					out, err := api.GetResourcePolicy(ctx, &dynamodb.GetResourcePolicyInput{ResourceArn: t.TableArn})
					if err == nil && out.Policy != nil {
						t.Policy = parseJSONOrRaw(*out.Policy)
					}
					return err
				}),
			},
		},
	})
}
