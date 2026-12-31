// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sesv2types "github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// IdentityEnriched wraps sesv2types.IdentityInfo with the DNS records and
// checks its mail depends on.
type IdentityEnriched struct {
	sesv2types.IdentityInfo
	DkimAttributes     *sesv2types.DkimAttributes     `json:"DkimAttributes,omitempty" yaml:"DkimAttributes,omitempty"`
	MailFromAttributes *sesv2types.MailFromAttributes `json:"MailFromAttributes,omitempty" yaml:"MailFromAttributes,omitempty"`
	VerificationInfo   *sesv2types.VerificationInfo   `json:"VerificationInfo,omitempty" yaml:"VerificationInfo,omitempty"`
}

func enrichSES(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[IdentityEnriched]{
		id: func(i IdentityEnriched, _ resource.Resource) (string, error) {
			return firstID("identity has no name", i.IdentityName)
		},
		reads: []detailRead[IdentityEnriched]{{
			op: "GetEmailIdentity", members: []string{"DkimAttributes", "MailFromAttributes", "VerificationInfo"},
			read: readWith(func(c *ServiceClients) any { return c.SESv2 }, func(ctx context.Context, api SESv2GetEmailIdentityAPI, id string, i *IdentityEnriched) error {
				out, err := api.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: &id})
				if err == nil {
					i.DkimAttributes, i.MailFromAttributes, i.VerificationInfo = out.DkimAttributes, out.MailFromAttributes, out.VerificationInfo
				}
				return err
			}),
		}},
	})
}
