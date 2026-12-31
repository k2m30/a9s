// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/backup"
	backuptypes "github.com/aws/aws-sdk-go-v2/service/backup/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// BackupPlanEnriched is a backup plan with its rules.
type BackupPlanEnriched struct {
	BackupPlanRow
	Rules []backuptypes.BackupRule `json:"Rules,omitempty" yaml:"Rules,omitempty"`
}

func enrichBackupPlan(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[BackupPlanEnriched]{
		id: func(p BackupPlanEnriched, _ resource.Resource) (string, error) {
			return firstID("backup plan has no ID", p.BackupPlanId)
		},
		reads: []detailRead[BackupPlanEnriched]{{
			op: "GetBackupPlan", members: []string{"Rules"},
			read: readWith(func(c *ServiceClients) any { return c.Backup }, func(ctx context.Context, api BackupGetBackupPlanAPI, id string, p *BackupPlanEnriched) error {
				out, err := api.GetBackupPlan(ctx, &backup.GetBackupPlanInput{BackupPlanId: &id})
				if err == nil && out.BackupPlan != nil {
					p.Rules = out.BackupPlan.Rules
				}
				return err
			}),
		}},
	})
}
