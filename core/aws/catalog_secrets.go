// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"net/url"
	"reflect"
	"strings"

	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/consolelink"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"

	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"
)

var secretsTypes = []catalog.ResourceTypeDef{ //nolint:gochecknoglobals // static catalog: intentional package-level var
	{
		Name:           "Secrets Manager",
		ShortName:      "secrets",
		RowTypes:       []reflect.Type{reflect.TypeFor[smtypes.SecretListEntry]()},
		RefToID:        secretsRefToID,
		LifecycleKey:   "status",
		HumanizeFields: []string{"status"},
		Aliases:        []string{"secrets", "secretsmanager", "sm"},
		Category:       "SECRETS & CONFIG",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "secretsmanager/secret?region="+region+"&name="+url.QueryEscape(r.ID))
		},
		FieldKinds: map[string]domain.Kind{
			"last_accessed":    domain.KindTime,
			"last_changed":     domain.KindTime,
			"rotation_enabled": domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "secret_name", Title: "Secret Name", Width: 36},
			{Key: "status", Title: "Status", Width: 10},
			{Key: "description", Title: "Description", Width: 30},
			{Key: "last_accessed", Title: "Last Accessed", Width: 18},
			{Key: "last_changed", Title: "Last Changed", Width: 18},
			{Key: "rotation_enabled", Title: "Rotation", Width: 10},
		},
		Color:          colorAnyFindingOrHealthy,
		StateEnum:      []string{secretsStateActive, secretsStateDeleted},
		NormalStates:   []string{secretsStateActive},
		UnknownState:   CodeSecretStateUnrecognised,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SecretsManager} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchSecretsPage(ctx, c.SecretsManager, continuationToken)
		}),
		Reveal: revealWithClients(func(ctx context.Context, c *ServiceClients, resourceID string) (string, error) {
			return RevealSecret(ctx, c.SecretsManager, resourceID)
		}),
		Wave2:     IssueEnricher{Priority: 100, Signals: secretsSignals},
		FieldKeys: []string{"secret_name", "description", "last_accessed", "last_changed", "rotation_enabled", "arn", "status"},
		Related: []domain.RelatedDef{
			{TargetType: "kms", DisplayName: "KMS Keys", Checker: checkSecretsKMS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "lambda", DisplayName: "Lambda (rotation)", Checker: checkSecretsLambda, NeedsTargetCache: true, Truncated: true, Distinct: "the rotation function in SecretListEntry.RotationLambdaARN"},
			{TargetType: "cfn", DisplayName: "CloudFormation", Checker: checkSecretsCFN, NeedsTargetCache: true, Truncated: true},
			{TargetType: "dbi", DisplayName: "RDS Instances", Checker: checkSecretsDBI, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "cb", DisplayName: "CodeBuild Projects", Checker: checkSecretsCB, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "codeartifact", DisplayName: "CodeArtifact Repositories", Checker: checkSecretsCodeArtifact},
			{TargetType: "eb", DisplayName: "Elastic Beanstalk", Checker: checkSecretsEB, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ecs-task", DisplayName: "ECS Tasks", Checker: checkSecretsECSTask, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "logs", DisplayName: "Log Groups", Checker: checkSecretsLogs, Truncated: true},
			{TargetType: "role", DisplayName: "IAM Roles", Checker: checkSecretsRole, Truncated: true},
			{TargetType: "sns", DisplayName: "SNS Topics", Checker: checkSecretsSNS},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("secrets")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "KmsKeyId", TargetType: "kms"},
			{FieldPath: "RotationLambdaARN", TargetType: "lambda"},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeSecretStateDeleted, Phrase: "scheduled for deletion", Severity: domain.SevBroken, Source: "wave1", Detail: "This secret is inside its recovery window and will be destroyed when the window ends, and applications reading it are failing already. Restore it now if anything still needs the value — once the window closes there is no way to get it back.", States: []string{secretsStateDeleted}, Class: catalog.LifecyclePendingDeletion, SeverityDeviates: true},
			unrecognisedStateDef(CodeSecretStateUnrecognised, "<status>", "wave1", "The secret carries a lifecycle a9s does not recognise, so a9s cannot tell whether applications can still read it. Check it in the Secrets Manager console before relying on it."),
			{Code: CodeSecretStateRotationOverdue, Phrase: "rotation overdue", Severity: domain.SevWarn, Source: "wave1", Detail: "Rotation is configured but the secret is past the interval it should have rotated in, so either the rotation function is failing or it was never invoked. Check the rotation function's logs, and run a rotation by hand to prove it works."},
			{Code: CodeSecretStateDormant, Phrase: "dormant", Severity: domain.SevWarn, Source: "wave1", Detail: "Nothing has read this secret in a long time, so it is either unused or read by something you have lost track of. Confirm which through CloudTrail, then delete it or record its owner — a live credential nobody watches is the one that leaks unnoticed."},
			{Code: CodeSecretRotationDisabled, Phrase: "rotation not enabled", Severity: domain.SevWarn, Source: "wave1", Detail: "The value never changes on a schedule, so a leaked copy stays valid until somebody notices and rotates it by hand. Turn on rotation with a function that can change the credential at its source."},
			{Code: CodeSecretStaleValue, Phrase: "value unchanged in over <N day(s)>", Severity: domain.SevWarn, Source: "wave1", Detail: "The value has not changed in over a year, so anyone who has ever held a copy still holds a working credential. Rotate it, and set up scheduled rotation so the next year does not look the same."},
		},
		// GetResourcePolicy omits ResourcePolicy for a secret with none.
		Policy: &catalog.PolicyDecl{Noun: "resource", Subject: "secret", Public: secretsCodePublicPolicy, Cross: secretsCodeCrossAccountPolicy, PublicSeverity: domain.SevBroken, Source: "wave2"},
	},
	{
		Name:           "SSM Parameters",
		ShortName:      "ssm",
		RowTypes:       []reflect.Type{reflect.TypeFor[ssmtypes.ParameterMetadata]()},
		RefToID:        ssmRefToID,
		LifecycleKey:   "risk",
		HumanizeFields: []string{"type"},
		Kind:           ssmKind,
		Kinds:          enumValues[ssmtypes.ParameterType](),
		Aliases:        []string{"ssm", "parameters", "parameter-store"},
		Category:       "SECRETS & CONFIG",
		CloudTrailKey:  "ResourceName:ID",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			name := strings.TrimPrefix(r.ID, "/")
			return consolelink.Regional(region, "systems-manager/parameters/"+name+"/description?region="+region)
		},
		FieldKinds: map[string]domain.Kind{
			"last_modified": domain.KindTime,
			"version":       domain.KindCount,
		},
		Columns: []domain.Column{
			{Key: "name", Title: "Name", Width: 40},
			{Key: "type", Title: "Type", Width: 14},
			{Key: "risk", Title: "Status", Width: 10},
			{Key: "version", Title: "Version", Width: 8},
			{Key: "last_modified", Title: "Last Modified", Width: 22},
			{Key: "description", Title: "Description", Width: 30},
		},
		Color:          colorAnyFindingOrHealthy,
		FetcherClients: clientsOf(func(c *ServiceClients) []any { return []any{c.SSM} }),
		Fetcher: fetcherWithClients(func(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
			return FetchSSMParametersPage(ctx, c.SSM, continuationToken)
		}),
		Reveal: revealWithClients(func(ctx context.Context, c *ServiceClients, resourceID string) (string, error) {
			return RevealSSMParameter(ctx, c.SSM, resourceID)
		}),
		FieldKeys: []string{"name", "type", "version", "last_modified", "description"},
		Related: []domain.RelatedDef{
			{TargetType: "kms", DisplayName: "KMS Key", Checker: checkSSMKMS, NeedsTargetCache: true, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("ssm")},
		},
		Navigable: []domain.NavigableField{
			{FieldPath: "KeyId", TargetType: "kms"},
		},
		Findings: []catalog.FindingDef{
			{Code: ssmCodePlaintextSensitive, Phrase: "plaintext value looks like a credential", Severity: domain.SevBroken, Source: "wave1", OnlyKinds: []string{string(ssmtypes.ParameterTypeString)}, Detail: "This parameter holds what looks like a credential in plain text, so it is unencrypted at rest and readable by anyone allowed to read parameters on that path. Store it as an encrypted parameter under a KMS key, update the readers, then rotate the exposed value."},
			{Code: ssmCodeStaleValue, Phrase: "not modified in over <N day(s)>", Severity: domain.SevWarn, Source: "wave1", OnlyKinds: []string{string(ssmtypes.ParameterTypeSecureString)}, Detail: "The parameter has not been touched in over a year, and if it holds a credential that credential has been valid all that time. Confirm it is still current, and rotate it if it is a secret."},
		},
	},
	{
		Name:           "KMS Keys",
		ShortName:      "kms",
		RowTypes:       []reflect.Type{reflect.TypeFor[*kmstypes.KeyMetadata]()},
		RefToID:        kmsRefToID,
		HumanizeFields: []string{"status", "MultiRegionKeyType"},
		Aliases:        []string{"kms", "keys"},
		Category:       "SECRETS & CONFIG",
		CloudTrailKey:  "ResourceName:ID",
		LifecycleKey:   "status",
		ConsoleURL: func(r domain.Resource, region, _ string) string {
			return consolelink.Regional(region, "kms/home?region="+region+"#/kms/keys/"+r.ID)
		},
		FieldKinds: map[string]domain.Kind{
			"rotation_enabled": domain.KindBool,
		},
		Columns: []domain.Column{
			{Key: "alias", Title: "Alias", Width: 32},
			{Key: "key_id", Title: "Key ID", Width: 38},
			{Key: "status", Title: "Status", Width: 12},
			{Key: "rotation_enabled", Title: "Rotation", Width: 10},
			{Key: "description", Title: "Description", Width: 36},
		},
		Color:                  colorAnyFindingOrHealthy,
		StateEnum:              enumValues[kmstypes.KeyState](),
		Kind:                   kmsKind,
		Kinds:                  kmsListedKinds,
		NormalStates:           []string{string(kmstypes.KeyStateEnabled)},
		UnknownState:           CodeKMSUnrecognisedState,
		FetcherClients:         clientsOf(func(c *ServiceClients) []any { return []any{c.KMS} }),
		Fetcher:                fetcherWithClients(FetchKMSKeysPage),
		Wave2:                  IssueEnricher{Priority: 100, Signals: kmsSignals},
		FetchByIDs:             fetchByIDsWithClients(FetchKMSKeysByIDs),
		FieldKeys:              []string{"alias", "key_id", "arn", "status", "description", "aliases", "multi_region_key_type", "degraded_finding", "name"},
		IssueEnricherFieldKeys: signalFields(kmsSignals...),
		Related: []domain.RelatedDef{
			{TargetType: "ebs", DisplayName: "EBS Volumes", Checker: checkKMSEBS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "dbi", DisplayName: "RDS Instances", Checker: checkKMSRDS, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "secrets", DisplayName: "Secrets Manager", Checker: checkKMSSecrets, NeedsTargetCache: true, Truncated: true, Mirror: true},
			{TargetType: "role", DisplayName: "IAM Roles (grants)", Checker: checkKMSRole, NeedsTargetCache: false, Truncated: true},
			{TargetType: "ct-events", DisplayName: "CloudTrail Events", Checker: ctEventsCheckerFor("kms")},
		},
		Findings: []catalog.FindingDef{
			{Code: CodeKMSStatePendingDeletion, Phrase: "pending deletion", Severity: domain.SevBroken, Source: "wave1", Detail: "The key is scheduled for destruction, and when the waiting period ends everything encrypted under it becomes permanently unreadable — snapshots, buckets, secrets and volumes alike. Cancel the deletion unless you have proven nothing still depends on it.", States: []string{"PendingDeletion", "PendingReplicaDeletion"}, Class: catalog.LifecyclePendingDeletion, SeverityDeviates: true},
			{Code: CodeKMSStateDisabled, Phrase: "disabled", Severity: domain.SevWarn, Source: "wave1", Detail: "The key cannot be used while it is disabled, so any read or write needing it fails now even though nothing has been destroyed. Re-enable it if that was not deliberate; the failures show up as permission errors in the services that use it.", States: []string{"Disabled"}, Class: catalog.LifecyclePaused, SeverityDeviates: true},
			{Code: CodeKMSStateUnavailable, Phrase: "<key state>", Severity: domain.SevBroken, Source: "wave1", Detail: "The key is not usable in the state it reports, and what to do depends on which state that is. A key awaiting imported material needs the material imported; one whose custom key store is disconnected needs the store reconnected before anything encrypted under it can be read.", States: []string{"PendingImport", "Unavailable"}, Class: catalog.LifecycleFailedLive},
			{Code: CodeKMSStateTransitional, Phrase: "<key state> in progress", Severity: domain.SevWarn, Source: "wave1", Detail: "The key is being created or updated, for example a multi-Region replica being copied or a key in a custom key store being set up, and becomes usable on its own once AWS finishes. Wait it out before treating a failed encrypt or decrypt as a permission problem.", States: []string{"Creating", "Updating"}, Class: catalog.LifecycleTransitional},
			unrecognisedStateDef(CodeKMSUnrecognisedState, "<key state>", "wave1", "AWS reports a key state a9s does not recognise, so a9s cannot tell whether the key can be used. Check the key in the AWS console before relying on it."),
			{Code: CodeKMSAccessDenied, Phrase: "access denied (kms:DescribeKey)", Severity: domain.SevBroken, Source: "wave1", Detail: "This key's state could not be read because the key policy or your own IAM policy denies it, so nothing here can be judged — the key may be healthy or pending deletion and this view cannot tell you which. Grant the role you browse with permission to describe the key."},
			DetailsUnavailableFindingDef("kms"),
			{Code: kmsCodeRotationDisabled, Phrase: "key rotation disabled", Severity: domain.SevWarn, Source: "wave2", NotKinds: []string{kmsKindAWSManaged, kmsKindReplica}, Detail: "The key material never changes on a schedule, so anything that has ever been able to decrypt with this key still can. Turn on automatic rotation if this is a symmetric customer managed key with AWS-generated material, the only kind that supports it; for an asymmetric key, a message-authentication key, one with imported material, or one in a custom key store, plan a manual rotation to a new key and re-encrypt what depends on it."},
		},
		// "Every KMS key must have exactly one key policy" (AWS KMS Developer
		// Guide, Key policies in AWS KMS).
		Policy: &catalog.PolicyDecl{Noun: "key", Subject: "key", Public: kmsCodePublicPolicy, Cross: kmsCodeCrossAccountPolicy, PublicSeverity: domain.SevBroken, Source: "wave2", Required: true, NotKinds: []string{kmsKindAWSManaged}},
	},
}
