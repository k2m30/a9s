// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// kms_issue_enrichment.go — Wave 2 issue enrichment for the kms resource type.
package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// kms canonical FindingCodes.
const (
	kmsCodeRotationDisabled   domain.FindingCode = "kms.rotation-disabled"
	kmsCodePublicPolicy       domain.FindingCode = "kms.public-policy"
	kmsCodeCrossAccountPolicy domain.FindingCode = "kms.cross-account-policy"
)

// EnrichKMSRotation runs kmsSignals: GetKeyPolicy and GetKeyRotationStatus
// for each customer-managed key, returning a Finding when key rotation is not
// enabled.
// Severity is "~" (informational) — rotation-disabled is an informational
// finding, not a "!" issue.
// A key of a kind the findings do not apply to is not read. A per-key error
// marks the key not inspected.
func EnrichKMSRotation(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, kmsSignals...)
}

// kmsPolicyAnswer is the key policy one key's read returned; read is false
// when the session has no client that serves it.
type kmsPolicyAnswer struct {
	read       bool
	ownAccount string
	policy     string
}

// kmsRotationAnswer is whether rotation is on for one key; read is false when
// the session has no KMS client.
type kmsRotationAnswer struct {
	read    bool
	enabled bool
}

var kmsSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[kmsPolicyAnswer]{
		Name:   "GetKeyPolicy",
		Proves: true,
		Codes:  []domain.FindingCode{kmsCodePublicPolicy, kmsCodeCrossAccountPolicy},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return rowAppliesAny("kms", r, kmsCodePublicPolicy, kmsCodeCrossAccountPolicy)
		},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (kmsPolicyAnswer, error) {
			api, ok := p.Clients.KMS.(KMSGetKeyPolicyAPI)
			if !ok {
				return kmsPolicyAnswer{}, nil
			}
			policy, err := kmsKeyPolicy(ctx, api, r.ID)
			return kmsPolicyAnswer{read: true, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore()), policy: policy}, goneIfNotFound(err)
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a kmsPolicyAnswer) error {
			if a.read {
				readPolicy("kms", a.policy, a.ownAccount, r.Fields["arn"]).raise(out, r.ID)
			}
			return nil
		},
	},
	&Signal[kmsRotationAnswer]{
		Name:   "GetKeyRotationStatus",
		Codes:  []domain.FindingCode{kmsCodeRotationDisabled},
		Fields: []string{"rotation_enabled"},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return catalog.AppliesToRow("kms", kmsCodeRotationDisabled, r)
		},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (kmsRotationAnswer, error) {
			if p.Clients.KMS == nil {
				return kmsRotationAnswer{}, nil
			}
			if kmsKind(r) == kmsKindManualRotation {
				return kmsRotationAnswer{read: true}, nil
			}
			out, err := p.Clients.KMS.GetKeyRotationStatus(ctx, &kms.GetKeyRotationStatusInput{KeyId: aws.String(r.ID)})
			if err != nil {
				return kmsRotationAnswer{}, err
			}
			return kmsRotationAnswer{read: true, enabled: out.KeyRotationEnabled}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a kmsRotationAnswer) error {
			if !a.read {
				return nil
			}
			rotationVal := "false"
			if a.enabled {
				rotationVal = "true"
			} else {
				setWave2Finding(out, r.ID, kmsCodeRotationDisabled, nil)
			}
			out.FieldUpdates[r.ID] = map[string]string{"rotation_enabled": rotationVal}
			return nil
		},
	},
}

func kmsKeyPolicy(ctx context.Context, api KMSGetKeyPolicyAPI, keyID string) (string, error) {
	out, err := api.GetKeyPolicy(ctx, &kms.GetKeyPolicyInput{
		KeyId:      aws.String(keyID),
		PolicyName: aws.String("default"),
	})
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", nil
	}
	return aws.ToString(out.Policy), nil
}
