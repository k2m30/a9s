// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fixtures

import (
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

// Secrets carrying the resource-policy findings. Every other demo secret
// has no resource policy attached at all, which is the healthy default.
const (
	// SecretPublicPolicy has a resource policy granting every action but
	// DeleteSecret to a wildcard principal — secrets.public-policy written
	// with NotAction, so the finding has no Actions row.
	SecretPublicPolicy = "prod/partner/shared-import-token"
	// SecretCrossAccountPolicy names a principal in a second account —
	// secrets.cross-account-policy.
	SecretCrossAccountPolicy = "prod/partner/analytics-readonly"
	// SecretUnreadablePolicy has a resource policy that does not parse, so
	// the row is not inspected.
	SecretUnreadablePolicy = "prod/partner/vendor-bridge-key"
)

// KafkaSASLSecretARN is the ARN of the prod/kafka/sasl-password secret, fixed
// rather than generated so a witness can name the secret by its ARN.
const KafkaSASLSecretARN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/kafka/sasl-password-AbCdEf"

// SecretsFixtures holds typed fixture data for Secrets Manager.
type SecretsFixtures struct {
	Secrets []smtypes.SecretListEntry
	// SecretValues maps secret name to plaintext value (for GetSecretValue).
	SecretValues map[string]string
	// ResourcePolicies maps secret name AND ARN to its attached resource
	// policy JSON. Keyed both ways because the enricher looks a secret up by
	// ARN while related checkers use the name. A secret absent from the map
	// has no resource policy, the healthy default.
	ResourcePolicies map[string]string
}

var secretNamePool = []string{
	"prod/app/jwt-secret", "prod/app/oauth-client-secret", "prod/elk/elasticsearch-password",
	"prod/kafka/sasl-password", "prod/monitoring/grafana-admin", "prod/app/sendgrid-api-key",
	"prod/app/twilio-auth-token", "prod/app/github-webhook-secret", "prod/rds/replica-password",
	"prod/app/datadog-api-key", "staging/database/postgres", "staging/app/jwt-secret",
	"staging/app/oauth-client-secret", "dev/database/postgres", "dev/app/jwt-secret",
	"shared/app/encryption-key", "shared/monitoring/pagerduty-key", "prod/app/slack-webhook",
}

var secretDescPool = []string{
	"JWT signing secret", "OAuth2 client secret", "Elasticsearch admin password",
	"Kafka SASL password", "Grafana admin password", "SendGrid API key",
	"Twilio auth token", "GitHub webhook secret", "RDS read replica password",
	"Datadog API key", "Staging PostgreSQL credentials", "Staging JWT secret",
	"Staging OAuth2 client secret", "Dev PostgreSQL credentials", "Dev JWT secret",
	"Shared encryption key", "PagerDuty integration key", "Slack webhook URL",
}

// NewSecretsFixtures constructs SecretsFixtures from the canonical demo data.
var sharedSecretsFixtures = shared(func() *SecretsFixtures {
	// The fetcher judges LastAccessedDate, LastChangedDate and
	// NextRotationDate against the wall clock (dormant after 180 days, stale
	// after 365, overdue once past). A date meant to sit on the fresh side of
	// a rule is an offset from now, so the calendar cannot carry it across the
	// line; a date meant to be past a rule already is a literal.
	secrets := []smtypes.SecretListEntry{
		// RDS-managed secret for prod-dbi-1 — required for dbi→secrets related-panel pivot.
		// ARN matches DBIFixtures.ProdDbiMasterSecretARN (MasterUserSecret.SecretArn on prod-dbi-1).
		{
			Name:             aws.String("rds!db-prod-dbi-1-ABCDEF"),
			ARN:              aws.String(ProdDbiMasterSecretARN),
			Description:      aws.String("RDS-managed master user password for prod-dbi-1"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -11)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -16)),
			RotationEnabled:  aws.Bool(true),
			CreatedDate:      aws.Time(time.Date(2025, 6, 1, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:         aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(7)},
			Tags:             []smtypes.Tag{{Key: aws.String("aws:rds:primaryDBInstanceArn"), Value: aws.String(ProdDbiARN)}},
		},
		// RDS-managed secret for prod-dbi-aurora-1 — required so the Aurora
		// dbi "all pivots non-zero" graph-root resolves the dbi→secrets pivot.
		{
			Name:             aws.String("rds!db-prod-dbi-aurora-1-GHIJKL"),
			ARN:              aws.String(ProdDbiAuroraMasterSecretARN),
			Description:      aws.String("RDS-managed master user password for prod-dbi-aurora-1"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -11)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -16)),
			RotationEnabled:  aws.Bool(true),
			CreatedDate:      aws.Time(time.Date(2025, 6, 1, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:         aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(7)},
			Tags:             []smtypes.Tag{{Key: aws.String("aws:rds:primaryDBInstanceArn"), Value: aws.String(ProdDbiAuroraARN)}},
		},
		// Cluster-level RDS-managed secret for prod-aurora-cluster —
		// required so the Aurora dbc "all pivots non-zero" graph-root
		// resolves the dbc→secrets pivot via checkDbcSecrets.
		{
			Name:             aws.String("rds!cluster-prod-aurora-cluster-MNOPQR"),
			ARN:              aws.String(ProdDbcAuroraMasterSecretARN),
			Description:      aws.String("RDS-managed master user password for prod-aurora-cluster"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -11)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -16)),
			RotationEnabled:  aws.Bool(true),
			CreatedDate:      aws.Time(time.Date(2025, 3, 1, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:         aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(7)},
			Tags:             []smtypes.Tag{{Key: aws.String("aws:rds:primaryDBClusterArn"), Value: aws.String("arn:aws:rds:us-east-1:123456789012:cluster:prod-aurora-cluster")}},
		},
		{
			Name:              aws.String("prod/docdb/acme-docdb-prod"),
			ARN:               aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/docdb/acme-docdb-prod-XyZaBc"),
			Description:       aws.String("DocumentDB cluster credentials for acme-docdb-prod"),
			LastAccessedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -41)),
			LastChangedDate:   aws.Time(time.Now().UTC().AddDate(0, 0, -70)),
			RotationEnabled:   aws.Bool(true),
			CreatedDate:       aws.Time(time.Date(2025, 2, 5, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:          aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			LastRotatedDate:   aws.Time(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)),
			RotationLambdaARN: aws.String("arn:aws:lambda:us-east-1:123456789012:function:rotate-docdb-credentials"),
			PrimaryRegion:     aws.String("us-east-1"),
			RotationRules:     &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(30)},
			Tags:              []smtypes.Tag{{Key: aws.String("Environment"), Value: aws.String("production")}},
		},
		{
			Name:              aws.String("prod/database/primary"),
			ARN:               aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/database/primary-AbCdEf"),
			Description:       aws.String("Aurora PostgreSQL primary connection string"),
			LastAccessedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -41)),
			LastChangedDate:   aws.Time(time.Now().UTC().AddDate(0, 0, -75)),
			RotationEnabled:   aws.Bool(true),
			CreatedDate:       aws.Time(time.Date(2025, 1, 10, 8, 0, 0, 0, time.UTC)),
			KmsKeyId:          aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			LastRotatedDate:   aws.Time(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)),
			PrimaryRegion:     aws.String("us-east-1"),
			RotationLambdaARN: aws.String("arn:aws:lambda:us-east-1:123456789012:function:rotate-rds-credentials"),
			RotationRules:     &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(30)},
			Tags:              []smtypes.Tag{{Key: aws.String("Environment"), Value: aws.String("production")}},
		},
		{
			// prod/api/gateway-key — required for the ecs-task:secrets
			// related-panel pivot. Referenced by the api-gateway
			// task definition's API_KEY container secret (ecs.go). The
			// aws:cloudformation:stack-name tag is required for the
			// secrets:cfn related-panel pivot (checkSecretsCFN);
			// acme-eks-cluster is a real cfn.go stack fixture.
			Name:             aws.String("prod/api/gateway-key"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/api/gateway-key-XyZ123"),
			Description:      aws.String("API Gateway shared secret key for the api-gateway ECS service"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -42)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -89)),
			RotationEnabled:  aws.Bool(false),
			CreatedDate:      aws.Time(time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:         aws.String("arn:aws:kms:us-east-1:123456789012:key/a1b2c3d4-5678-90ab-cdef-111111111111"),
			PrimaryRegion:    aws.String("us-east-1"),
			Tags: []smtypes.Tag{
				{Key: aws.String("Environment"), Value: aws.String("production")},
				{Key: aws.String("aws:cloudformation:stack-name"), Value: aws.String("acme-eks-cluster")},
			},
		},
		{
			Name:             aws.String("prod/api/stripe-key"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/api/stripe-key-GhIjKl"),
			Description:      aws.String("Stripe API secret key for payment processing"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -42)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -116)),
			RotationEnabled:  aws.Bool(false),
			CreatedDate:      aws.Time(time.Date(2025, 4, 22, 14, 30, 0, 0, time.UTC)),
		},
		{
			Name:             aws.String("prod/redis/auth-token"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/redis/auth-token-MnOpQr"),
			Description:      aws.String("ElastiCache Redis AUTH token"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -43)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -61)),
			RotationEnabled:  aws.Bool(true),
			CreatedDate:      aws.Time(time.Date(2025, 6, 1, 10, 0, 0, 0, time.UTC)),
		},
		// Redis prod auth token — required for redis→secrets related-panel pivot.
		// Name matches ProdRedisSecretName; tag elasticache:replication-group-id enables
		// tag-based matching in checkRedisSecrets.
		{
			Name:             aws.String(ProdRedisSecretName),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:" + ProdRedisSecretName + "-AbCdEf"),
			Description:      aws.String("AUTH token for prod-redis-sessions ElastiCache cluster"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -11)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -30)),
			RotationEnabled:  aws.Bool(true),
			LastRotatedDate:  aws.Time(time.Date(2026, 4, 1, 3, 0, 0, 0, time.UTC)),
			CreatedDate:      aws.Time(time.Date(2025, 3, 15, 10, 0, 0, 0, time.UTC)),
			Tags: []smtypes.Tag{
				{Key: aws.String("elasticache:replication-group-id"), Value: aws.String(ProdRedisID)},
				{Key: aws.String("Environment"), Value: aws.String("production")},
			},
		},
		// Redshift-managed secret for acme-warehouse — required for redshift→secrets related-panel pivot.
		// ARN matches AcmeWarehouseSecretARN (MasterPasswordSecretArn on acme-warehouse cluster).
		// checkRedshiftSecrets matches secretRes.Fields["arn"] == MasterPasswordSecretArn.
		{
			Name:             aws.String("redshift!acme-warehouse-AbCdEf"),
			ARN:              aws.String(AcmeWarehouseSecretARN),
			Description:      aws.String("Redshift-managed master user password for acme-warehouse"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -11)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -16)),
			RotationEnabled:  aws.Bool(true),
			CreatedDate:      aws.Time(time.Date(2025, 3, 10, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:         aws.String(RedshiftKMSKeyARN1),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(7)},
		},
		// Redshift-managed secret for acme-reporting — required for redshift→secrets related-panel pivot (second graph-root).
		{
			Name:             aws.String("redshift!acme-reporting-XxYyZz"),
			ARN:              aws.String(AcmeReportingSecretARN),
			Description:      aws.String("Redshift-managed master user password for acme-reporting"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -11)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -16)),
			RotationEnabled:  aws.Bool(true),
			CreatedDate:      aws.Time(time.Date(2025, 7, 22, 9, 0, 0, 0, time.UTC)),
			KmsKeyId:         aws.String(RedshiftKMSKeyARN2),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(7)},
		},
		{
			Name:             aws.String("staging/database/mysql"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:staging/database/mysql-StUvWx"),
			Description:      aws.String("Staging MySQL connection credentials"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -44)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -142)),
			RotationEnabled:  aws.Bool(false),
			CreatedDate:      aws.Time(time.Date(2025, 3, 15, 9, 0, 0, 0, time.UTC)),
		},
		// Issue: RotationEnabled=true, LastRotatedDate=2025-09-01 (>2×30d=60d ago) → Broken (rotation failing)
		{
			Name:              aws.String("prod/app/rotation-broken"),
			ARN:               aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/app/rotation-broken-YzAbCd"),
			Description:       aws.String("API key with broken automatic rotation"),
			LastAccessedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -21)),
			LastChangedDate:   aws.Time(time.Now().UTC().AddDate(0, 0, -242)),
			RotationEnabled:   aws.Bool(true),
			LastRotatedDate:   aws.Time(time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC)),
			RotationLambdaARN: aws.String("arn:aws:lambda:us-east-1:123456789012:function:rotate-api-key"),
			RotationRules:     &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(30)},
			CreatedDate:       aws.Time(time.Date(2024, 8, 15, 10, 0, 0, 0, time.UTC)),
			Tags:              []smtypes.Tag{{Key: aws.String("Environment"), Value: aws.String("production")}},
		},
		// prod/codeartifact/npm-publish-token — required for secrets:codeartifact
		// related-panel pivot. checkSecretsCodeArtifact matches secret
		// names/tags containing "codeartifact" (no cache lookup — Wave1
		// name/tag heuristic only, no cross-reference to a specific repo id).
		{
			Name:             aws.String("prod/codeartifact/npm-publish-token"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/codeartifact/npm-publish-token-QwErTy"),
			Description:      aws.String("CodeArtifact publish token for the acme-npm repository"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -42)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -111)),
			RotationEnabled:  aws.Bool(false),
			CreatedDate:      aws.Time(time.Date(2025, 5, 1, 9, 0, 0, 0, time.UTC)),
			Tags:             []smtypes.Tag{{Key: aws.String("Environment"), Value: aws.String("production")}},
		},
		// Issue: DeletedDate set → Warning (pending deletion, restore window)
		{
			Name:             aws.String("dev/deprecated/old-webhook-key"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:dev/deprecated/old-webhook-key-EfGhIj"),
			Description:      aws.String("Deprecated webhook key scheduled for deletion"),
			LastAccessedDate: aws.Time(time.Date(2025, 10, 15, 0, 0, 0, 0, time.UTC)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -212)),
			RotationEnabled:  aws.Bool(false),
			CreatedDate:      aws.Time(time.Date(2024, 3, 1, 8, 0, 0, 0, time.UTC)),
			DeletedDate:      aws.Time(time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)),
		},
		// Issue: RotationEnabled=true (clears the rotation-disabled branch),
		// LastAccessedDate >180 days ago → Warning, DORMANT status
		// (secrets.state.dormant — the >180d-stale-access condition always
		// resolves to DORMANT, never the separate structural branch).
		{
			Name:             aws.String("prod/legacy/archive-decrypt-key"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/legacy/archive-decrypt-key-LmNoPq"),
			Description:      aws.String("Decryption key for legacy archive exports, rarely used"),
			LastAccessedDate: aws.Time(time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -89)),
			RotationEnabled:  aws.Bool(true),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(90)},
			CreatedDate:      aws.Time(time.Date(2024, 6, 1, 9, 0, 0, 0, time.UTC)),
		},
		// Issue: RotationEnabled=true and recently accessed (clears the
		// rotation-disabled and stale-access branches), LastChangedDate >365
		// days ago → Warning (secrets.value.stale).
		{
			Name:             aws.String("prod/app/long-lived-signing-key"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/app/long-lived-signing-key-RsTuVw"),
			Description:      aws.String("Message-signing key, actively read but never rotated"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -6)),
			LastChangedDate:  aws.Time(time.Date(2024, 12, 1, 0, 0, 0, 0, time.UTC)),
			RotationEnabled:  aws.Bool(true),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(180)},
			CreatedDate:      aws.Time(time.Date(2023, 11, 1, 9, 0, 0, 0, time.UTC)),
		},
		// Issue: RotationEnabled=true, NextRotationDate in the past → wave1
		// finding (CodeSecretStateRotationOverdue, SevWarn) → Warning
		// (secrets.state.rotation_overdue).
		{
			Name:             aws.String("prod/payments/stripe-webhook-secret"),
			ARN:              aws.String("arn:aws:secretsmanager:us-east-1:123456789012:secret:prod/payments/stripe-webhook-secret-NpQrSt"),
			Description:      aws.String("Stripe webhook signing secret — automatic rotation is past due"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -3)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -212)),
			RotationEnabled:  aws.Bool(true),
			NextRotationDate: aws.Time(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(90)},
			CreatedDate:      aws.Time(time.Date(2025, 4, 1, 9, 0, 0, 0, time.UTC)),
			Tags:             []smtypes.Tag{{Key: aws.String("Environment"), Value: aws.String("production")}},
		},
	}

	const (
		publicPolicySecretARN = "arn:aws:secretsmanager:us-east-1:123456789012:secret:" + SecretPublicPolicy + "-PbLcAn"
		crossAcctSecretARN    = "arn:aws:secretsmanager:us-east-1:123456789012:secret:" + SecretCrossAccountPolicy + "-XaCcTn"
		unreadableSecretARN   = "arn:aws:secretsmanager:us-east-1:123456789012:secret:" + SecretUnreadablePolicy + "-UnReAd"
	)
	secrets = append(secrets,
		// Resource policy open to every AWS principal.
		smtypes.SecretListEntry{
			Name:             aws.String(SecretPublicPolicy),
			ARN:              aws.String(publicPolicySecretARN),
			Description:      aws.String("Import token shared with a partner integration"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -3)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -20)),
			RotationEnabled:  aws.Bool(true),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(90)},
			CreatedDate:      aws.Time(time.Now().UTC().AddDate(0, 0, -200)),
		},
		// Resource policy naming a principal in another account.
		smtypes.SecretListEntry{
			Name:             aws.String(SecretCrossAccountPolicy),
			ARN:              aws.String(crossAcctSecretARN),
			Description:      aws.String("Read-only analytics credential shared with the reporting account"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -2)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -15)),
			RotationEnabled:  aws.Bool(true),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(90)},
			CreatedDate:      aws.Time(time.Now().UTC().AddDate(0, 0, -180)),
		},
		smtypes.SecretListEntry{
			Name:             aws.String(SecretUnreadablePolicy),
			ARN:              aws.String(unreadableSecretARN),
			Description:      aws.String("API key for the vendor bridge"),
			LastAccessedDate: aws.Time(time.Now().UTC().AddDate(0, 0, -1)),
			LastChangedDate:  aws.Time(time.Now().UTC().AddDate(0, 0, -30)),
			RotationEnabled:  aws.Bool(true),
			RotationRules:    &smtypes.RotationRulesType{AutomaticallyAfterDays: aws.Int64(90)},
			CreatedDate:      aws.Time(time.Now().UTC().AddDate(0, 0, -140)),
		},
	)

	unreadablePolicyDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"secretsmanager:GetSecretValue"`
	publicPolicyDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","NotAction":"secretsmanager:DeleteSecret","Resource":"*"}]}`
	crossAcctPolicyDoc := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::210987654321:role/acme-analytics-reader"},"Action":["secretsmanager:GetSecretValue"],"Resource":"*"}]}`

	for i := range 18 {
		name := secretNamePool[i]
		desc := secretDescPool[i]
		rotation := i%3 == 0
		lastAccessed := time.Now().UTC().AddDate(0, 0, -(47 - i%7))
		lastChanged := time.Now().UTC().AddDate(0, -(4 - i%3), -i)
		created := time.Date(2025, time.Month(1+i%12), 1+i, 10, 0, 0, 0, time.UTC)
		arn := fmt.Sprintf("arn:aws:secretsmanager:us-east-1:123456789012:secret:%s-%06x", name, i+1000)
		if name == "prod/kafka/sasl-password" {
			arn = KafkaSASLSecretARN
		}
		secrets = append(secrets, smtypes.SecretListEntry{
			Name:             aws.String(name),
			ARN:              aws.String(arn),
			Description:      aws.String(desc),
			LastAccessedDate: aws.Time(lastAccessed),
			LastChangedDate:  aws.Time(lastChanged),
			RotationEnabled:  aws.Bool(rotation),
			CreatedDate:      aws.Time(created),
		})
	}

	return &SecretsFixtures{
		Secrets: secrets,
		SecretValues: map[string]string{
			"prod/docdb/acme-docdb-prod": `{"username":"admin","password":"[REDACTED]"}`,
			"prod/database/primary":      `{"host":"prod-api-primary.cluster-c9xyz123.us-east-1.rds.amazonaws.com","port":"5432","username":"appuser","password":"[REDACTED]"}`,
			"prod/api/stripe-key":        `{"api_key":"[REDACTED]"}`,
			"prod/redis/auth-token":      `{"auth_token":"[REDACTED]"}`,
			"staging/database/mysql":     `{"host":"staging-mysql.c9xyz123.us-east-1.rds.amazonaws.com","port":"3306","username":"staginguser","password":"[REDACTED]"}`,
		},
		ResourcePolicies: map[string]string{
			SecretPublicPolicy:       publicPolicyDoc,
			publicPolicySecretARN:    publicPolicyDoc,
			SecretCrossAccountPolicy: crossAcctPolicyDoc,
			crossAcctSecretARN:       crossAcctPolicyDoc,
			SecretUnreadablePolicy:   unreadablePolicyDoc,
			unreadableSecretARN:      unreadablePolicyDoc,
		},
	}
})

func NewSecretsFixtures() *SecretsFixtures {
	return sharedSecretsFixtures()
}

func init() {
	Register(Pin{ShortName: "secrets", Rows: 39, Issues: 20, CoverageGaps: []string{"dim"}})
}
