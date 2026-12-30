// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// vpc_issue_enrichment.go — Wave 2 issue enrichment for the vpc resource type.
package aws

import (
	"cmp"
	"context"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// vpc canonical FindingCodes.
const (
	vpcCodeNoFlowLogs domain.FindingCode = "vpc.no-flow-logs"
)

// EnrichVPCFlowLogs runs vpcSignals: DescribeFlowLogs per VPC, raising a
// finding when the VPC's traffic is not all logged (vpcFlowLogCoverage).
func EnrichVPCFlowLogs(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, vpcSignals...)
}

var vpcSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[vpcFlowLogAnswer]{
		Name:   "DescribeFlowLogs",
		Codes:  []domain.FindingCode{vpcCodeNoFlowLogs},
		Fields: []string{"flow_logs"},
		Read:   vpcFlowLogs,
		Judge: func(out *IssueEnricherResult, r resource.Resource, a vpcFlowLogAnswer) error {
			if !a.read {
				return nil
			}
			covered, rows := vpcFlowLogCoverage(r.ID, splitCSV(r.Fields["subnet_ids"]), a.logs)
			if !covered && a.open != nil {
				return a.open
			}
			if !covered && vpcSubnetsUnread(r) {
				return notInspected(checkListIncomplete("subnet"))
			}
			flowLogsVal := strconv.FormatBool(covered)
			if !covered {
				if !vpcSharedFromAnotherAccount(r, a.ownAccount) {
					setWave2Finding(out, r.ID, vpcCodeNoFlowLogs, rows)
				}
			}
			out.FieldUpdates[r.ID] = map[string]string{"flow_logs": flowLogsVal}
			return nil
		},
	},
}

// vpcFlowLogAnswer is the flow logs one VPC's walk read, and what it left
// open; read is false when the session has no EC2 client.
type vpcFlowLogAnswer struct {
	read       bool
	ownAccount string
	logs       []ec2types.FlowLog
	open       error
}

func vpcSubnetsUnread(r resource.Resource) bool { return r.Fields["subnet_ids_unread"] == "true" }

// vpcFlowLogs reads the flow logs on the VPC and its subnets. A flow log
// attaches to a VPC, a subnet or a network interface, and all three write the
// same records, so asking only about the VPC's own id reports a VPC whose
// subnets are fully covered as capturing nothing. The subnet ids come off the
// row the fetcher built; a row whose subnets were not read is asked about the
// VPC alone, which can prove a flow log but never its absence.
func vpcFlowLogs(ctx context.Context, p SignalPass, r resource.Resource) (vpcFlowLogAnswer, error) {
	api, ok := p.Clients.EC2.(EC2DescribeFlowLogsAPI)
	if !ok {
		return vpcFlowLogAnswer{}, nil
	}
	scopes := []string{r.ID}
	if !vpcSubnetsUnread(r) {
		scopes = append(scopes, splitCSV(r.Fields["subnet_ids"])...)
	}
	logs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.FlowLog, *string, error) {
		out, err := api.DescribeFlowLogs(ctx, &ec2svc.DescribeFlowLogsInput{
			Filter: []ec2types.Filter{
				{Name: aws.String("resource-id"), Values: scopes},
			},
			NextToken: token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.FlowLogs, out.NextToken, nil
	})
	return vpcFlowLogAnswer{read: true, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore()), logs: logs, open: walkErr(complete, err)}, nil
}

// vpcSharedFromAnotherAccount reports whether the VPC is owned by another
// account and shared into this one through AWS RAM: only the owner can create
// a flow log on it, so its flow logs are not this account's to fix. A VPC
// whose owner or whose session account is unknown is judged as the
// account's own.
func vpcSharedFromAnotherAccount(r resource.Resource, ownAccount string) bool {
	vpc, _ := assertStruct[ec2types.Vpc](r.RawStruct)
	owner := aws.ToString(vpc.OwnerId)
	return owner != "" && ownAccount != "" && owner != ownAccount
}

// vpcFlowLogCoverage reports whether the VPC's traffic is logged: by a
// delivering flow log on the VPC itself, or by one on every subnet. A flow
// log delivers when it is ACTIVE and its DeliverLogsStatus is not FAILED; an
// ACTIVE one whose delivery fails writes nothing. When not covered, rows name
// what is missing: the subnets without one, and each failing delivery's
// error.
func vpcFlowLogCoverage(vpcID string, subnetIDs []string, flowLogs []ec2types.FlowLog) (bool, []domain.DetailRow) {
	delivering := map[string]bool{}
	var rows []domain.DetailRow
	for _, fl := range flowLogs {
		if aws.ToString(fl.FlowLogStatus) != "ACTIVE" {
			continue
		}
		if aws.ToString(fl.DeliverLogsStatus) == "FAILED" {
			rows = append(rows, domain.DetailRow{Label: "Delivery failing", Value: aws.ToString(fl.ResourceId) + ": " + cmp.Or(aws.ToString(fl.DeliverLogsErrorMessage), "no error message"), Tier: tierOf(vpcCodeNoFlowLogs)})
			continue
		}
		delivering[aws.ToString(fl.ResourceId)] = true
	}
	if delivering[vpcID] {
		return true, nil
	}
	logged := 0
	for _, id := range subnetIDs {
		if delivering[id] {
			logged++
		}
	}
	if len(subnetIDs) > 0 && logged == len(subnetIDs) {
		return true, nil
	}
	if logged > 0 {
		rows = append(rows, domain.DetailRow{Label: "Subnets logged", Value: fmt.Sprintf("%d of %d", logged, len(subnetIDs)), Tier: tierOf(vpcCodeNoFlowLogs)})
	}
	return false, rows
}
