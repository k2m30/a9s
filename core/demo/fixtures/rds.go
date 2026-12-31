// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// Package fixtures provides RDS fixture data for the RDS fake.
package fixtures

import (
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
)

// RDSFixtures holds all RDS domain objects served by the fake.
// SnapshotRestoreValues is each shared snapshot's "restore" attribute, by
// snapshot identifier; a snapshot with no entry is shared with nobody.
var SnapshotRestoreValues = map[string][]string{
	DBCSnapPublic:       {"all"},
	DBISnapPublic:       {"all"},
	ResourceIDDBISnapID: {"210987654321"},
	DocDBSharedSnapID:   {"210987654321"},
}

type RDSFixtures struct {
	// DBInstances is the full list returned by DescribeDBInstances.
	// Sources: NewDBIFixtures().Instances (canonical fixtures), a bulk-generated
	// pool, and DBIDocDBMember.
	DBInstances []rdstypes.DBInstance
	// DBSnapshots is the full list returned by DescribeDBSnapshots.
	DBSnapshots []rdstypes.DBSnapshot
	// Events is a shared list of events returned by DescribeEvents.
	Events []rdstypes.Event
	// DBClusters is the full list returned by DescribeDBClusters (Aurora + Multi-AZ).
	DBClusters []rdstypes.DBCluster
	// DBClusterSnapshots is the full list returned by DescribeDBClusterSnapshots (Aurora + Multi-AZ).
	DBClusterSnapshots []rdstypes.DBClusterSnapshot
	// DBSubnetGroups is returned by DescribeDBSubnetGroups (filtered by name).
	// Covers Aurora cluster subnet groups — the dbc related checker calls
	// c.RDS.DescribeDBSubnetGroups for rdstypes.DBCluster (Aurora) shapes.
	DBSubnetGroups []rdstypes.DBSubnetGroup
}

// NewRDSFixtures builds and returns a fully-populated RDSFixtures struct.
// DBInstances are sourced from DBIFixtures (single source of truth) plus the
// bulk-generated pool. Callers that only need DBInstances should use
// NewDBIFixtures() directly.
//
// Order is what decides which rows Wave 2 reaches: the enricher stops at
// EnrichmentCap rows, and a row past it carries its verdict only in its own
// detail view. Every instance that witnesses a Wave-2 finding is ahead of the
// bulk pool's tail for that reason.
var sharedRDSFixtures = shared(func() *RDSFixtures {
	dbi := NewDBIFixtures()
	legacy := buildRDSInstances()
	return &RDSFixtures{
		DBInstances:        slices.Concat(dbi.Instances, []rdstypes.DBInstance{dbiDocDBClusterMember()}, normalizeRDSInstancePosture(legacy), dbiLifecycleWitnesses(), []rdstypes.DBInstance{dbiNeptuneClusterMember()}, dbiKindWitnesses()),
		DBSnapshots:        NewDBISnapFixtures().Instances,
		Events:             buildRDSEvents(),
		DBClusters:         normalizeRDSClusterPosture(buildRDSDBClusters()),
		DBClusterSnapshots: buildRDSDBClusterSnapshots(),
		DBSubnetGroups:     buildRDSDBSubnetGroups(),
	}
})

func NewRDSFixtures() *RDSFixtures {
	return sharedRDSFixtures()
}

// One carrier per dbc security-posture finding, on the Aurora side (the RDS
// SDK is the only one of the two that carries all four fields). Every other
// cluster — Aurora and DocumentDB alike — is normalized to the healthy value.
const (
	// DBCSingleAZ is the cluster with no instance in a second AZ.
	DBCSingleAZ = "warn-dbc-single-az"
	// DBCMinorUpgradeOff has automatic minor version upgrades disabled.
	DBCMinorUpgradeOff = "warn-dbc-minor-upgrade-off"
	// DBCIAMAuthOff has IAM database authentication disabled.
	DBCIAMAuthOff = "warn-dbc-iam-auth-off"
	// DBCDefaultMasterUser keeps the vendor default administrative username.
	DBCDefaultMasterUser = "warn-dbc-default-master-user"
	// DBCEncryptionRecoverable is the Aurora cluster whose KMS key AWS
	// reports as inaccessible but recoverable.
	DBCEncryptionRecoverable = "broken-dbc-encryption-recoverable"
	// DBCStopped is the stopped Aurora cluster.
	DBCStopped = "broken-dbc-stopped"
	// DBCCloningFailed, DBCMigrationFailed and DBCUpgradeFailed are Aurora
	// clusters in those failed states.
	DBCCloningFailed   = "broken-dbc-cloning-failed"
	DBCMigrationFailed = "broken-dbc-migration-failed"
	DBCUpgradeFailed   = "broken-dbc-upgrade-failed"
	DBCDeleting        = "warn-dbc-deleting"
	// DBCUnrecognisedStatus reports a status in neither AWS DB cluster
	// status table.
	DBCUnrecognisedStatus = "warn-dbc-unrecognised-status"
	// DBCNeptune is the Neptune cluster the shared endpoint answers beside
	// the Aurora and DocumentDB ones; DB Clusters does not list it.
	DBCNeptune = "acme-graph-neptune"
	// DBCMultiAZ is an RDS Multi-AZ DB cluster: a mysql engine whose
	// instances DescribeDBInstances lists with its DBClusterIdentifier.
	DBCMultiAZ = "acme-orders-maz"
	// DBCSnapPublic is the cluster snapshot shared with every AWS account.
	DBCSnapPublic = "shared-with-all-aurora-snap"
	// DBISnapPublic is the DB instance snapshot shared with every AWS account.
	DBISnapPublic = "shared-with-all-dbi-snap"
)

