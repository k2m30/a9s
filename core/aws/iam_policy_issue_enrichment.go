// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// iam_policy_issue_enrichment.go — Wave 2 issue enrichment for the policy resource type.
package aws

import (
	"context"
	"encoding/json"
	"strings"

	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/iampolicy"
	"github.com/k2m30/a9s/v3/core/resource"
)

// iam-policy canonical FindingCodes.
const (
	iamPolicyCodeAdminStar domain.FindingCode = "iam-policy.admin-star"
	iamPolicyCodePrivEsc   domain.FindingCode = "policy.privilege-escalation"
)

// EnrichIAMPolicy runs policySignals: GetPolicy + GetPolicyVersion per
// customer-managed policy to detect wildcard-admin policies.
//
// Findings:
//   - Policy document contains Statement with Effect=Allow, Action=*, Resource=* → "!" finding "admin star (allows * on *)"
//
// AWS-managed policies (account "aws", resource under "policy/") are skipped.
func EnrichIAMPolicy(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, policySignals...)
}

// policyARNOf resolves the policy ARN of a row — from RawStruct, or from the
// ID when that is an ARN (tests and demo mode set it directly) — and is empty
// for a row with none and for an AWS-managed policy, which the account cannot
// edit: its document tells an operator nothing they can act on.
func policyARNOf(r resource.Resource) string {
	policyARN, _ := extractIAMPolicyARN(r)
	if policyARN == "" && strings.HasPrefix(r.ID, "arn:") {
		policyARN = r.ID
	}
	if _, awsOwned := awsManagedPolicy(policyARN); awsOwned {
		return ""
	}
	return policyARN
}

// policyDocument is the decoded document one policy's read returned; read is
// false when the session has no IAM client.
type policyDocument struct {
	read bool
	body any
}

var policySignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[policyDocument]{
		Name:    "GetPolicy and GetPolicyVersion",
		Codes:   []domain.FindingCode{iamPolicyCodeAdminStar, iamPolicyCodePrivEsc},
		Fields:  []string{"risk"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return policyARNOf(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (policyDocument, error) {
			if p.Clients.IAM == nil {
				return policyDocument{}, nil
			}
			doc, err := managedPolicyDocument(ctx, p.Clients, policyARNOf(r))
			return policyDocument{read: true, body: doc}, err
		},
		Judge: func(result *IssueEnricherResult, r resource.Resource, d policyDocument) error {
			if !d.read {
				return nil
			}
			riskVal := ""
			var undecided error
			// The orphan finding itself is wave1 (orphanUnattachedPolicyFinding);
			// only the Risk column value is decided here, by the same predicate.
			if p, ok := policyStructOf(r); ok && policyUnused(p) {
				riskVal = riskUnattached
			}
			if isAdminStarPolicy(d.body) {
				riskVal = riskAdminPolicy
				setWave2Finding(result, r.ID, iamPolicyCodeAdminStar, []domain.DetailRow{
					{Label: "Allowed actions", Value: "all (*)", Tier: "!"},
					{Label: "On resources", Value: "all (*)", Tier: "!"},
				})
			} else if combos, decided := policyPrivEscCombos(d.body); len(combos) > 0 {
				// An admin policy matches nearly every combination; reporting it
				// twice would say the same thing in two voices, so admin wins.
				riskVal = riskPrivEsc
				setWave2Finding(result, r.ID, iamPolicyCodePrivEsc, privEscComboRows(combos))
			} else if !decided {
				undecided = notInspected(checkPolicyScopeUnresolved)
			}
			result.FieldUpdates[r.ID] = map[string]string{
				"risk": riskVal,
			}
			return undecided
		},
	},
}

// extractIAMPolicyARN extracts the ARN from a resource whose RawStruct is an iamtypes.Policy
// or a PolicyEnriched wrapper. Returns ("", false) if the type is unrecognized or ARN is nil.
func extractIAMPolicyARN(r resource.Resource) (string, bool) {
	p, ok := policyStructOf(r)
	if !ok || p.Arn == nil {
		return "", false
	}
	return *p.Arn, true
}

// policyStructOf returns the IAM Policy a policy row carries, bare or wrapped
// with its document.
func policyStructOf(r resource.Resource) (iamtypes.Policy, bool) {
	switch p := r.RawStruct.(type) {
	case iamtypes.Policy:
		return p, true
	case PolicyEnriched:
		return p.Policy, true
	}
	return iamtypes.Policy{}, false
}

// parsePolicyDoc runs a decoded policy document through the one policy
// parse. FetchManagedPolicyDocument hands back the unmarshalled document, so
// the round trip keeps every question about it — admin, privilege
// escalation — on iampolicy, which accepts both a Statement array and the
// bare Statement object AWS allows.
func parsePolicyDoc(doc any) (iampolicy.Document, bool) {
	if doc == nil {
		return iampolicy.Document{}, false
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return iampolicy.Document{}, false
	}
	parsed, err := parsePolicy(string(raw))
	if err != nil {
		return iampolicy.Document{}, false
	}
	return parsed, true
}

// isAdminStarPolicy reports whether a decoded policy document grants
// unrestricted admin access (Effect=Allow + Action=* + Resource=*).
func isAdminStarPolicy(doc any) bool {
	parsed, ok := parsePolicyDoc(doc)
	return ok && parsed.IsAdmin()
}

// policyPrivEscCombos runs the decoded policy document through iampolicy's
// privilege-escalation matcher, and says whether its answer is decided.
func policyPrivEscCombos(doc any) ([]string, bool) {
	parsed, ok := parsePolicyDoc(doc)
	if !ok {
		return nil, true
	}
	return parsed.Escalation(nil)
}

// privEscComboRows lists the matched combinations. The sink bounds the list.
func privEscComboRows(combos []string) []domain.DetailRow {
	rows := make([]domain.DetailRow, 0, len(combos))
	for _, c := range combos {
		rows = append(rows, domain.DetailRow{Label: "Combo", Value: c, Tier: "!"})
	}
	return rows
}
