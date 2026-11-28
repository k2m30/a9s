// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// dbc_snap_codes.go — canonical FindingCode constants for the dbc-snap
// resource type (DocumentDB + Aurora DB cluster snapshot).
package aws

import "github.com/k2m30/a9s/v3/core/domain"

const (
	CodeDBCSnapFailed       domain.FindingCode = "dbc-snap.broken.failed"
	CodeDBCSnapIncompatible domain.FindingCode = "dbc-snap.broken.incompatible"

	CodeDBCSnapCreating domain.FindingCode = "dbc-snap.warn.creating"

	// CodeDBCSnapTransitional — a snapshot being copied or modified.
	CodeDBCSnapTransitional domain.FindingCode = "dbc-snap.warn.transitional"
	CodeDBCSnapDeleting     domain.FindingCode = "dbc-snap.warn.deleting"
	CodeDBCSnapDeleted      domain.FindingCode = "dbc-snap.dim.deleted"
	CodeDBCSnapUnrecognised domain.FindingCode = "dbc-snap.unrecognised"
	CodeDBCSnapManualUnused domain.FindingCode = "dbc-snap.warn.manual_unused"
	CodeDBCSnapUnencrypted  domain.FindingCode = "dbc-snap.warn.unencrypted"
)