const (
	rdsProdRDSSGID = "sg-0ccc333333333333c"
	rdsProdVPCID   = "vpc-0abc123def456789a"
	rdsSubnetGroup = "acme-rds-subnet-group"
	rdsKMSKeyID    = "arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"
)

var rdsNamePool = []string{
	"payment-db-01", "payment-db-02", "user-service-db", "inventory-db",
	"order-history-db", "notification-db", "session-db", "audit-db",
	"reporting-db", "metrics-db", "config-db", "integration-db",
	"partner-db", "archive-db", "sandbox-db-02", "sandbox-db-01",
	"canary-db",
}

var rdsEnginePool = []struct {
	engine, version, class string
}{
	{"aurora-postgresql", "16.4", "db.t3.medium"},
	{"aurora-postgresql", "16.4", "db.t3.small"},
	{"mysql", "8.0.36", "db.t3.medium"},
	{"postgres", "16.2", "db.t3.medium"},
	{"aurora-postgresql", "15.6", "db.t3.small"},
	{"mysql", "8.0.36", "db.t3.small"},
	{"aurora-postgresql", "16.4", "db.t3.medium"},
	{"postgres", "15.5", "db.t3.medium"},
	{"mysql", "8.0.36", "db.t3.medium"},
	{"aurora-postgresql", "16.4", "db.t3.small"},
	{"postgres", "16.2", "db.t3.small"},
	{"mysql", "8.0.36", "db.t3.medium"},
	{"aurora-postgresql", "16.4", "db.t3.medium"},
	{"postgres", "15.5", "db.t3.small"},
	{"aurora-postgresql", "15.6", "db.t3.medium"},
	{"mysql", "8.0.36", "db.t3.small"},
	{"aurora-postgresql", "16.4", "db.t3.medium"},
}

// normalizeRDSInstancePosture forces the bulk-generated instance pool
// to the healthy value for every security-posture predicate. The pool exists
// to give the list realistic bulk, not to demonstrate findings — the
// dedicated posture instances in dbi.go own that job, and without this pass a dozen
// filler rows would carry the same finding and bury them.
func normalizeRDSInstancePosture(dbs []rdstypes.DBInstance) []rdstypes.DBInstance {
	out := make([]rdstypes.DBInstance, len(dbs))
	copy(out, dbs)
	for i := range out {
		out[i].MultiAZ = aws.Bool(true)
		out[i].AutoMinorVersionUpgrade = aws.Bool(true)
		out[i].IAMDatabaseAuthenticationEnabled = aws.Bool(true)
		out[i].DeletionProtection = aws.Bool(true)
		out[i].MasterUsername = aws.String("dbadmin")
		out[i].CertificateDetails = &rdstypes.CertificateDetails{
			CAIdentifier: aws.String(DBICurrentCAIdentifier),
			ValidTill:    aws.Time(time.Now().UTC().Add(3 * 365 * 24 * time.Hour)),
		}
	}
	return out
}

// normalizeRDSClusterPosture forces every cluster except the one that
// carries a given posture finding to that finding's healthy value.
func normalizeRDSClusterPosture(cs []rdstypes.DBCluster) []rdstypes.DBCluster {
	out := make([]rdstypes.DBCluster, len(cs))
	copy(out, cs)
	for i := range out {
		id := aws.ToString(out[i].DBClusterIdentifier)
		if id != DBCSingleAZ {
			out[i].MultiAZ = aws.Bool(true)
		}
		if id != DBCMinorUpgradeOff {
			out[i].AutoMinorVersionUpgrade = aws.Bool(true)
		}
		if id != DBCIAMAuthOff {
			out[i].IAMDatabaseAuthenticationEnabled = aws.Bool(true)
		}
		if id != DBCDefaultMasterUser {
			out[i].MasterUsername = aws.String("dbadmin")
		}
	}
	return out
}

