// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fixtures provides DocumentDB cluster fixture data for the DocDB fake.
package fixtures

import (
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	docdbtypes "github.com/aws/aws-sdk-go-v2/service/docdb/types"
)

// DocDBSharedSnapID is the DocumentDB snapshot shared with one account.
const DocDBSharedSnapID = "pre-upgrade-dbc-snap"

// DBCFixtures holds all DocumentDB cluster domain objects served by the fake.
type DBCFixtures struct {
	// DBClusters is the full list returned by DescribeDBClusters.
	DBClusters []docdbtypes.DBCluster
	// DBClusterSnapshots is the full list returned by DescribeDBClusterSnapshots.
	DBClusterSnapshots []docdbtypes.DBClusterSnapshot
	// DBSubnetGroups is returned by DescribeDBSubnetGroups (filtered by name).
	DBSubnetGroups []docdbtypes.DBSubnetGroup
	// PendingMaintenanceActions is returned by DescribePendingMaintenanceActions.
	PendingMaintenanceActions []docdbtypes.ResourcePendingMaintenanceActions
}

// Stable IDs and ARNs for DBC fixtures — imported by sibling fixture files.
const (
	// ProdDbcID / ProdDbcARN — healthy baseline, graph-connected.
	ProdDbcID  = "acme-docdb-prod"
	ProdDbcARN = "arn:aws:rds:us-east-1:123456789012:cluster:acme-docdb-prod"

	// ProdDbcMasterSecretARN — matches secrets.go entry for acme-docdb-prod.
	ProdDbcMasterSecretARN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/docdb/acme-docdb-prod-XyZaBc"

	// ProdDbcAuroraMasterSecretARN — Secrets Manager ARN for the Aurora
	// cluster (prod-aurora-cluster) master user. Used so the Aurora dbc
	// fixture covers the dbc→secrets pivot.
	ProdDbcAuroraMasterSecretARN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:rds!cluster-prod-aurora-cluster-MNOPQR"

	// MaintDbcOverdueID / MaintDbcOverdueARN — healthy + overdue maintenance.
	MaintDbcOverdueID  = "healthy-dbc-maint-overdue"
	MaintDbcOverdueARN = "arn:aws:rds:us-east-1:123456789012:cluster:healthy-dbc-maint-overdue"

	// DBCNotInBackupPlan is the only demo cluster no backup plan selects;
	// every other cluster is covered by acme-daily-backup.
	DBCNotInBackupPlan    = "healthy-dbc-maint-overdue"
	DBCNotInBackupPlanARN = "arn:aws:rds:us-east-1:123456789012:cluster:healthy-dbc-maint-overdue"

	// WarnDbcNoBkpMaintID / WarnDbcNoBkpMaintARN — Wave-1 warn + overdue maintenance.
	WarnDbcNoBkpMaintID  = "warn-dbc-no-bkp-plus-maint"
	WarnDbcNoBkpMaintARN = "arn:aws:rds:us-east-1:123456789012:cluster:warn-dbc-no-bkp-plus-maint"

	// ProdDBCSnapAuroraID — Aurora cluster snapshot for prod-aurora-cluster.
	// The dbc-snap graph root: drilling its dbc back-pivot lands on
	// prod-aurora-cluster (the Aurora dbc graph-root).
	ProdDBCSnapAuroraID  = "rds:prod-aurora-cluster-2026-04-15"
	ProdDBCSnapAuroraARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:rds:prod-aurora-cluster-2026-04-15"

	// ProdDBCSnapDocDBID — DocumentDB cluster snapshot for acme-docdb-prod.
	// Provides a non-Aurora dbc-snap drill-through case.
	ProdDBCSnapDocDBID  = "rds:acme-docdb-prod-2026-03-20"
	ProdDBCSnapDocDBARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:rds:acme-docdb-prod-2026-03-20"

	// WarnDBCSnapCopyingID carries dbc-snap.warn.transitional: a
	// state the predicate does not enumerate and cannot restore from yet.
	WarnDBCSnapCopyingID  = "acme-docdb-prod-snap-copying"
	WarnDBCSnapCopyingARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:acme-docdb-prod-snap-copying"

	WarnDBCSnapDeletingID  = "acme-docdb-prod-snap-retired"
	WarnDBCSnapDeletingARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:acme-docdb-prod-snap-retired"

	DimDBCSnapDeletedID  = "acme-docdb-prod-snap-removed"
	DimDBCSnapDeletedARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:acme-docdb-prod-snap-removed"

	// WarnDBCSnapOrphanID — orphan: parent cluster NOT in dbc list.
	WarnDBCSnapOrphanID  = "orphan-deleted-cluster-snap"
	WarnDBCSnapOrphanARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:orphan-deleted-cluster-snap"

	// WarnDBCSnapPastRetentionID — automated snapshot 30 days old whose
	// parent cluster (ProdDbcID = acme-docdb-prod, BackupRetentionPeriod=7)
	// is in the dbc cache, so the past-retention rule fires.
	WarnDBCSnapPastRetentionID  = "rds:dbc-retention-test"
	WarnDBCSnapPastRetentionARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:rds:dbc-retention-test"

	// WarnDBCSnapFailedAndManualOldID — failed AND manual >365d AND parent
	// missing → stacks 3 Wave-1 phrases; the merged "(+N)" display is
	// composed at render time by domain.StatusPhrase.
	WarnDBCSnapFailedAndManualOldID  = "broken-dbc-snap-failed-manual-old"
	WarnDBCSnapFailedAndManualOldARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:broken-dbc-snap-failed-manual-old"

	// WarnDBCSnapIncompatibleRestoreID — Status=incompatible-restore
	// (Broken precedence).
	WarnDBCSnapIncompatibleRestoreID  = "broken-dbc-snap-incompat-restore"
	WarnDBCSnapIncompatibleRestoreARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:broken-dbc-snap-incompat-restore"

	// WarnDBCSnapUnencryptedID — available + StorageEncrypted=false. An
	// unencrypted automated snapshot carries CodeDBCSnapUnencrypted; the
	// finding is the only path to the yellow row + cause phrase.
	WarnDBCSnapUnencryptedID  = "unenc-docdb-cluster-dev-snap"
	WarnDBCSnapUnencryptedARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:unenc-docdb-cluster-dev-snap"

	// WarnDBCSnapManualUnusedID — available + manual + age > 365d. Raises
	// CodeDBCSnapManualUnused on its own (unlike
	// WarnDBCSnapFailedAndManualOldID: the manual-age check does not apply
	// to a failed snapshot).
	WarnDBCSnapManualUnusedID  = "manual-forgotten-dbc-snap"
	WarnDBCSnapManualUnusedARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:manual-forgotten-dbc-snap"

	// DBCSnapCrossRegionCopyID — manual copy of a snapshot from a us-west-2
	// cluster that has no counterpart in this region's dbc list.
	DBCSnapCrossRegionCopyID  = "acme-docdb-west-dr-copy"
	DBCSnapCrossRegionCopyARN = "arn:aws:rds:us-east-1:123456789012:cluster-snapshot:acme-docdb-west-dr-copy"

	dbcKMSKeyID = "arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"
	dbcSGID     = "sg-0ccc333333333333c"
	dbcVPCID    = "vpc-0abc123def456789a"

	// subnet IDs used in acme-docdb-subnet-group — match ec2.go fixtProdPrivateSubnetA/B.
	dbcSubnetA = "subnet-0ccc333333333333c"
	dbcSubnetB = "subnet-0ddd444444444444d"
)

