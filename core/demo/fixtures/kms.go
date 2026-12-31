// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fixtures

import (
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

// KMSFixtures holds typed fixture data for KMS.
type KMSFixtures struct {
	// KeyList is the account's keys in declaration order, one entry per key —
	// what ListKeys returns. Keys is a lookup index that holds each key
	// under several names, so listing from it would repeat keys in map order.
	KeyList []*kmstypes.KeyMetadata
	// Keys maps the bare key ID, the key ARN, and each alias name and alias
	// ARN to KeyMetadata (used by DescribeKey, which accepts any of them).
	Keys map[string]*kmstypes.KeyMetadata
	// Aliases is the full list of key aliases (returned by ListAliases).
	Aliases []kmstypes.AliasListEntry
	// KeyPolicies maps key ID to its default key-policy JSON document — backs
	// kms:GetKeyPolicy for the kms:role related-panel pivot (checkKMSRole).
	KeyPolicies map[string]string
	// RotationEnabled maps a key's bare KeyId to the KeyRotationEnabled value
	// GetKeyRotationStatus reports for it. Keys with no entry report false
	// (the fake's zero-value default), matching real CMKs that ship with
	// rotation off. Backs EnrichKMSRotation's kms.rotation-disabled check.
	RotationEnabled map[string]bool
	// NextRotation is the next rotation date of every key that rotates.
	NextRotation time.Time
}

// KMSAccessDeniedKeyID names the ListKeys entry whose DescribeKey call the
// KMSFake denies with AccessDeniedException, raising kms.warn.details_denied
// (real key state unreadable, key still shown).
const KMSAccessDeniedKeyID = "b8c9d0e1-f2a3-5678-90bc-eeffaabbccdd"

// KMSCreatingReplicaKeyID is a multi-Region replica key in the Creating
// state, raising kms.state.transitional.
const KMSCreatingReplicaKeyID = "mrk-1e2d3c4b5a6f47a8b9c0d1e2f3a4b5c6"

// KMSReplicaKeyID is an enabled multi-Region replica whose rotation status
// reads off: its primary sets rotation for it, so it carries no
// kms.rotation-disabled.
const KMSReplicaKeyID = "mrk-7d1c2b3a4f5e46a7b8c9d0e1f2a3b4c5"

// WarnKMSDetailsUnavailableID names the ListKeys entry whose DescribeKey call
// the KMSFake fails with KMSInternalException, raising
// kms.warn.details_unavailable: the key is listed, its state never read.
const WarnKMSDetailsUnavailableID = "d0e1f2a3-b4c5-4789-a1de-aabbccddeeff"

// KMSPublicPolicy is the key raising kms.public-policy: its default key
// policy grants kms:Decrypt to a wildcard principal. Every other demo key
// either has no policy fixture or names concrete principals.
const KMSPublicPolicy = "c9d0e1f2-a3b4-6789-01cd-ffaabbccddee"

// KMSCrossAccountPolicy is the key raising kms.cross-account-policy: its key
// policy grants a role in the partner account 210987654321. Its rotation is
// on, so the share is the only thing the row reports.
const KMSCrossAccountPolicy = "3e4f5a6b-7c8d-4e9f-a0b1-c2d3e4f5a6b7"

// SSMDefaultKeyID is the AWS-managed key the alias "alias/aws/ssm" points at —
// the key SSM encrypts a SecureString parameter with when none is named
// (/acme/legacy/db/password in ssm.go). Like every AWS-managed key it is not a
// row of the kms list (customer keys only); the ssm KeyId field and its KMS
// related row reach it through the kms by-ID lookup.
const SSMDefaultKeyID = "e7f8a9b0-c1d2-4e3f-8a9b-0c1d2e3f4a5b"

// AWSManagedS3KeyID is the AWS-managed key behind "alias/aws/s3"
// (AWSManagedS3KeyAlias in s3.go), the default key of an SSE-KMS bucket that
// names none.
const AWSManagedS3KeyID = "0f1e2d3c-4b5a-4968-8776-a5b4c3d2e1f0"

// NewKMSFixtures constructs KMSFixtures from the canonical demo data.
var sharedKMSFixtures = shared(func() *KMSFixtures {
	keyMetadata := []*kmstypes.KeyMetadata{
		// Rotation enabled (see RotationEnabled below) → with
		// KMSCrossAccountPolicy, the demo CMKs for which EnrichKMSRotation
		// raises no kms.rotation-disabled finding.
		{
			KeyId:                aws.String("a1b2c3d4-5678-90ab-cdef-111111111111"),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			Description:          aws.String("Primary encryption key for production workloads"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			SigningAlgorithms:    []kmstypes.SigningAlgorithmSpec{kmstypes.SigningAlgorithmSpecEcdsaSha256},
			KeySpec:              kmstypes.KeySpecSymmetricDefault,
			MultiRegion:          aws.Bool(true),
			MultiRegionConfiguration: &kmstypes.MultiRegionConfiguration{
				MultiRegionKeyType: kmstypes.MultiRegionKeyTypePrimary,
				PrimaryKey: &kmstypes.MultiRegionKey{
					Arn:    aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
					Region: aws.String("us-east-1"),
				},
			},
			Origin: kmstypes.OriginTypeAwsKms,
		},
		{
			KeyId:        aws.String("b2c3d4e5-6789-01ab-cdef-222222222222"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/b2c3d4e5-6789-01ab-cdef-222222222222"),
			Description:  aws.String("Secrets Manager encryption key"),
			KeyState:     kmstypes.KeyStateEnabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2025, 3, 22, 14, 0, 0, 0, time.UTC)),
			Enabled:      true,
		},
		{
			KeyId:        aws.String("c3d4e5f6-7890-12ab-cdef-333333333333"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/c3d4e5f6-7890-12ab-cdef-333333333333"),
			Description:  aws.String("Legacy S3 bucket encryption key (deprecated)"),
			KeyState:     kmstypes.KeyStateDisabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2024, 8, 1, 9, 0, 0, 0, time.UTC)),
			Enabled:      false,
		},
		// CT-event cross-reference key.
		{
			KeyId:        aws.String("2f7e9a5b-8c1d-4e3f-9a0b-1c2d3e4f5a6b"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/2f7e9a5b-8c1d-4e3f-9a0b-1c2d3e4f5a6b"),
			Description:  aws.String("Auto-rotation key for production secrets (ct-events case D cross-ref)"),
			KeyState:     kmstypes.KeyStateEnabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)),
			Enabled:      true,
		},
		// Disabled → Warning
		{
			KeyId:        aws.String("d4e5f6a7-bcde-1234-5678-aabbccddeeff"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/d4e5f6a7-bcde-1234-5678-aabbccddeeff"),
			Description:  aws.String("Disabled encryption key — suspended pending audit"),
			KeyState:     kmstypes.KeyStateDisabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2024, 3, 10, 8, 0, 0, 0, time.UTC)),
			Enabled:      false,
		},
		// PendingDeletion → Broken
		{
			KeyId:        aws.String("e5f6a7b8-cdef-2345-6789-bbccddeeffe0"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/e5f6a7b8-cdef-2345-6789-bbccddeeffe0"),
			Description:  aws.String("Key scheduled for deletion in 14 days"),
			KeyState:     kmstypes.KeyStatePendingDeletion,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2024, 6, 20, 10, 0, 0, 0, time.UTC)),
			Enabled:      false,
		},
		// Customer-managed key with no rotation (rotation status is a separate Wave-2 call)
		{
			KeyId:        aws.String("f6a7b8c9-def0-3456-789a-ccddeeff0011"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/f6a7b8c9-def0-3456-789a-ccddeeff0011"),
			Description:  aws.String("Customer-managed CMK with rotation disabled"),
			KeyState:     kmstypes.KeyStateEnabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2023, 11, 1, 12, 0, 0, 0, time.UTC)),
			Enabled:      true,
		},
		// Unavailable → Broken
		{
			KeyId:        aws.String("a7b8c9d0-ef01-4567-89ab-ddeeff001122"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/a7b8c9d0-ef01-4567-89ab-ddeeff001122"),
			Description:  aws.String("Key unavailable — custom key store connection lost"),
			KeyState:     kmstypes.KeyStateUnavailable,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2024, 9, 5, 6, 0, 0, 0, time.UTC)),
			Enabled:      false,
		},
		{
			KeyId:        aws.String(KMSCreatingReplicaKeyID),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/" + KMSCreatingReplicaKeyID),
			Description:  aws.String("Orders replica key — copy from eu-west-1 in progress"),
			KeyState:     kmstypes.KeyStateCreating,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			KeySpec:      kmstypes.KeySpecSymmetricDefault,
			Origin:       kmstypes.OriginTypeAwsKms,
			MultiRegion:  aws.Bool(true),
			CreationDate: aws.Time(time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)),
			MultiRegionConfiguration: &kmstypes.MultiRegionConfiguration{
				MultiRegionKeyType: kmstypes.MultiRegionKeyTypeReplica,
				PrimaryKey: &kmstypes.MultiRegionKey{
					Arn:    aws.String("arn:aws:kms:eu-west-1:123456789012:key/" + KMSCreatingReplicaKeyID),
					Region: aws.String("eu-west-1"),
				},
			},
		},
		{
			KeyId:        aws.String(KMSReplicaKeyID),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/" + KMSReplicaKeyID),
			Description:  aws.String("Payments replica key — primary in eu-west-1"),
			KeyState:     kmstypes.KeyStateEnabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			KeySpec:      kmstypes.KeySpecSymmetricDefault,
			Origin:       kmstypes.OriginTypeAwsKms,
			MultiRegion:  aws.Bool(true),
			CreationDate: aws.Time(time.Date(2026, 2, 3, 9, 0, 0, 0, time.UTC)),
			Enabled:      true,
			MultiRegionConfiguration: &kmstypes.MultiRegionConfiguration{
				MultiRegionKeyType: kmstypes.MultiRegionKeyTypeReplica,
				PrimaryKey: &kmstypes.MultiRegionKey{
					Arn:    aws.String("arn:aws:kms:eu-west-1:123456789012:key/" + KMSReplicaKeyID),
					Region: aws.String("eu-west-1"),
				},
			},
		},
		// Access-denied key — DescribeKey is denied for this ID (see
		// KMSFake.DescribeKey), raising kms.warn.details_denied. Real key
		// state is unreadable; the row is built from ListKeys alone.
		{
			KeyId:      aws.String(KMSAccessDeniedKeyID),
			Arn:        aws.String("arn:aws:kms:us-east-1:123456789012:key/" + KMSAccessDeniedKeyID),
			KeyManager: kmstypes.KeyManagerTypeCustomer,
		},
		{
			KeyId:      aws.String(WarnKMSDetailsUnavailableID),
			Arn:        aws.String("arn:aws:kms:us-east-1:123456789012:key/" + WarnKMSDetailsUnavailableID),
			KeyManager: kmstypes.KeyManagerTypeCustomer,
		},
		// Backup prod-vault encryption key (checkBackupKMS pivot).
		// DescribeBackupVault("acme-prod-vault").EncryptionKeyArn points here.
		// ID must match BackupProdVaultKMSKeyID in backup.go.
		{
			KeyId:                aws.String(BackupProdVaultKMSKeyID),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/" + BackupProdVaultKMSKeyID),
			Description:          aws.String("Encryption key for acme-prod-vault (AWS Backup)"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 4, 10, 9, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// S3 healthy-bucket SSE-KMS key (checkS3KMS and athena → kms pivots).
		{
			KeyId:        aws.String(S3BucketKMSKeyID),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/" + S3BucketKMSKeyID),
			Description:  aws.String("Server-side encryption key for a9s-demo-healthy S3 bucket"),
			KeyState:     kmstypes.KeyStateEnabled,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC)),
			Enabled:      true,
		},
		// Redis prod encryption key — required for redis→kms related-panel pivot.
		// The prod-redis-sessions RG sets KmsKeyId = ProdRedisKMSKeyARN; the
		// checker strips the ARN to the bare key ID and looks it up here.
		{
			KeyId:                aws.String(ProdRedisKMSKeyID),
			Arn:                  aws.String(ProdRedisKMSKeyARN),
			Description:          aws.String("Encryption key for production ElastiCache Redis sessions cluster"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 3, 15, 8, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// OrdersProdKMSKeyID — the orders-prod table's SSEDescription.KMSMasterKeyArn
		// names this key.
		{
			KeyId:                aws.String(OrdersProdKMSKeyID),
			Arn:                  aws.String(OrdersProdKMSKeyARN),
			Description:          aws.String("Customer-managed CMK for orders-prod DynamoDB table encryption"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 1, 10, 10, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// OpenSearch graph-root encryption key — required for opensearch→kms related-panel pivot.
		// The acme-logs domain sets EncryptionAtRestOptions.KmsKeyId = OpenSearchKMSKeyARN;
		// checkOpenSearchKMS strips the ARN to bare key ID = OpenSearchKMSKeyID and looks it up here.
		{
			KeyId:                aws.String(OpenSearchKMSKeyID),
			Arn:                  aws.String(OpenSearchKMSKeyARN),
			Description:          aws.String("Encryption key for acme-logs OpenSearch domain (at-rest encryption)"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// Redshift acme-warehouse encryption key — required for redshift→kms related-panel pivot.
		// The acme-warehouse cluster sets KmsKeyId = RedshiftKMSKeyARN1; the
		// checker strips the ARN to the bare key ID (RedshiftKMSKeyID1) and looks it up here.
		{
			KeyId:                aws.String(RedshiftKMSKeyID1),
			Arn:                  aws.String(RedshiftKMSKeyARN1),
			Description:          aws.String("Encryption key for acme-warehouse Redshift analytics cluster"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 3, 1, 9, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// Redshift acme-reporting encryption key — required for redshift→kms related-panel pivot (second graph-root).
		// The acme-reporting cluster sets KmsKeyId = RedshiftKMSKeyARN2; the
		// checker strips the ARN to the bare key ID (RedshiftKMSKeyID2) and looks it up here.
		{
			KeyId:                aws.String(RedshiftKMSKeyID2),
			Arn:                  aws.String(RedshiftKMSKeyARN2),
			Description:          aws.String("Encryption key for acme-reporting Redshift reporting cluster"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 7, 1, 10, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// PendingDeletion key — referenced by broken-dbi-encryption-locked fixture (KmsKeyId).
		// This key was deleted while still in use by an RDS instance, causing
		// the instance to enter the inaccessible-encryption-credentials state.
		{
			KeyId:                aws.String("deadbeef-0000-0000-0000-000000000000"),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/deadbeef-0000-0000-0000-000000000000"),
			Description:          aws.String("Deleted RDS encryption key — caused DB instance access failure"),
			KeyState:             kmstypes.KeyStatePendingDeletion,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2024, 1, 10, 8, 0, 0, 0, time.UTC)),
			Enabled:              false,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// Key policy open to any AWS principal.
		{
			KeyId:                aws.String(KMSPublicPolicy),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/" + KMSPublicPolicy),
			Description:          aws.String("Shared analytics export key — key policy allows any AWS principal to decrypt"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 3, 18, 9, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		{
			KeyId:                aws.String(KMSCrossAccountPolicy),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/" + KMSCrossAccountPolicy),
			Description:          aws.String("Partner export key shared with the acme-partner account"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 4, 2, 9, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			KeySpec:              kmstypes.KeySpecSymmetricDefault,
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// EFS prod-app-data encryption key — required for efs→kms related-panel pivot.
		// The prod-efs-app-data filesystem sets KmsKeyId = ProdEFSKmsKeyARN; the
		// checker strips the ARN to the bare key ID and looks it up here.
		{
			KeyId:                aws.String(ProdEFSKmsKeyID),
			Arn:                  aws.String(ProdEFSKmsKeyARN),
			Description:          aws.String("Encryption key for prod-efs-app-data EFS filesystem"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeCustomer,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2025, 2, 10, 9, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// AWS-managed default S3 key (checkS3KMS pivot, ManagedKeyBucketName
		// in s3.go). GetBucketEncryption reports the alias ARN
		// "arn:aws:kms:...:alias/aws/s3"; DescribeKey on that alias answers
		// with this key.
		{
			KeyId:                aws.String(AWSManagedS3KeyID),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/" + AWSManagedS3KeyID),
			Description:          aws.String("Default master key that protects my S3 objects when no other key is defined"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeAws,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		{
			KeyId:                aws.String(SSMDefaultKeyID),
			Arn:                  aws.String("arn:aws:kms:us-east-1:123456789012:key/" + SSMDefaultKeyID),
			Description:          aws.String("Default key that protects my SSM parameters when no other key is defined"),
			KeyState:             kmstypes.KeyStateEnabled,
			KeyManager:           kmstypes.KeyManagerTypeAws,
			KeyUsage:             kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate:         aws.Time(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)),
			Enabled:              true,
			EncryptionAlgorithms: []kmstypes.EncryptionAlgorithmSpec{kmstypes.EncryptionAlgorithmSpecSymmetricDefault},
			MultiRegion:          aws.Bool(false),
			Origin:               kmstypes.OriginTypeAwsKms,
		},
		// legacy-prod-cmk-deleted — required for ddb→kms related-panel pivot on
		// legacy-kms-lost (INACCESSIBLE_ENCRYPTION_CREDENTIALS). Modeled as
		// PendingDeletion rather than fully absent: a real deleted CMK stops
		// resolving via DescribeKey entirely once deletion completes (which
		// would make the related panel unable to offer a drill target at all,
		// same as any other 404), whereas a CMK scheduled for deletion still
		// resolves but is unusable for encryption — the same real AWS failure
		// mode DynamoDB reports as INACCESSIBLE_ENCRYPTION_CREDENTIALS, and it
		// keeps the pivot drillable while preserving the "lost key" scenario.
		{
			KeyId:        aws.String("legacy-prod-cmk-deleted"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/legacy-prod-cmk-deleted"),
			Description:  aws.String("Former production CMK for legacy-kms-lost — scheduled for deletion, table lost access"),
			KeyState:     kmstypes.KeyStatePendingDeletion,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2022, 6, 1, 8, 0, 0, 0, time.UTC)),
			Enabled:      false,
		},
		// legacy-archived-cmk-lost — required for ddb→kms related-panel pivot on
		// legacy-archived (ARCHIVED via INACCESSIBLE_ENCRYPTION_CREDENTIALS).
		// Same PendingDeletion modeling rationale as legacy-prod-cmk-deleted above.
		{
			KeyId:        aws.String("legacy-archived-cmk-lost"),
			Arn:          aws.String("arn:aws:kms:us-east-1:123456789012:key/legacy-archived-cmk-lost"),
			Description:  aws.String("Former CMK for legacy-archived — scheduled for deletion, triggered table archival"),
			KeyState:     kmstypes.KeyStatePendingDeletion,
			KeyManager:   kmstypes.KeyManagerTypeCustomer,
			KeyUsage:     kmstypes.KeyUsageTypeEncryptDecrypt,
			CreationDate: aws.Time(time.Date(2022, 5, 1, 8, 0, 0, 0, time.UTC)),
			Enabled:      false,
		},
	}

	// Indexed by bare KeyId and full key ARN, and below by alias name and alias
	// ARN, mirroring real DescribeKey, which accepts any of them as KeyId.
	keys := make(map[string]*kmstypes.KeyMetadata, len(keyMetadata)*2)
	for _, k := range keyMetadata {
		keys[*k.KeyId] = k
		if k.Arn != nil {
			keys[*k.Arn] = k
		}
	}

	aliases := []kmstypes.AliasListEntry{
		{
			AliasName:   aws.String("alias/acme-prod-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-prod-key"),
			TargetKeyId: aws.String("a1b2c3d4-5678-90ab-cdef-111111111111"),
		},
		{
			AliasName:   aws.String("alias/acme-secrets-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-secrets-key"),
			TargetKeyId: aws.String("b2c3d4e5-6789-01ab-cdef-222222222222"),
		},
		{
			AliasName:   aws.String("alias/acme-s3-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-s3-key"),
			TargetKeyId: aws.String("c3d4e5f6-7890-12ab-cdef-333333333333"),
		},
		{
			AliasName:   aws.String("alias/acme-rotation-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-rotation-key"),
			TargetKeyId: aws.String("2f7e9a5b-8c1d-4e3f-9a0b-1c2d3e4f5a6b"),
		},
		// Issue-state aliases
		{
			AliasName:   aws.String("alias/acme-disabled-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-disabled-key"),
			TargetKeyId: aws.String("d4e5f6a7-bcde-1234-5678-aabbccddeeff"),
		},
		{
			AliasName:   aws.String("alias/pending-deletion-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/pending-deletion-key"),
			TargetKeyId: aws.String("e5f6a7b8-cdef-2345-6789-bbccddeeffe0"),
		},
		{
			AliasName:   aws.String("alias/shared-analytics-export"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/shared-analytics-export"),
			TargetKeyId: aws.String(KMSPublicPolicy),
		},
		{
			AliasName:   aws.String("alias/acme-partner-export"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-partner-export"),
			TargetKeyId: aws.String(KMSCrossAccountPolicy),
		},
		{
			AliasName:   aws.String("alias/no-rotation-cmk"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/no-rotation-cmk"),
			TargetKeyId: aws.String("f6a7b8c9-def0-3456-789a-ccddeeff0011"),
		},
		{
			AliasName:   aws.String("alias/unavailable-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/unavailable-key"),
			TargetKeyId: aws.String("a7b8c9d0-ef01-4567-89ab-ddeeff001122"),
		},
		{
			AliasName:   aws.String("alias/deleted-rds-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/deleted-rds-key"),
			TargetKeyId: aws.String("deadbeef-0000-0000-0000-000000000000"),
		},
		// S3 healthy-bucket KMS key alias.
		{
			AliasName:   aws.String("alias/" + S3BucketKMSKeyID),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/" + S3BucketKMSKeyID),
			TargetKeyId: aws.String(S3BucketKMSKeyID),
		},
		// AWS-managed default S3 key alias (ManagedKeyBucketName in s3.go).
		{
			AliasName:   aws.String(AWSManagedS3KeyAlias),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:" + AWSManagedS3KeyAlias),
			TargetKeyId: aws.String(AWSManagedS3KeyID),
		},
		// Redis prod KMS key alias.
		{
			AliasName:   aws.String("alias/acme-redis-prod-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-redis-prod-key"),
			TargetKeyId: aws.String(ProdRedisKMSKeyID),
		},
		// OrdersQueueKMSAlias: the orders key's second alias, listed first so
		// the key's row displays orders-prod-cmk.
		{
			AliasName:   aws.String(OrdersQueueKMSAlias),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:" + OrdersQueueKMSAlias),
			TargetKeyId: aws.String(OrdersProdKMSKeyID),
		},
		// orders-prod DynamoDB CMK alias.
		{
			AliasName:   aws.String("alias/orders-prod-cmk"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/orders-prod-cmk"),
			TargetKeyId: aws.String(OrdersProdKMSKeyID),
		},
		// Redshift acme-warehouse KMS key alias.
		{
			AliasName:   aws.String("alias/acme-redshift-warehouse-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-redshift-warehouse-key"),
			TargetKeyId: aws.String(RedshiftKMSKeyID1),
		},
		// Redshift acme-reporting KMS key alias.
		{
			AliasName:   aws.String("alias/acme-redshift-reporting-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-redshift-reporting-key"),
			TargetKeyId: aws.String(RedshiftKMSKeyID2),
		},
		// Backup prod-vault KMS key alias.
		{
			AliasName:   aws.String("alias/acme-backup-prod-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-backup-prod-key"),
			TargetKeyId: aws.String(BackupProdVaultKMSKeyID),
		},
		// EFS prod-app-data KMS key alias.
		{
			AliasName:   aws.String("alias/acme-efs-prod-app-data-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-efs-prod-app-data-key"),
			TargetKeyId: aws.String(ProdEFSKmsKeyID),
		},
		// OpenSearch acme-logs at-rest encryption key alias.
		{
			AliasName:   aws.String("alias/acme-opensearch-key"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/acme-opensearch-key"),
			TargetKeyId: aws.String(OpenSearchKMSKeyID),
		},
		{
			AliasName:   aws.String("alias/aws/ssm"),
			AliasArn:    aws.String("arn:aws:kms:us-east-1:123456789012:alias/aws/ssm"),
			TargetKeyId: aws.String(SSMDefaultKeyID),
		},
	}
	for _, a := range aliases {
		keys[*a.AliasName] = keys[*a.TargetKeyId]
		keys[*a.AliasArn] = keys[*a.TargetKeyId]
	}

	// KeyPolicies — required for the kms:role related-panel pivot
	// (checkKMSRole → kms:GetKeyPolicy). Grants the primary production key's
	// default policy to acme-ec2-instance-profile (iam.go), matching a
	// realistic default key policy shape.
	keyPolicies := map[string]string{
		"a1b2c3d4-5678-90ab-cdef-111111111111": `{"Version":"2012-10-17","Statement":[{"Sid":"EnableRootAccess","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Action":"kms:*","Resource":"*"},{"Sid":"AllowKeyUseByEC2InstanceRole","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:role/acme-ec2-instance-profile"},"Action":["kms:Decrypt","kms:GenerateDataKey"],"Resource":"*"}]}`,
		KMSPublicPolicy:                        `{"Version":"2012-10-17","Statement":[{"Sid":"EnableRootAccess","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Action":"kms:*","Resource":"*"},{"Sid":"AllowAnyoneToDecrypt","Effect":"Allow","Principal":"*","Action":["kms:Decrypt","kms:DescribeKey"],"Resource":"*"}]}`,
		KMSCrossAccountPolicy:                  `{"Version":"2012-10-17","Statement":[{"Sid":"EnableRootAccess","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Action":"kms:*","Resource":"*"},{"Sid":"AllowPartnerDecrypt","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::210987654321:role/acme-partner-reader"},"Action":["kms:Decrypt","kms:DescribeKey"],"Resource":"*"}]}`,
	}

	// A key with no entry reports false, as a real CMK ships with rotation off.
	rotationEnabled := map[string]bool{
		"a1b2c3d4-5678-90ab-cdef-111111111111": true,
		KMSCrossAccountPolicy:                  true,
	}

	return &KMSFixtures{KeyList: keyMetadata, Keys: keys, Aliases: aliases, KeyPolicies: keyPolicies, RotationEnabled: rotationEnabled, NextRotation: time.Now().UTC().AddDate(0, 3, 0)}
})

func NewKMSFixtures() *KMSFixtures {
	return sharedKMSFixtures()
}

func init() {
	// dim: no kms state finding is Dim — Disabled is declared Warning — and
	// docs/resources/kms.md documents no Dim-producing signal.
	Register(Pin{ShortName: "kms", Rows: 25, Issues: 10, CoverageGaps: []string{"dim"}})
}