func buildRDSInstances() []rdstypes.DBInstance {
	named := []rdstypes.DBInstance{
		{
			DBInstanceIdentifier:       aws.String("prod-api-primary"),
			DBInstanceArn:              aws.String("arn:aws:rds:us-east-1:123456789012:db:prod-api-primary"),
			Engine:                     aws.String("aurora-postgresql"),
			EngineVersion:              aws.String("16.4"),
			DBInstanceStatus:           aws.String("available"),
			DBInstanceClass:            aws.String("db.r6g.xlarge"),
			MasterUsername:             aws.String("pgadmin"),
			AvailabilityZone:           aws.String("us-east-1a"),
			AllocatedStorage:           aws.Int32(100),
			StorageType:                aws.String("aurora"),
			StorageEncrypted:           aws.Bool(true),
			KmsKeyId:                   aws.String(rdsKMSKeyID),
			Iops:                       aws.Int32(0),
			BackupRetentionPeriod:      aws.Int32(7),
			PreferredBackupWindow:      aws.String("03:00-04:00"),
			PreferredMaintenanceWindow: aws.String("sun:05:00-sun:06:00"),
			DeletionProtection:         aws.Bool(true),
			PubliclyAccessible:         aws.Bool(false),
			PerformanceInsightsEnabled: aws.Bool(true),
			Endpoint: &rdstypes.Endpoint{
				Address: aws.String("prod-api-primary.cluster-c9xyz123.us-east-1.rds.amazonaws.com"),
				Port:    aws.Int32(5432),
			},
			MultiAZ: aws.Bool(true),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBSubnetGroup: &rdstypes.DBSubnetGroup{
				VpcId:             aws.String(rdsProdVPCID),
				DBSubnetGroupName: aws.String(rdsSubnetGroup),
			},
			TagList: []rdstypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("production")},
				{Key: aws.String("Team"), Value: aws.String("backend")},
			},
		},
		{
			DBInstanceIdentifier:       aws.String("prod-api-replica"),
			DBInstanceArn:              aws.String("arn:aws:rds:us-east-1:123456789012:db:prod-api-replica"),
			Engine:                     aws.String("aurora-postgresql"),
			EngineVersion:              aws.String("16.4"),
			DBInstanceStatus:           aws.String("available"),
			DBInstanceClass:            aws.String("db.r6g.large"),
			MasterUsername:             aws.String("pgadmin"),
			AvailabilityZone:           aws.String("us-east-1b"),
			AllocatedStorage:           aws.Int32(100),
			StorageType:                aws.String("aurora"),
			StorageEncrypted:           aws.Bool(true),
			KmsKeyId:                   aws.String(rdsKMSKeyID),
			Iops:                       aws.Int32(0),
			BackupRetentionPeriod:      aws.Int32(7),
			PreferredBackupWindow:      aws.String("03:00-04:00"),
			PreferredMaintenanceWindow: aws.String("sun:05:00-sun:06:00"),
			DeletionProtection:         aws.Bool(true),
			PubliclyAccessible:         aws.Bool(false),
			PerformanceInsightsEnabled: aws.Bool(true),
			Endpoint: &rdstypes.Endpoint{
				Address: aws.String("prod-api-replica.c9xyz123.us-east-1.rds.amazonaws.com"),
				Port:    aws.Int32(5432),
			},
			MultiAZ: aws.Bool(false),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBSubnetGroup: &rdstypes.DBSubnetGroup{
				VpcId:             aws.String(rdsProdVPCID),
				DBSubnetGroupName: aws.String(rdsSubnetGroup),
			},
			TagList: []rdstypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("prod")},
			},
		},
		{
			DBInstanceIdentifier:       aws.String("analytics-warehouse"),
			DBInstanceArn:              aws.String("arn:aws:rds:us-east-1:123456789012:db:analytics-warehouse"),
			Engine:                     aws.String("postgres"),
			EngineVersion:              aws.String("16.2"),
			DBInstanceStatus:           aws.String("available"),
			DBInstanceClass:            aws.String("db.m6g.2xlarge"),
			MasterUsername:             aws.String("analytics"),
			AvailabilityZone:           aws.String("us-east-1a"),
			AllocatedStorage:           aws.Int32(500),
			StorageType:                aws.String("gp3"),
			Iops:                       aws.Int32(3000),
			StorageEncrypted:           aws.Bool(true),
			KmsKeyId:                   aws.String(rdsKMSKeyID),
			BackupRetentionPeriod:      aws.Int32(14),
			PreferredBackupWindow:      aws.String("04:00-05:00"),
			PreferredMaintenanceWindow: aws.String("mon:06:00-mon:07:00"),
			DeletionProtection:         aws.Bool(true),
			PubliclyAccessible:         aws.Bool(false),
			PerformanceInsightsEnabled: aws.Bool(true),
			Endpoint: &rdstypes.Endpoint{
				Address: aws.String("analytics-warehouse.c9xyz123.us-east-1.rds.amazonaws.com"),
				Port:    aws.Int32(5432),
			},
			MultiAZ: aws.Bool(true),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBSubnetGroup: &rdstypes.DBSubnetGroup{
				VpcId:             aws.String(rdsProdVPCID),
				DBSubnetGroupName: aws.String(rdsSubnetGroup),
			},
			TagList: []rdstypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("prod")},
			},
		},
		{
			DBInstanceIdentifier:       aws.String("staging-mysql"),
			DBInstanceArn:              aws.String("arn:aws:rds:us-east-1:123456789012:db:staging-mysql"),
			Engine:                     aws.String("mysql"),
			EngineVersion:              aws.String("8.0.36"),
			DBInstanceStatus:           aws.String("stopped"),
			DBInstanceClass:            aws.String("db.t3.medium"),
			MasterUsername:             aws.String("mysqladmin"),
			AvailabilityZone:           aws.String("us-east-1a"),
			AllocatedStorage:           aws.Int32(50),
			StorageType:                aws.String("gp2"),
			StorageEncrypted:           aws.Bool(false),
			BackupRetentionPeriod:      aws.Int32(1),
			PreferredMaintenanceWindow: aws.String("fri:07:00-fri:08:00"),
			DeletionProtection:         aws.Bool(false),
			PubliclyAccessible:         aws.Bool(false),
			Endpoint: &rdstypes.Endpoint{
				Address: aws.String("staging-mysql.c9xyz123.us-east-1.rds.amazonaws.com"),
				Port:    aws.Int32(3306),
			},
			MultiAZ: aws.Bool(false),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBSubnetGroup: &rdstypes.DBSubnetGroup{
				VpcId:             aws.String(rdsProdVPCID),
				DBSubnetGroupName: aws.String("acme-staging-rds-subnet-group"),
			},
			TagList: []rdstypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("staging")},
			},
		},
		{
			DBInstanceIdentifier:  aws.String("dev-feature-branch"),
			DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:dev-feature-branch"),
			Engine:                aws.String("aurora-postgresql"),
			EngineVersion:         aws.String("16.4"),
			DBInstanceStatus:      aws.String("creating"),
			DBInstanceClass:       aws.String("db.t3.medium"),
			MasterUsername:        aws.String("pgadmin"),
			AvailabilityZone:      aws.String("us-east-1a"),
			AllocatedStorage:      aws.Int32(20),
			StorageType:           aws.String("aurora"),
			StorageEncrypted:      aws.Bool(true),
			BackupRetentionPeriod: aws.Int32(1),
			DeletionProtection:    aws.Bool(false),
			PubliclyAccessible:    aws.Bool(false),
			MultiAZ:               aws.Bool(false),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			TagList: []rdstypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("dev")},
			},
		},
		{
			DBInstanceIdentifier:  aws.String("legacy-reports-db"),
			DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:legacy-reports-db"),
			Engine:                aws.String("mysql"),
			EngineVersion:         aws.String("8.0.36"),
			DBInstanceStatus:      aws.String("failed"),
			DBInstanceClass:       aws.String("db.t3.medium"),
			MasterUsername:        aws.String("mysqladmin"),
			AvailabilityZone:      aws.String("us-east-1b"),
			AllocatedStorage:      aws.Int32(100),
			StorageType:           aws.String("gp2"),
			StorageEncrypted:      aws.Bool(false),
			BackupRetentionPeriod: aws.Int32(0),
			DeletionProtection:    aws.Bool(false),
			PubliclyAccessible:    aws.Bool(false),
			MultiAZ:               aws.Bool(false),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBSubnetGroup: &rdstypes.DBSubnetGroup{
				VpcId:             aws.String(rdsProdVPCID),
				DBSubnetGroupName: aws.String(rdsSubnetGroup),
			},
			TagList: []rdstypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("legacy")},
				{Key: aws.String("Team"), Value: aws.String("reporting")},
			},
		},
	}

	// Issue: Status=incompatible-parameters → Broken (bad parameter group applied)
	named = append(named, rdstypes.DBInstance{
		DBInstanceIdentifier:  aws.String("db-incompatible-params"),
		DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:db-incompatible-params"),
		Engine:                aws.String("postgres"),
		EngineVersion:         aws.String("16.2"),
		DBInstanceStatus:      aws.String("incompatible-parameters"),
		DBInstanceClass:       aws.String("db.t3.medium"),
		MasterUsername:        aws.String("admin"),
		AvailabilityZone:      aws.String("us-east-1a"),
		AllocatedStorage:      aws.Int32(50),
		StorageType:           aws.String("gp3"),
		StorageEncrypted:      aws.Bool(true),
		KmsKeyId:              aws.String(rdsKMSKeyID),
		BackupRetentionPeriod: aws.Int32(7),
		DeletionProtection:    aws.Bool(false),
		PubliclyAccessible:    aws.Bool(false),
		MultiAZ:               aws.Bool(false),
		Endpoint: &rdstypes.Endpoint{
			Address: aws.String("db-incompatible-params.c9xyz123.us-east-1.rds.amazonaws.com"),
			Port:    aws.Int32(5432),
		},
		VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
			{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
		},
		DBSubnetGroup: &rdstypes.DBSubnetGroup{
			VpcId:             aws.String(rdsProdVPCID),
			DBSubnetGroupName: aws.String(rdsSubnetGroup),
		},
		TagList: []rdstypes.Tag{
			{Key: aws.String("Environment"), Value: aws.String("prod")},
		},
	})

	// Issue: Status=storage-full → Broken (disk exhausted)
	named = append(named, rdstypes.DBInstance{
		DBInstanceIdentifier:  aws.String("db-storage-full"),
		DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:db-storage-full"),
		Engine:                aws.String("mysql"),
		EngineVersion:         aws.String("8.0.36"),
		DBInstanceStatus:      aws.String("storage-full"),
		DBInstanceClass:       aws.String("db.t3.medium"),
		MasterUsername:        aws.String("mysqladmin"),
		AvailabilityZone:      aws.String("us-east-1b"),
		AllocatedStorage:      aws.Int32(20),
		StorageType:           aws.String("gp2"),
		StorageEncrypted:      aws.Bool(true),
		KmsKeyId:              aws.String(rdsKMSKeyID),
		BackupRetentionPeriod: aws.Int32(3),
		DeletionProtection:    aws.Bool(false),
		PubliclyAccessible:    aws.Bool(false),
		MultiAZ:               aws.Bool(false),
		Endpoint: &rdstypes.Endpoint{
			Address: aws.String("db-storage-full.c9xyz123.us-east-1.rds.amazonaws.com"),
			Port:    aws.Int32(3306),
		},
		VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
			{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
		},
		DBSubnetGroup: &rdstypes.DBSubnetGroup{
			VpcId:             aws.String(rdsProdVPCID),
			DBSubnetGroupName: aws.String(rdsSubnetGroup),
		},
		TagList: []rdstypes.Tag{
			{Key: aws.String("Environment"), Value: aws.String("prod")},
		},
	})

	// Issue: Status=restore-error → Broken (point-in-time restore failed)
	named = append(named, rdstypes.DBInstance{
		DBInstanceIdentifier:  aws.String("db-restore-error"),
		DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:db-restore-error"),
		Engine:                aws.String("postgres"),
		EngineVersion:         aws.String("15.5"),
		DBInstanceStatus:      aws.String("restore-error"),
		DBInstanceClass:       aws.String("db.t3.medium"),
		MasterUsername:        aws.String("admin"),
		AvailabilityZone:      aws.String("us-east-1a"),
		AllocatedStorage:      aws.Int32(100),
		StorageType:           aws.String("gp3"),
		StorageEncrypted:      aws.Bool(true),
		KmsKeyId:              aws.String(rdsKMSKeyID),
		BackupRetentionPeriod: aws.Int32(7),
		DeletionProtection:    aws.Bool(false),
		PubliclyAccessible:    aws.Bool(false),
		MultiAZ:               aws.Bool(false),
		VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
			{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
		},
		DBSubnetGroup: &rdstypes.DBSubnetGroup{
			VpcId:             aws.String(rdsProdVPCID),
			DBSubnetGroupName: aws.String(rdsSubnetGroup),
		},
		TagList: []rdstypes.Tag{
			{Key: aws.String("Environment"), Value: aws.String("prod")},
		},
	})

	// Issue: PubliclyAccessible=true + StorageEncrypted=false → Warning (security risk)
	named = append(named, rdstypes.DBInstance{
		DBInstanceIdentifier:  aws.String("db-public-no-encryption"),
		DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:db-public-no-encryption"),
		Engine:                aws.String("mysql"),
		EngineVersion:         aws.String("8.0.36"),
		DBInstanceStatus:      aws.String("available"),
		DBInstanceClass:       aws.String("db.t3.small"),
		MasterUsername:        aws.String("mysqladmin"),
		AvailabilityZone:      aws.String("us-east-1a"),
		AllocatedStorage:      aws.Int32(20),
		StorageType:           aws.String("gp2"),
		StorageEncrypted:      aws.Bool(false),
		BackupRetentionPeriod: aws.Int32(0),
		DeletionProtection:    aws.Bool(false),
		PubliclyAccessible:    aws.Bool(true),
		MultiAZ:               aws.Bool(false),
		Endpoint: &rdstypes.Endpoint{
			Address: aws.String("db-public-no-encryption.c9xyz123.us-east-1.rds.amazonaws.com"),
			Port:    aws.Int32(3306),
		},
		VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
			{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
		},
		DBSubnetGroup: &rdstypes.DBSubnetGroup{
			VpcId:             aws.String(rdsProdVPCID),
			DBSubnetGroupName: aws.String(rdsSubnetGroup),
		},
		TagList: []rdstypes.Tag{
			{Key: aws.String("Environment"), Value: aws.String("dev")},
		},
	})

	// Generate 17 more instances to reach 22 total.
	statuses := []string{"available", "available", "available", "stopped", "available",
		"available", "available", "modifying", "available", "available",
		"available", "available", "available", "stopped", "available",
		"available", "available"}
	for i := range 17 {
		eng := rdsEnginePool[i]
		name := rdsNamePool[i]
		status := statuses[i]
		port := int32(5432)
		if eng.engine == "mysql" {
			port = 3306
		}
		named = append(named, rdstypes.DBInstance{
			DBInstanceIdentifier:  aws.String(name),
			DBInstanceArn:         aws.String("arn:aws:rds:us-east-1:123456789012:db:" + name),
			Engine:                aws.String(eng.engine),
			EngineVersion:         aws.String(eng.version),
			DBInstanceStatus:      aws.String(status),
			DBInstanceClass:       aws.String(eng.class),
			MasterUsername:        aws.String("admin"),
			AvailabilityZone:      aws.String("us-east-1a"),
			AllocatedStorage:      aws.Int32(20),
			StorageType:           aws.String("gp3"),
			StorageEncrypted:      aws.Bool(true),
			BackupRetentionPeriod: aws.Int32(7),
			DeletionProtection:    aws.Bool(false),
			PubliclyAccessible:    aws.Bool(false),
			MultiAZ:               aws.Bool(false),
			Endpoint: &rdstypes.Endpoint{
				Address: aws.String(name + ".c9xyz123.us-east-1.rds.amazonaws.com"),
				Port:    aws.Int32(port),
			},
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBSubnetGroup: &rdstypes.DBSubnetGroup{
				VpcId:             aws.String(rdsProdVPCID),
				DBSubnetGroupName: aws.String(rdsSubnetGroup),
			},
		})
	}

	return named
}