// NewDBCFixtures builds and returns a fully-populated DBCFixtures struct.
var sharedDBCFixtures = shared(func() *DBCFixtures {
	return &DBCFixtures{
		DBClusters:                normalizeDocDBClusterPosture(buildDBCClusters()),
		DBClusterSnapshots:        buildDBCSnapshots(),
		DBSubnetGroups:            buildDBCSubnetGroups(),
		PendingMaintenanceActions: buildDBCPendingMaintenance(),
	}
})

func NewDBCFixtures() *DBCFixtures {
	return sharedDBCFixtures()
}

// dbcBaseline returns a healthy DocumentDB cluster with all fields set.
// Callers mutate specific fields to produce issue-state variants.
func dbcBaseline(id string) docdbtypes.DBCluster {
	return docdbtypes.DBCluster{
		DBClusterIdentifier:        aws.String(id),
		DBClusterArn:               aws.String("arn:aws:rds:us-east-1:123456789012:cluster:" + id),
		Engine:                     aws.String("docdb"),
		EngineVersion:              aws.String("5.0.0"),
		Status:                     aws.String("available"),
		Endpoint:                   aws.String(id + ".cluster-c9xyz123.us-east-1.docdb.amazonaws.com"),
		ReaderEndpoint:             aws.String(id + ".cluster-ro-c9xyz123.us-east-1.docdb.amazonaws.com"),
		Port:                       aws.Int32(27017),
		StorageEncrypted:           aws.Bool(true),
		KmsKeyId:                   aws.String(dbcKMSKeyID),
		DeletionProtection:         aws.Bool(true),
		BackupRetentionPeriod:      aws.Int32(7),
		PreferredMaintenanceWindow: aws.String("sun:04:00-sun:04:30"),
		DBSubnetGroup:              aws.String("acme-docdb-subnet-group"),
		VpcSecurityGroups: []docdbtypes.VpcSecurityGroupMembership{
			{VpcSecurityGroupId: aws.String(dbcSGID), Status: aws.String("active")},
		},
		DBClusterMembers: []docdbtypes.DBClusterMember{
			{DBInstanceIdentifier: aws.String(id + "-01"), IsClusterWriter: aws.Bool(true)},
			{DBInstanceIdentifier: aws.String(id + "-02"), IsClusterWriter: aws.Bool(false)},
		},
		MasterUsername:    aws.String("docdbadmin"),
		MultiAZ:           aws.Bool(true),
		ClusterCreateTime: aws.Time(mustTime("2025-04-15T10:20:00Z")),
	}
}

