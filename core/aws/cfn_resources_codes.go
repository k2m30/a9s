// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

// CloudFormation stack-resource findings: the cfn_resources state table
// raises one per ResourceStatus value that is not a completed operation, in
// the class the stack table gives the same status.
const (
	CodeCfnResourceFailed       domain.FindingCode = "cfn-resource.broken.failed"
	CodeCfnResourceRollback     domain.FindingCode = "cfn-resource.broken.rollback"
	CodeCfnResourceInProgress   domain.FindingCode = "cfn-resource.warn.in_progress"
	CodeCfnResourceDeleting     domain.FindingCode = "cfn-resource.warn.deleting"
	CodeCfnResourceDeleted      domain.FindingCode = "cfn-resource.dim.deleted"
	CodeCfnResourceUnrecognised domain.FindingCode = "cfn-resource.unrecognised"
)