// buildRDSDBClusters returns Aurora + Multi-AZ DB clusters for the RDS fake.
// prod-aurora-cluster is the "all pivots non-zero" graph-root for the Aurora
// dbc fixture: every registered dbc pivot resolves on it.
func buildRDSDBClusters() []rdstypes.DBCluster {
	return []rdstypes.DBCluster{
		{
			DBClusterIdentifier:        aws.String("prod-aurora-cluster"),
			DBClusterArn:               aws.String("arn:aws:rds:us-east-1:123456789012:cluster:prod-aurora-cluster"),
			Engine:                     aws.String("aurora-postgresql"),
			EngineVersion:              aws.String("16.4"),
			Status:                     aws.String("available"),
			Endpoint:                   aws.String("prod-aurora-cluster.cluster-c9xyz123.us-east-1.rds.amazonaws.com"),
			ReaderEndpoint:             aws.String("prod-aurora-cluster.cluster-ro-xyz.us-east-1.rds.amazonaws.com"),
			Port:                       aws.Int32(5432),
			StorageEncrypted:           aws.Bool(true),
			KmsKeyId:                   aws.String(rdsKMSKeyID),
			DeletionProtection:         aws.Bool(true),
			BackupRetentionPeriod:      aws.Int32(7),
			PreferredMaintenanceWindow: aws.String("sun:05:00-sun:06:00"),
			DBSubnetGroup:              aws.String(rdsSubnetGroup),
			VpcSecurityGroups: []rdstypes.VpcSecurityGroupMembership{
				{VpcSecurityGroupId: aws.String(rdsProdRDSSGID), Status: aws.String("active")},
			},
			DBClusterMembers: []rdstypes.DBClusterMember{
				{DBInstanceIdentifier: aws.String("prod-dbi-aurora-1"), IsClusterWriter: aws.Bool(true)},
			},
			MasterUsername: aws.String("pgadmin"),
			MasterUserSecret: &rdstypes.MasterUserSecret{
				SecretArn: aws.String(ProdDbcAuroraMasterSecretARN),
			},
			MultiAZ:           aws.Bool(true),
			ClusterCreateTime: aws.Time(time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)),
		},
		rdsPostureWitnessCluster(DBCSingleAZ, func(c *rdstypes.DBCluster) { c.MultiAZ = aws.Bool(false) }),
		rdsPostureWitnessCluster(DBCMinorUpgradeOff, func(c *rdstypes.DBCluster) { c.AutoMinorVersionUpgrade = aws.Bool(false) }),
		rdsPostureWitnessCluster(DBCIAMAuthOff, func(c *rdstypes.DBCluster) { c.IAMDatabaseAuthenticationEnabled = aws.Bool(false) }),
		rdsPostureWitnessCluster(DBCDefaultMasterUser, func(c *rdstypes.DBCluster) { c.MasterUsername = aws.String("admin") }),
		rdsPostureWitnessCluster(DBCEncryptionRecoverable, func(c *rdstypes.DBCluster) {
			c.Status = aws.String("inaccessible-encryption-credentials-recoverable")
		}),
		rdsPostureWitnessCluster(DBCStopped, func(c *rdstypes.DBCluster) { c.Status = aws.String("stopped") }),
		rdsPostureWitnessCluster(DBCCloningFailed, func(c *rdstypes.DBCluster) { c.Status = aws.String("cloning-failed") }),
		rdsPostureWitnessCluster(DBCMigrationFailed, func(c *rdstypes.DBCluster) { c.Status = aws.String("migration-failed") }),
		rdsPostureWitnessCluster(DBCUpgradeFailed, func(c *rdstypes.DBCluster) { c.Status = aws.String("upgrade-failed") }),
		rdsPostureWitnessCluster(DBCUnrecognisedStatus, func(c *rdstypes.DBCluster) { c.Status = aws.String("storage-rebalancing") }),
		rdsPostureWitnessCluster(DBCDeleting, func(c *rdstypes.DBCluster) {
			c.Status = aws.String("deleting")
			// Unencrypted, so the posture a deleting cluster does not get is
			// visibly skipped.
			c.StorageEncrypted = aws.Bool(false)
			c.KmsKeyId = nil
		}),
		rdsPostureWitnessCluster(DBCNeptune, func(c *rdstypes.DBCluster) {
			c.Engine = aws.String("neptune")
			c.EngineVersion = aws.String("1.3.2.1")
			c.Port = aws.Int32(8182)
			c.Endpoint = aws.String(DBCNeptune + ".cluster-c9xyz123.us-east-1.neptune.amazonaws.com")
		}),
		rdsPostureWitnessCluster(DBCMultiAZ, func(c *rdstypes.DBCluster) {
			c.Engine = aws.String("mysql")
			c.EngineVersion = aws.String("8.0.39")
			c.Port = aws.Int32(3306)
			c.MasterUsername = aws.String("ordersadmin")
			c.DBClusterMembers = []rdstypes.DBClusterMember{
				{DBInstanceIdentifier: aws.String(DBIMultiAZClusterMember), IsClusterWriter: aws.Bool(true)},
			}
		}),
	}
}

