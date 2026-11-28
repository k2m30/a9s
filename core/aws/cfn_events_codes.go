// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

// CloudFormation stack-event findings: the cfn_events state table raises one
// per event status that is not a completed operation, in the class the stack
// table gives the same status.
const (
	CodeCfnEventFailed       domain.FindingCode = "cfn-event.broken.failed"
	CodeCfnEventRollback     domain.FindingCode = "cfn-event.broken.rollback"
	CodeCfnEventInProgress   domain.FindingCode = "cfn-event.warn.in_progress"
	CodeCfnEventDeleting     domain.FindingCode = "cfn-event.warn.deleting"
	CodeCfnEventDeleted      domain.FindingCode = "cfn-event.dim.deleted"
	CodeCfnEventUnrecognised domain.FindingCode = "cfn-event.unrecognised"
)