// normalizeDocDBClusterPosture forces every DocumentDB cluster to the healthy
// value for the two posture predicates the DocDB SDK carries. The dbc posture
// carriers live on the Aurora side (rds.go), where all four fields exist, so
// no DocumentDB row should carry one of these findings.
func normalizeDocDBClusterPosture(cs []docdbtypes.DBCluster) []docdbtypes.DBCluster {
	out := make([]docdbtypes.DBCluster, len(cs))
	copy(out, cs)
	for i := range out {
		out[i].MultiAZ = aws.Bool(true)
		out[i].MasterUsername = aws.String("docdbadmin")
	}
	return out
}

func buildDBCClusters() []docdbtypes.DBCluster {
	// acme-docdb-prod — Healthy baseline: every related pivot returns ≥1 row.
	prod := dbcBaseline(ProdDbcID)
	prod.DBClusterArn = aws.String(ProdDbcARN)
	prod.DBClusterMembers = []docdbtypes.DBClusterMember{
		{DBInstanceIdentifier: aws.String("acme-docdb-prod-01"), IsClusterWriter: aws.Bool(true)},
		{DBInstanceIdentifier: aws.String("acme-docdb-prod-02"), IsClusterWriter: aws.Bool(false)},
		{DBInstanceIdentifier: aws.String("acme-docdb-prod-03"), IsClusterWriter: aws.Bool(false)},
	}
	prod.MasterUserSecret = &docdbtypes.ClusterMasterUserSecret{
		SecretArn: aws.String(ProdDbcMasterSecretARN),
	}
	prod.ClusterCreateTime = aws.Time(mustTime("2025-04-15T10:20:00Z"))

	modifying := dbcBaseline("warn-dbc-modifying")
	modifying.Status = aws.String("modifying")
	modifying.EngineVersion = aws.String("4.0.0")
	modifying.ClusterCreateTime = aws.Time(mustTime("2025-11-05T08:30:00Z"))

	failed := dbcBaseline("broken-dbc-failed")
	failed.Status = aws.String("failed")
	failed.DBClusterMembers = []docdbtypes.DBClusterMember{}
	failed.DeletionProtection = aws.Bool(false)
	failed.BackupRetentionPeriod = aws.Int32(1)
	failed.ClusterCreateTime = aws.Time(mustTime("2026-04-10T12:00:00Z"))

	encUnreachable := dbcBaseline("broken-dbc-enc-unreachable")
	encUnreachable.Status = aws.String("inaccessible-encryption-credentials")
	encUnreachable.ClusterCreateTime = aws.Time(mustTime("2026-01-15T09:00:00Z"))

	incompatParams := dbcBaseline("broken-dbc-incompat-params")
	incompatParams.Status = aws.String("incompatible-parameters")
	incompatParams.ClusterCreateTime = aws.Time(mustTime("2025-12-20T14:00:00Z"))

	noWriter := dbcBaseline("broken-dbc-no-writer")
	noWriter.Status = aws.String("available")
	noWriter.DeletionProtection = aws.Bool(false)
	noWriter.BackupRetentionPeriod = aws.Int32(7)
	noWriter.DBClusterMembers = []docdbtypes.DBClusterMember{
		{DBInstanceIdentifier: aws.String("broken-dbc-no-writer-01"), IsClusterWriter: aws.Bool(false)},
		{DBInstanceIdentifier: aws.String("broken-dbc-no-writer-02"), IsClusterWriter: aws.Bool(false)},
	}
	noWriter.ClusterCreateTime = aws.Time(mustTime("2025-09-01T08:00:00Z"))

	noProt := dbcBaseline("warn-dbc-no-prot")
	noProt.DeletionProtection = aws.Bool(false)
	noProt.ClusterCreateTime = aws.Time(mustTime("2025-07-10T11:00:00Z"))

	unenc := dbcBaseline("warn-dbc-unenc")
	unenc.StorageEncrypted = aws.Bool(false)
	unenc.KmsKeyId = nil
	unenc.ClusterCreateTime = aws.Time(mustTime("2025-08-20T16:45:00Z"))

	noBkp := dbcBaseline("warn-dbc-no-bkp")
	noBkp.BackupRetentionPeriod = aws.Int32(0)
	noBkp.ClusterCreateTime = aws.Time(mustTime("2025-06-01T10:00:00Z"))

	// Expected Status="delete-protection off (+2)".
	multi := dbcBaseline("warn-dbc-multi")
	multi.StorageEncrypted = aws.Bool(false)
	multi.KmsKeyId = nil
	multi.DeletionProtection = aws.Bool(false)
	multi.BackupRetentionPeriod = aws.Int32(0)
	multi.ClusterCreateTime = aws.Time(mustTime("2025-05-15T09:00:00Z"))

	// healthy-dbc-maint-overdue — healthy baseline; paired with overdue maintenance action.
	maintOverdue := dbcBaseline(MaintDbcOverdueID)
	maintOverdue.DBClusterArn = aws.String(MaintDbcOverdueARN)
	maintOverdue.ClusterCreateTime = aws.Time(mustTime("2025-03-01T12:00:00Z"))

	// warn-dbc-no-bkp-plus-maint — Wave-1 no-bkp + overdue maintenance.
	noBkpPlusMaint := dbcBaseline(WarnDbcNoBkpMaintID)
	noBkpPlusMaint.DBClusterArn = aws.String(WarnDbcNoBkpMaintARN)
	noBkpPlusMaint.BackupRetentionPeriod = aws.Int32(0)
	noBkpPlusMaint.ClusterCreateTime = aws.Time(mustTime("2025-02-10T08:00:00Z"))

	return []docdbtypes.DBCluster{
		prod,
		modifying,
		failed,
		encUnreachable,
		incompatParams,
		noWriter,
		noProt,
		unenc,
		noBkp,
		multi,
		maintOverdue,
		noBkpPlusMaint,
	}
}