// rdsPostureWitnessCluster builds a healthy available Aurora cluster and
// applies one posture defect to it. normalizeRDSClusterPosture leaves that
// one field alone for the matching identifier and repairs it everywhere else.
func rdsPostureWitnessCluster(id string, defect func(*rdstypes.DBCluster)) rdstypes.DBCluster {
	c := rdstypes.DBCluster{
		DBClusterIdentifier:   aws.String(id),
		DBClusterArn:          aws.String("arn:aws:rds:us-east-1:123456789012:cluster:" + id),
		Engine:                aws.String("aurora-postgresql"),
		EngineVersion:         aws.String("16.4"),
		Status:                aws.String("available"),
		Endpoint:              aws.String(id + ".cluster-c9xyz123.us-east-1.rds.amazonaws.com"),
		Port:                  aws.Int32(5432),
		StorageEncrypted:      aws.Bool(true),
		KmsKeyId:              aws.String(rdsKMSKeyID),
		DeletionProtection:    aws.Bool(true),
		BackupRetentionPeriod: aws.Int32(7),
		DBSubnetGroup:         aws.String(rdsSubnetGroup),
		DBClusterMembers: []rdstypes.DBClusterMember{
			{DBInstanceIdentifier: aws.String(id + "-writer"), IsClusterWriter: aws.Bool(true)},
		},
		MasterUsername:                   aws.String("dbadmin"),
		MultiAZ:                          aws.Bool(true),
		AutoMinorVersionUpgrade:          aws.Bool(true),
		IAMDatabaseAuthenticationEnabled: aws.Bool(true),
		ClusterCreateTime:                aws.Time(time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)),
	}
	defect(&c)
	return c
}

