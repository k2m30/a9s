// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ddb_issue_enrichment.go — Wave 2 issue enrichment for the ddb resource type.
package aws

import (
	"cmp"
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ddb canonical FindingCodes.
const (
	ddbCodePITROff            domain.FindingCode = "ddb.pitr-off"
	ddbCodeCrossAccountPolicy domain.FindingCode = "ddb.cross-account-policy"
	ddbCodePublicPolicy       domain.FindingCode = "ddb.public-policy"
)

// ddbBackupTarget is what a backup selection is evaluated against for a
// table, for the backup pivot and the coverage finding alike.
var ddbBackupTarget = backupTargetFromFields("DescribeTable")

// EnrichDynamoDBPITR runs ddbSignals: whether a backup plan covers each
// table, DescribeContinuousBackups per table for a Finding when PITR is not
// enabled, and GetResourcePolicy per table for who the policy lets in.
// PITR severity is "~" (informational); PITR-disabled findings do not bump the
// menu badge.
func EnrichDynamoDBPITR(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ddbSignals...)
}

// ddbTableName is the name the table's own calls take.
func ddbTableName(r resource.Resource) string { return cmp.Or(r.Name, r.ID) }

// ddbPolicyAnswer is a table's resource policy: read is false when no policy
// is set or there is no client to ask.
type ddbPolicyAnswer struct {
	policy     string
	ownAccount string
	read       bool
}

var ddbSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// Coverage is judged whatever the table's own client is: a table is
	// selected by a plan or not, and the tag read it may need is skipped when
	// the client cannot make it.
	backupCoverageSignal(CodeDDBNotInBackupPlan, ddbBackupTarget, "ListTagsOfResource", func(c *ServiceClients) backupTagReader {
		if c.DynamoDB == nil {
			return nil
		}
		api, ok := c.DynamoDB.(DynamoDBListTagsOfResourceAPI)
		if !ok {
			return nil
		}
		return func(ctx context.Context, arn string) (map[string]string, error) {
			return dynamoDBTagsForARN(ctx, api, arn)
		}
	}),
	&Signal[*ddbtypes.PointInTimeRecoveryDescription]{
		Name:    "DescribeContinuousBackups",
		Proves:  true,
		Codes:   []domain.FindingCode{ddbCodePITROff},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ddbTableName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*ddbtypes.PointInTimeRecoveryDescription, error) {
			if p.Clients == nil || p.Clients.DynamoDB == nil {
				return nil, nil
			}
			out, err := p.Clients.DynamoDB.DescribeContinuousBackups(ctx, &dynamodb.DescribeContinuousBackupsInput{TableName: aws.String(ddbTableName(r))})
			if err != nil {
				return nil, goneIfNotFound(err)
			}
			if out.ContinuousBackupsDescription == nil || out.ContinuousBackupsDescription.PointInTimeRecoveryDescription == nil {
				return nil, UnusableAnswerErr{Call: "DescribeContinuousBackups", Field: "point-in-time recovery description"}
			}
			return out.ContinuousBackupsDescription.PointInTimeRecoveryDescription, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, pitr *ddbtypes.PointInTimeRecoveryDescription) error {
			if pitr != nil && string(pitr.PointInTimeRecoveryStatus) != "ENABLED" {
				setWave2Finding(out, r.ID, ddbCodePITROff, nil)
			}
			return nil
		},
	},
	// GetResourcePolicy takes the ARN only DescribeTable returns, so a table
	// without one stays uninspected on that call, the way backup coverage
	// marks it (backupTargetFromFields), at no place under the cap; the fetch
	// has already reported the failure. A table with no policy at all, the
	// common case, raises nothing.
	&Signal[ddbPolicyAnswer]{
		Name:    "GetResourcePolicy",
		Codes:   []domain.FindingCode{ddbCodeCrossAccountPolicy, ddbCodePublicPolicy},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ddbTableName(r) != "" },
		Free:    func(_ SignalPass, r resource.Resource) bool { return r.Fields["arn"] == "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (ddbPolicyAnswer, error) {
			if p.Clients == nil || p.Clients.DynamoDB == nil {
				return ddbPolicyAnswer{}, nil
			}
			if r.Fields["arn"] == "" {
				return ddbPolicyAnswer{}, notInspected("DescribeTable")
			}
			out, err := p.Clients.DynamoDB.GetResourcePolicy(ctx, &dynamodb.GetResourcePolicyInput{ResourceArn: aws.String(r.Fields["arn"])})
			switch {
			case isDDBPolicyAbsent(err):
				return ddbPolicyAnswer{}, nil
			case err != nil:
				return ddbPolicyAnswer{}, err
			}
			return ddbPolicyAnswer{policy: aws.ToString(out.Policy), ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore()), read: true}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ddbPolicyAnswer) error {
			if a.read {
				readPolicy("ddb", a.policy, a.ownAccount, r.Fields["arn"]).raise(out, r.ID)
			}
			return nil
		},
	},
}

// isDDBPolicyAbsent reports whether err is DynamoDB's way of saying the table
// has no resource policy — the normal case, not a failure. Matched on the
// error code rather than the modeled type so a response the SDK could not
// bind to *PolicyNotFoundException still classifies correctly.
func isDDBPolicyAbsent(err error) bool {
	if err == nil {
		return false
	}
	return ErrCodeIs(err, "PolicyNotFoundException")
}

// dynamoDBTagsForARN reads one table's tags. The call answers ten tags a page,
// so it walks the pages; a table whose tags run past the page cap is reported
// as unreadable rather than as carrying only the tags read so far, which would
// let a selection on a later tag read as no selection at all.
func dynamoDBTagsForARN(ctx context.Context, api DynamoDBListTagsOfResourceAPI, arn string) (map[string]string, error) {
	list, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ddbtypes.Tag, *string, error) {
		out, err := api.ListTagsOfResource(ctx, &dynamodb.ListTagsOfResourceInput{
			ResourceArn: aws.String(arn),
			NextToken:   token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.Tags, out.NextToken, nil
	})
	if err != nil {
		return nil, err
	}
	if !complete {
		return nil, errPageCap
	}
	tags := make(map[string]string, len(list))
	for _, t := range list {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return tags, nil
}
