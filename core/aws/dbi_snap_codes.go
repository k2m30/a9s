// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// dbi_snap_codes.go — canonical FindingCode constants for the dbi-snap
// resource type (RDS DB instance snapshot).
package aws

import (
	"slices"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
)

const (
	CodeDBISnapFailed       domain.FindingCode = "dbi-snap.broken.failed"
	CodeDBISnapIncompatible domain.FindingCode = "dbi-snap.broken.incompatible"

	CodeDBISnapCreating domain.FindingCode = "dbi-snap.warn.creating"

	// CodeDBISnapTransitional — a snapshot being copied or modified.
	CodeDBISnapTransitional domain.FindingCode = "dbi-snap.warn.transitional"
	CodeDBISnapDeleting     domain.FindingCode = "dbi-snap.warn.deleting"
	CodeDBISnapDeleted      domain.FindingCode = "dbi-snap.dim.deleted"
	CodeDBISnapUnencrypted  domain.FindingCode = "dbi-snap.warn.unencrypted"
	CodeDBISnapUnrecognised domain.FindingCode = "dbi-snap.unrecognised"
)

// The dbi-snap and dbc-snap state tables. Amazon RDS and DocumentDB type a
// snapshot's Status as a plain string. The RDS API Reference lists available,
// copying and creating for a DB cluster snapshot; the RDS service model's
// DBSnapshotAvailable, DBSnapshotDeleted and DBClusterSnapshot waiters name
// deleted, deleting, failed, incompatible-restore, incompatible-parameters,
// creating, modifying, rebooting and resetting-master-credentials; and the
// DeleteDBSnapshot response reports deleted. A value outside them raises the
// type's unrecognised finding.
var ( //nolint:gochecknoglobals // static AWS status partition
	snapNormalStates       = []string{"available"}
	snapCreatingStates     = []string{"creating"}
	snapTransitionalStates = []string{"copying", "modifying", "rebooting", "resetting-master-credentials"}
	snapDeletingStates     = []string{"deleting"}
	snapDeletedStates      = []string{"deleted"}
	snapFailedStates       = []string{"failed"}
	snapIncompatibleStates = []string{"incompatible-restore", "incompatible-parameters"}
	snapStatuses           = slices.Concat(snapNormalStates, snapCreatingStates, snapTransitionalStates, snapDeletingStates, snapDeletedStates, snapFailedStates, snapIncompatibleStates)

	// snapRestorableClasses are the classes of a snapshot that holds a
	// restorable copy, or will once it settles: its encryption and age are
	// worth judging. A failed or incompatible snapshot has nothing to restore.
	snapRestorableClasses = []catalog.LifecycleClass{catalog.LifecycleNormal, catalog.LifecycleTransitional}
)