// buildRDSDBClusterSnapshots returns Aurora + Multi-AZ DB cluster snapshots.
// ProdDBCSnapAuroraID provides the Aurora dbc→dbc-snap pivot and the dbc-snap
// graph root for the drill-through.
func buildRDSDBClusterSnapshots() []rdstypes.DBClusterSnapshot {
	return []rdstypes.DBClusterSnapshot{
		{
			DBClusterSnapshotIdentifier: aws.String(ProdDBCSnapAuroraID),
			DBClusterIdentifier:         aws.String("prod-aurora-cluster"),
			DBClusterSnapshotArn:        aws.String(ProdDBCSnapAuroraARN),
			Status:                      aws.String("available"),
			Engine:                      aws.String("aurora-postgresql"),
			EngineVersion:               aws.String("16.4"),
			SnapshotType:                aws.String("automated"),
			SnapshotCreateTime:          aws.Time(time.Date(2026, 4, 15, 4, 0, 0, 0, time.UTC)),
			ClusterCreateTime:           aws.Time(time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)),
			MasterUsername:              aws.String("pgadmin"),
			Port:                        aws.Int32(5432),
			KmsKeyId:                    aws.String(rdsKMSKeyID),
			PercentProgress:             aws.Int32(100),
			StorageType:                 aws.String("aurora"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(rdsProdVPCID),
		},
		{
			// Raises dbc-snap.public: the fake reports its restore
			// attribute as granting the "all" group.
			DBClusterSnapshotIdentifier: aws.String(DBCSnapPublic),
			DBClusterIdentifier:         aws.String("prod-aurora-cluster"),
			DBClusterSnapshotArn:        aws.String("arn:aws:rds:us-east-1:123456789012:cluster-snapshot:" + DBCSnapPublic),
			Status:                      aws.String("available"),
			Engine:                      aws.String("aurora-postgresql"),
			EngineVersion:               aws.String("16.4"),
			SnapshotType:                aws.String("manual"),
			SnapshotCreateTime:          aws.Time(time.Now().UTC().Add(-10 * 24 * time.Hour)),
			ClusterCreateTime:           aws.Time(time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)),
			MasterUsername:              aws.String("pgadmin"),
			Port:                        aws.Int32(5432),
			KmsKeyId:                    aws.String(rdsKMSKeyID),
			PercentProgress:             aws.Int32(100),
			StorageType:                 aws.String("aurora"),
			StorageEncrypted:            aws.Bool(true),
			VpcId:                       aws.String(rdsProdVPCID),
		},
	}
}

