// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"errors"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/resource"
)

// KeyEnriched wraps kmstypes.KeyMetadata with who the key policy lets in and
// when the key rotates.
type KeyEnriched struct {
	*kmstypes.KeyMetadata
	Policy               any        `json:"Policy,omitempty" yaml:"Policy,omitempty"`
	KeyRotationEnabled   *bool      `json:"KeyRotationEnabled,omitempty" yaml:"KeyRotationEnabled,omitempty"`
	RotationPeriodInDays *int32     `json:"RotationPeriodInDays,omitempty" yaml:"RotationPeriodInDays,omitempty"`
	NextRotationDate     *time.Time `json:"NextRotationDate,omitempty" yaml:"NextRotationDate,omitempty"`
}

func enrichKMS(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	// The keys the background check asks about their rotation.
	rotates := false
	return enrichDetail(ctx, clients, res, detailEnrichSpec[KeyEnriched]{
		id: func(k KeyEnriched, _ resource.Resource) (string, error) {
			if k.KeyMetadata == nil {
				return "", errors.New("key has no metadata")
			}
			rotates = catalog.AppliesToRow("kms", kmsCodeRotationDisabled, res) && kmsKind(res) != kmsKindManualRotation
			return firstID("key has no ID", k.KeyId)
		},
		reads: []detailRead[KeyEnriched]{
			{
				op: "GetKeyPolicy", members: []string{"Policy"},
				read: readWith(func(c *ServiceClients) any { return c.KMS }, func(ctx context.Context, api KMSGetKeyPolicyAPI, id string, k *KeyEnriched) error {
					policy, err := kmsKeyPolicy(ctx, api, id)
					if err == nil && policy != "" {
						k.Policy = parseJSONOrRaw(policy)
					}
					return err
				}),
			},
			{
				op: "GetKeyRotationStatus", members: []string{"KeyRotationEnabled", "RotationPeriodInDays", "NextRotationDate"},
				read: readWith(func(c *ServiceClients) any { return c.KMS }, func(ctx context.Context, api KMSGetKeyRotationStatusAPI, id string, k *KeyEnriched) error {
					if !rotates {
						return nil
					}
					out, err := api.GetKeyRotationStatus(ctx, &kms.GetKeyRotationStatusInput{KeyId: &id})
					if err == nil {
						k.KeyRotationEnabled, k.RotationPeriodInDays, k.NextRotationDate = &out.KeyRotationEnabled, out.RotationPeriodInDays, out.NextRotationDate
					}
					return err
				}),
			},
		},
	})
}
