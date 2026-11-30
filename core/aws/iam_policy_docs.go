// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// iam_policy_docs.go owns IAM policy document fetch/decode helpers used by both iam_policy_detail_enrichment.go and iam_role_policies_detail_enrichment.go.
package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/k2m30/a9s/v3/core/iampolicy"
)

// FetchManagedPolicyDocument reads a managed policy's default document
// through the one versioned read (managedDocument) with no session cache: two
// API calls, GetPolicy for DefaultVersionId, then GetPolicyVersion.
func FetchManagedPolicyDocument(ctx context.Context, getPolAPI IAMGetPolicyAPI, getVerAPI IAMGetPolicyVersionAPI, policyArn string) (any, error) {
	return managedDocument(ctx, &PolicyDocumentCache{}, getPolAPI, getVerAPI, policyArn)
}

// getPolicy is GetPolicy's answer, refused when it names no default version:
// an answer that cannot name the document is never cached.
func getPolicy(ctx context.Context, api IAMGetPolicyAPI, policyArn string) (*iamtypes.Policy, error) {
	out, err := api.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(policyArn)})
	if err != nil {
		return nil, fmt.Errorf("GetPolicy: %w", err)
	}
	if out.Policy == nil || aws.ToString(out.Policy.DefaultVersionId) == "" {
		return nil, UnusableAnswerErr{Call: "GetPolicy", Field: "default version id"}
	}
	return out.Policy, nil
}

// policyVersionDoc is the document the policy detail shows and the version
// it is.
type policyVersionDoc struct {
	version  string
	document any
}

// ManagedVersionKey is the cache key of one version of a managed policy's
// document. A version never changes once IAM created it, so the entry is
// never replaced; which version is the default is GetPolicy's answer, cached
// under answerKey("policy", policyArn).
func ManagedVersionKey(policyArn, version string) string {
	return "managed:" + policyArn + "@" + version
}

// managedPolicyDocument is a managed policy's default document read through
// the session's policy document cache.
func managedPolicyDocument(ctx context.Context, clients *ServiceClients, policyArn string) (any, error) {
	return managedDocument(ctx, clients.PolicyDocs(), clients.IAM, clients.IAM, policyArn)
}

// managedDocument is the one read of a managed policy's default document:
// GetPolicy's answer, read once per docs unless the policy detail reads it
// again, names the version, and the document is that version's.
func managedDocument(ctx context.Context, docs *PolicyDocumentCache, getPolAPI IAMGetPolicyAPI, getVerAPI IAMGetPolicyVersionAPI, policyArn string) (any, error) {
	got, err := docs.load(ctx, answerKey("policy", policyArn), func(ctx context.Context) (any, error) {
		return getPolicy(ctx, getPolAPI, policyArn)
	})
	if err != nil {
		return nil, err
	}
	policy, _ := got.(*iamtypes.Policy)
	if policy == nil {
		return nil, UnusableAnswerErr{Call: "GetPolicy", Field: "default version id"}
	}
	return policyVersionDocument(ctx, docs, getVerAPI, policyArn, policy.DefaultVersionId)
}

// policyVersionDocument is one version's document, read once per docs.
func policyVersionDocument(ctx context.Context, docs *PolicyDocumentCache, api IAMGetPolicyVersionAPI, policyArn string, versionID *string) (any, error) {
	if aws.ToString(versionID) == "" {
		return nil, UnusableAnswerErr{Call: "GetPolicy", Field: "default version id"}
	}
	return docs.load(ctx, ManagedVersionKey(policyArn, *versionID), func(ctx context.Context) (any, error) {
		return fetchPolicyVersionDocument(ctx, api, policyArn, versionID)
	})
}

// fetchPolicyVersionDocument fetches and decodes one version of a managed
// policy, the default version GetPolicy names.
func fetchPolicyVersionDocument(ctx context.Context, getVerAPI IAMGetPolicyVersionAPI, policyArn string, versionID *string) (any, error) {
	if versionID == nil {
		return nil, UnusableAnswerErr{Call: "GetPolicy", Field: "default version id"}
	}
	verOut, err := getVerAPI.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{
		PolicyArn: aws.String(policyArn),
		VersionId: versionID,
	})
	if err != nil {
		return nil, fmt.Errorf("GetPolicyVersion: %w", err)
	}
	if verOut.PolicyVersion == nil || verOut.PolicyVersion.Document == nil {
		return nil, UnusableAnswerErr{Call: "GetPolicyVersion", Field: "policy document"}
	}
	return decodePolicyDocument(*verOut.PolicyVersion.Document)
}

// FetchInlinePolicyDocument fetches and decodes an inline role policy document.
func FetchInlinePolicyDocument(ctx context.Context, api IAMGetRolePolicyAPI, roleName, policyName string) (any, error) {
	out, err := api.GetRolePolicy(ctx, &iam.GetRolePolicyInput{
		RoleName:   aws.String(roleName),
		PolicyName: aws.String(policyName),
	})
	if err != nil {
		return nil, fmt.Errorf("GetRolePolicy: %w", err)
	}
	if out.PolicyDocument == nil {
		return nil, UnusableAnswerErr{Call: "GetRolePolicy", Field: "policy document"}
	}
	return decodePolicyDocument(*out.PolicyDocument)
}

func decodePolicyDocument(encoded string) (any, error) {
	var doc any
	if err := json.Unmarshal([]byte(iampolicy.Decode(encoded)), &doc); err != nil {
		return nil, fmt.Errorf("JSON parse: %w", err)
	}
	return doc, nil
}
