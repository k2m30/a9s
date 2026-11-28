// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

// SFN execution-status findings: the sfn_executions state table raises one
// per ExecutionStatus value that is not SUCCEEDED.
const (
	CodeSFNExecutionFailed         domain.FindingCode = "sfn-execution.broken.failed"
	CodeSFNExecutionTimedOut       domain.FindingCode = "sfn-execution.broken.timed_out"
	CodeSFNExecutionAborted        domain.FindingCode = "sfn-execution.dim.aborted"
	CodeSFNExecutionRunning        domain.FindingCode = "sfn-execution.warn.running"
	CodeSFNExecutionPendingRedrive domain.FindingCode = "sfn-execution.warn.pending_redrive"
	CodeSFNExecutionUnrecognised   domain.FindingCode = "sfn-execution.unrecognised"
)