func buildDBCSnapshots() []docdbtypes.DBClusterSnapshot {
	return []docdbtypes.DBClusterSnapshot{
		// Automated daily snapshot for acme-docdb-prod — satisfies dbc→dbc-snap pivot (count≥1).
		{
			DBClusterSnapshotIdentifier: aws.String(ProdDBCSnapDocDBID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(ProdDBCSnapDocDBARN),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(mustTime("2026-03-20T04:00:00Z")),
			ClusterCreateTime:           aws.Time(mustTime("2025-04-15T10:20:00Z")),
			MasterUsername:              aws.String("docdbadmin"),
			Port:                        aws.Int32(27017),
			KmsKeyId:                    aws.String(dbcKMSKeyID),
			PercentProgress:             aws.Int32(100),
			AvailabilityZones:           []string{"us-east-1a", "us-east-1b", "us-east-1c"},
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// Manual pre-upgrade snapshot for warn-dbc-modifying.
		{
			DBClusterSnapshotIdentifier: aws.String(DocDBSharedSnapID),
			DBClusterIdentifier:         aws.String("warn-dbc-modifying"),
			DBClusterSnapshotArn:        aws.String("arn:aws:rds:us-east-1:123456789012:cluster-snapshot:" + DocDBSharedSnapID),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("4.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-37 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// Orphan snapshot — parent cluster "deleted-legacy-cluster" NOT in dbc list.
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapOrphanID),
			DBClusterIdentifier:         aws.String("deleted-legacy-cluster"),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapOrphanARN),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("4.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-40 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// Past-retention snapshot — automated, 30 days old, parent
		// ProdDbcID (acme-docdb-prod, BackupRetentionPeriod=7) IS in the dbc cache.
		// SnapshotCreateTime is dynamic (now-30d) so the enricher always sees
		// it as past-retention regardless of test date.
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapPastRetentionID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapPastRetentionARN),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-30 * 24 * time.Hour)),
			KmsKeyId:                    aws.String(dbcKMSKeyID),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// Automated snapshot for analytics cluster (unrelated, populates dbc-snap list count).
		{
			DBClusterSnapshotIdentifier: aws.String("rds:analytics-docdb-2026-03-20"),
			DBClusterIdentifier:         aws.String("analytics-docdb"),
			DBClusterSnapshotArn:        aws.String("arn:aws:rds:us-east-1:123456789012:cluster-snapshot:rds:analytics-docdb-2026-03-20"),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(mustTime("2026-03-20T04:30:00Z")),
			StorageType:                 aws.String("iopt1"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// failed + manual + 400d age + parent missing — three Wave-1 phrases.
		// The age and encryption checks do not apply to a failed snapshot,
		// so only the "failed" phrase is in Issues. Orphan signal
		// from the cross-ref enricher arrives as a separate Wave-2 finding; the
		// merged "<top> (+N)" display is composed at render time by
		// domain.StatusPhrase.
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapFailedAndManualOldID),
			DBClusterIdentifier:         aws.String("deleted-legacy-cluster"), // orphan: same parent as WarnDBCSnapOrphanID
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapFailedAndManualOldARN),
			Status:                      aws.String("failed"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("4.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-400 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// Status=creating (transitional) → Warning (colorDBCSnap).
		{
			DBClusterSnapshotIdentifier: aws.String("acme-docdb-prod-snap-creating"),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String("arn:aws:rds:us-east-1:123456789012:cluster-snapshot:acme-docdb-prod-snap-creating"),
			Status:                      aws.String("creating"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-5 * time.Minute)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// Status=copying — a state the predicate does not name → Warning.
		// Encrypted and automated so it carries the transitional finding alone.
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapCopyingID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapCopyingARN),
			Status:                      aws.String("copying"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-10 * time.Minute)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapDeletingID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapDeletingARN),
			Status:                      aws.String("deleting"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-2 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		{
			DBClusterSnapshotIdentifier: aws.String(DimDBCSnapDeletedID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(DimDBCSnapDeletedARN),
			Status:                      aws.String("deleted"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-2 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// incompatible-restore (Broken).
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapIncompatibleRestoreID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapIncompatibleRestoreARN),
			Status:                      aws.String("incompatible-restore"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-30 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		// WarnDBCSnapUnencryptedID — available, automated, StorageEncrypted=false.
		// An automated snapshot with no other Wave-1 signal still carries
		// CodeDBCSnapUnencrypted, so the yellow row shows a cause phrase.
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapUnencryptedID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapUnencryptedARN),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-2 * 24 * time.Hour)),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(false),
			VpcId:                       aws.String(dbcVPCID),
		},
		// WarnDBCSnapManualUnusedID — available, manual, 400d old. Raises
		// CodeDBCSnapManualUnused alone (Status stays "available",
		// so it is not suppressed by the Broken-precedence early return).
		{
			DBClusterSnapshotIdentifier: aws.String(WarnDBCSnapManualUnusedID),
			DBClusterIdentifier:         aws.String(ProdDbcID),
			DBClusterSnapshotArn:        aws.String(WarnDBCSnapManualUnusedARN),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-400 * 24 * time.Hour)),
			KmsKeyId:                    aws.String(dbcKMSKeyID),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
		{
			DBClusterSnapshotIdentifier: aws.String(DBCSnapCrossRegionCopyID),
			DBClusterIdentifier:         aws.String("acme-docdb-west"),
			DBClusterSnapshotArn:        aws.String(DBCSnapCrossRegionCopyARN),
			SourceDBClusterSnapshotArn:  aws.String("arn:aws:rds:us-west-2:123456789012:cluster-snapshot:acme-docdb-west-2026-09-01"),
			Status:                      aws.String("available"),
			Engine:                      aws.String("docdb"),
			EngineVersion:               aws.String("5.0.0"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-6 * 24 * time.Hour)),
			KmsKeyId:                    aws.String(dbcKMSKeyID),
			StorageType:                 aws.String("standard"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(dbcVPCID),
		},
	}
}

