// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

// ASG scaling-activity findings: the asg_activities state table raises one
// per StatusCode value that is not Successful.
const (
	CodeAsgActivityFailed       domain.FindingCode = "asg-activity.broken.failed"
	CodeAsgActivityCancelled    domain.FindingCode = "asg-activity.dim.cancelled"
	CodeAsgActivityInProgress   domain.FindingCode = "asg-activity.warn.in_progress"
	CodeAsgActivityUnrecognised domain.FindingCode = "asg-activity.unrecognised"
)
