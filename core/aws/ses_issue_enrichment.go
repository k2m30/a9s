// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ses_issue_enrichment.go — Wave 2 issue enrichment for the ses resource type.
package aws

import (
	"context"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ses canonical FindingCodes.
const (
	sesCodeShutdown  domain.FindingCode = "ses.account-shutdown"
	sesCodeProbation domain.FindingCode = "ses.account-probation"
	sesCodeQuota     domain.FindingCode = "ses.quota-high"
	sesCodeDKIMOff   domain.FindingCode = "ses.dkim-off"
)

// EnrichSESAccount runs sesSignals: sesv2:GetAccount once (account-wide),
// whose single account-level finding every identity row carries, and
// GetEmailIdentity per identity for DKIM.
func EnrichSESAccount(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, sesSignals...)
}

// sesAccountAnswer is GetAccount's one finding, replicated onto every identity.
type sesAccountAnswer struct {
	code domain.FindingCode
	rows []domain.DetailRow
}

var sesSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[sesAccountAnswer]{
		Name:  "GetAccount",
		Codes: []domain.FindingCode{sesCodeShutdown, sesCodeProbation, sesCodeQuota},
		Account: func(ctx context.Context, p SignalPass) (map[string]sesAccountAnswer, error) {
			if p.Clients == nil || p.Clients.SESv2 == nil {
				return nil, nil
			}
			out, err := p.Clients.SESv2.GetAccount(ctx, &sesv2.GetAccountInput{})
			if err != nil {
				return nil, err
			}
			code, rows, ok := sesAccountFinding(out)
			if !ok {
				return nil, nil
			}
			answers := make(map[string]sesAccountAnswer, len(p.Rows))
			for _, r := range p.Rows {
				answers[r.ID] = sesAccountAnswer{code, rows}
			}
			return answers, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a sesAccountAnswer) error {
			if a.code != "" {
				setWave2Finding(out, r.ID, a.code, a.rows)
			}
			return nil
		},
	},
	// DKIM is per identity, not per account: one unsigned domain says nothing
	// about the others.
	&Signal[*sesv2.GetEmailIdentityOutput]{
		Name:  "GetEmailIdentity",
		Codes: []domain.FindingCode{sesCodeDKIMOff},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return r.ID != "" && rowAppliesAny("ses", r, sesCodeDKIMOff)
		},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*sesv2.GetEmailIdentityOutput, error) {
			if p.Clients == nil || p.Clients.SESv2 == nil {
				return nil, nil
			}
			return p.Clients.SESv2.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(r.ID)})
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, id *sesv2.GetEmailIdentityOutput) error {
			if id == nil || id.DkimAttributes != nil && id.DkimAttributes.SigningEnabled {
				return nil
			}
			setWave2Finding(out, r.ID, sesCodeDKIMOff, []domain.DetailRow{{Label: "DKIM signing", Value: "disabled", Tier: tierOf(sesCodeDKIMOff)}})
			return nil
		},
	},
}

// sesAccountFinding derives the single account-level finding from GetAccount output.
// Returns (code, rows, true) when a finding exists, or ("", nil, false)
// when the account is healthy and below the quota threshold.
//
// Per-account context lives in rows (Enforcement Status / Sent Last 24h /
// Max 24h Send), never in the finding's phrase.
func sesAccountFinding(out *sesv2.GetAccountOutput) (domain.FindingCode, []domain.DetailRow, bool) {
	if out == nil {
		return "", nil, false
	}

	enforcementStatus := ""
	if out.EnforcementStatus != nil {
		enforcementStatus = *out.EnforcementStatus
	}

	switch enforcementStatus {
	case "SHUTDOWN":
		return sesCodeShutdown, []domain.DetailRow{
			{Label: "Action", Value: "Open an AWS support case after fixing the underlying issue", Tier: "!"},
		}, true
	case "PROBATION":
		return sesCodeProbation, []domain.DetailRow{
			{Label: "Action", Value: "Reduce bounce/complaint rate before AWS suspends sending", Tier: "!"},
		}, true
	}

	if out.SendQuota != nil && out.SendQuota.Max24HourSend > 0 {
		sent := out.SendQuota.SentLast24Hours
		max := out.SendQuota.Max24HourSend
		if sent > 0.8*max {
			sentStr := strconv.FormatFloat(sent, 'f', -1, 64)
			maxStr := strconv.FormatFloat(max, 'f', -1, 64)
			return sesCodeQuota, []domain.DetailRow{
				{Label: "Sent Last 24h", Value: sentStr, Tier: "~"},
				{Label: "Max 24h Send", Value: maxStr},
			}, true
		}
	}

	return "", nil, false
}
