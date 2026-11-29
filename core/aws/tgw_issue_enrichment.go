// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// tgw_issue_enrichment.go — Wave 2 issue enrichment for the tgw resource type.
package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// tgw canonical FindingCodes.
const (
	tgwCodeAttachmentFailed       domain.FindingCode = "tgw.attachment-failed"
	tgwCodeAttachmentTransitional domain.FindingCode = "tgw.attachment-transitional"
)

// EnrichTGWAttachments runs tgwSignals: DescribeTransitGatewayAttachments per
// TGW (per-TGW pagination up to PerParentPageCap pages), raising a Finding for
// any TGW with attachments in a failed or transitional state.
// Severity "!" for failed/failing/rejected/rejecting; severity "~" for
// modifying/rollingBack and for pendingAcceptance older than tgwPendingAcceptanceGraceHours.
// When multiple issues exist on the same TGW, the worst severity ("!") takes precedence.
func EnrichTGWAttachments(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, tgwSignals...)
}

// tgwAttachments is the attachments one gateway's read returned; read is
// false when the session has no EC2 client.
type tgwAttachments struct {
	read bool
	list []ec2types.TransitGatewayAttachment
}

var tgwSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[tgwAttachments]{
		Name:   "DescribeTransitGatewayAttachments",
		Codes:  []domain.FindingCode{tgwCodeAttachmentFailed, tgwCodeAttachmentTransitional},
		Fields: []string{"att_status"},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (tgwAttachments, error) {
			if p.Clients.EC2 == nil {
				return tgwAttachments{}, nil
			}
			list, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ec2types.TransitGatewayAttachment, *string, error) {
				out, err := p.Clients.EC2.DescribeTransitGatewayAttachments(ctx, &ec2svc.DescribeTransitGatewayAttachmentsInput{
					Filters: []ec2types.Filter{
						{Name: aws.String("transit-gateway-id"), Values: []string{r.ID}},
					},
					NextToken: token,
				})
				if err != nil {
					return nil, nil, err
				}
				return out.TransitGatewayAttachments, out.NextToken, nil
			})
			if err == nil && !complete {
				err = errPageCap
			}
			return tgwAttachments{read: true, list: list}, err
		},
		Judge: judgeTGWAttachments,
	},
}

func judgeTGWAttachments(result *IssueEnricherResult, r resource.Resource, a tgwAttachments) error {
	if !a.read {
		return nil
	}
	tgwID := r.ID
	// One finding per condition, every attachment in that condition a row:
	// a gateway with three failed attachments has three to fix, and naming
	// only the worst of them leaves the other two unsayable.
	attRows := map[domain.FindingCode][]domain.DetailRow{}
	issueCount := 0
	for _, att := range a.list {
		attID := ""
		if att.TransitGatewayAttachmentId != nil {
			attID = *att.TransitGatewayAttachmentId
		}
		state := string(att.State)
		humanState := domain.HumanizeStatusPhrase(state)
		code := domain.FindingCode("")
		switch state {
		case "failed", "failing", "rejected", "rejecting":
			code = tgwCodeAttachmentFailed
		case "pendingAcceptance":
			// The owning account has a request waiting, which is the
			// normal first minutes of every cross-account attachment.
			// Only one left sitting is something to chase.
			if att.CreationTime == nil || time.Since(*att.CreationTime) <= tgwPendingAcceptanceGraceHours*time.Hour {
				continue
			}
			code = tgwCodeAttachmentTransitional
		case "modifying", "rollingBack":
			code = tgwCodeAttachmentTransitional
		default:
			continue
		}
		tier := tierOf(code)
		issueCount++
		attRows[code] = append(attRows[code],
			domain.DetailRow{Label: "Attachment", Value: attID, Tier: tier},
			domain.DetailRow{Label: "State", Value: humanState, Tier: tier})
	}
	attStatusVal := ""
	if issueCount > 0 {
		attStatusVal = fmt.Sprintf("%d issues", issueCount)
	}
	result.FieldUpdates[tgwID] = map[string]string{
		"att_status": attStatusVal,
	}
	for _, c := range []domain.FindingCode{tgwCodeAttachmentFailed, tgwCodeAttachmentTransitional} {
		if rows := attRows[c]; len(rows) > 0 {
			setWave2Finding(result, tgwID, c, rows)
		}
	}
	return nil
}
