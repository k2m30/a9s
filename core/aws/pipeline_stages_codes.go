// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

// CodePipeline stage-action findings: the pipeline_stages state table raises
// one per ActionExecutionStatus value that is not Succeeded.
const (
	CodePipelineActionFailed       domain.FindingCode = "pipeline-stage.broken.failed"
	CodePipelineActionInProgress   domain.FindingCode = "pipeline-stage.warn.in_progress"
	CodePipelineActionAbandoned    domain.FindingCode = "pipeline-stage.dim.abandoned"
	CodePipelineActionUnrecognised domain.FindingCode = "pipeline-stage.unrecognised"
)