// buildDBCSubnetGroups returns the subnet group for acme-docdb-prod.
// Subnets reference existing EC2 subnet IDs (fixtProdPrivateSubnetA/B in ec2.go).
func buildDBCSubnetGroups() []docdbtypes.DBSubnetGroup {
	return []docdbtypes.DBSubnetGroup{
		{
			DBSubnetGroupName:        aws.String("acme-docdb-subnet-group"),
			DBSubnetGroupDescription: aws.String("Subnet group for acme-docdb-prod cluster"),
			DBSubnetGroupArn:         aws.String("arn:aws:rds:us-east-1:123456789012:subgrp:acme-docdb-subnet-group"),
			VpcId:                    aws.String(dbcVPCID),
			SubnetGroupStatus:        aws.String("Complete"),
			Subnets: []docdbtypes.Subnet{
				{
					SubnetIdentifier: aws.String(dbcSubnetA),
					SubnetStatus:     aws.String("Active"),
					SubnetAvailabilityZone: &docdbtypes.AvailabilityZone{
						Name: aws.String("us-east-1a"),
					},
				},
				{
					SubnetIdentifier: aws.String(dbcSubnetB),
					SubnetStatus:     aws.String("Active"),
					SubnetAvailabilityZone: &docdbtypes.AvailabilityZone{
						Name: aws.String("us-east-1b"),
					},
				},
			},
		},
	}
}

// buildDBCPendingMaintenance returns overdue pending maintenance for
// healthy-dbc-maint-overdue and warn-dbc-no-bkp-plus-maint.
func buildDBCPendingMaintenance() []docdbtypes.ResourcePendingMaintenanceActions {
	overdueDate := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC)
	noBkpDate := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	return []docdbtypes.ResourcePendingMaintenanceActions{
		{
			ResourceIdentifier: aws.String(MaintDbcOverdueARN),
			PendingMaintenanceActionDetails: []docdbtypes.PendingMaintenanceAction{
				{
					Action:               aws.String("os-upgrade"),
					Description:          aws.String("DocumentDB patch — security"),
					AutoAppliedAfterDate: aws.Time(overdueDate),
				},
			},
		},
		{
			ResourceIdentifier: aws.String(WarnDbcNoBkpMaintARN),
			PendingMaintenanceActionDetails: []docdbtypes.PendingMaintenanceAction{
				{
					Action:               aws.String("system-update"),
					Description:          aws.String("Cluster parameter upgrade"),
					AutoAppliedAfterDate: aws.Time(noBkpDate),
				},
			},
		},
	}
}