// buildRDSDBSubnetGroups returns the RDS-side subnet groups for Aurora clusters.
// The dbc related checker calls c.RDS.DescribeDBSubnetGroups for rdstypes.DBCluster
// (Aurora) shapes — this list is the source for those calls in demo mode.
// Reuses the same subnet IDs as the DocDB fixture (dbcSubnetA/B, aliased via
// rdsSubnetA/B) so the subnet count oracle in counts.go is not affected.
func buildRDSDBSubnetGroups() []rdstypes.DBSubnetGroup {
	return []rdstypes.DBSubnetGroup{
		{
			DBSubnetGroupName:        aws.String(rdsSubnetGroup),
			DBSubnetGroupDescription: aws.String("Subnet group for prod-aurora-cluster"),
			DBSubnetGroupArn:         aws.String("arn:aws:rds:us-east-1:123456789012:subgrp:" + rdsSubnetGroup),
			VpcId:                    aws.String(rdsProdVPCID),
			SubnetGroupStatus:        aws.String("Complete"),
			Subnets: []rdstypes.Subnet{
				{
					SubnetIdentifier: aws.String("subnet-0ccc333333333333c"),
					SubnetStatus:     aws.String("Active"),
					SubnetAvailabilityZone: &rdstypes.AvailabilityZone{
						Name: aws.String("us-east-1a"),
					},
				},
				{
					SubnetIdentifier: aws.String("subnet-0ddd444444444444d"),
					SubnetStatus:     aws.String("Active"),
					SubnetAvailabilityZone: &rdstypes.AvailabilityZone{
						Name: aws.String("us-east-1b"),
					},
				},
			},
		},
	}
}

