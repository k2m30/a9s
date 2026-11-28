// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

// Glue job-run findings: the glue_runs state table raises one per
// JobRunState value that is not SUCCEEDED.
const (
	CodeGlueRunFailed       domain.FindingCode = "glue-run.broken.failed"
	CodeGlueRunTimeout      domain.FindingCode = "glue-run.broken.timeout"
	CodeGlueRunError        domain.FindingCode = "glue-run.broken.error"
	CodeGlueRunExpired      domain.FindingCode = "glue-run.broken.expired"
	CodeGlueRunRunning      domain.FindingCode = "glue-run.warn.running"
	CodeGlueRunStarting     domain.FindingCode = "glue-run.warn.starting"
	CodeGlueRunStopping     domain.FindingCode = "glue-run.warn.stopping"
	CodeGlueRunWaiting      domain.FindingCode = "glue-run.warn.waiting"
	CodeGlueRunStopped      domain.FindingCode = "glue-run.dim.stopped"
	CodeGlueRunUnrecognised domain.FindingCode = "glue-run.unrecognised"
)