// RDSEventSameInstantAsRestart shares its instant with the restart event of
// prod-api-primary: two events of one moment are two rows.
const RDSEventSameInstantAsRestart = "DB instance shutdown: prod-api-primary"

func buildRDSEvents() []rdstypes.Event {
	t1 := time.Date(2026, 3, 20, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 3, 19, 22, 30, 0, 0, time.UTC)
	t3 := time.Date(2026, 3, 18, 14, 15, 0, 0, time.UTC)
	return []rdstypes.Event{
		{
			SourceIdentifier: aws.String("prod-api-primary"),
			SourceArn:        aws.String("arn:aws:rds:us-east-1:123456789012:db:prod-api-primary"),
			SourceType:       rdstypes.SourceTypeDbInstance,
			Message:          aws.String("Automatic backup completed for DB instance prod-api-primary"),
			EventCategories:  []string{"backup"},
			Date:             aws.Time(t1),
		},
		{
			SourceIdentifier: aws.String("prod-api-primary"),
			SourceType:       rdstypes.SourceTypeDbInstance,
			Message:          aws.String("DB instance restarted: prod-api-primary"),
			EventCategories:  []string{"availability"},
			Date:             aws.Time(t2),
		},
		// A restart writes its two events at one instant, and DescribeEvents
		// gives neither an id of its own.
		{
			SourceIdentifier: aws.String("prod-api-primary"),
			SourceType:       rdstypes.SourceTypeDbInstance,
			Message:          aws.String(RDSEventSameInstantAsRestart),
			EventCategories:  []string{"availability"},
			Date:             aws.Time(t2),
		},
		{
			SourceIdentifier: aws.String("analytics-warehouse"),
			SourceType:       rdstypes.SourceTypeDbInstance,
			Message:          aws.String("Parameter group change requiring restart for analytics-warehouse"),
			EventCategories:  []string{"configuration change"},
			Date:             aws.Time(t3),
		},
	}
}

func init() {
	// The bulk pool sets DeletionProtection, so only warn-dbi-unprotected
	// carries dbi.warn.deletion_protection_off.
	Register(Pin{ShortName: "dbi", Rows: 61, Issues: 35, CoverageGaps: []string{"dim"}})
	Register(Pin{ShortName: "dbi-snap", Rows: 15, Issues: 8})
	// dbc issues counts Wave 1 only: healthy-dbc-maint-overdue's finding
	// arrives in Wave 2.
	Register(Pin{ShortName: "dbc", Rows: 25, Issues: 21, CoverageGaps: []string{"dim"}})
	Register(Pin{ShortName: "dbc-snap", Rows: 16, Issues: 7})
}
