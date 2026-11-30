// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/iampolicy"
)

// condCase is one row of the operator table that decides, for both the
// public-exposure verdict and the confused-deputy verdict, whether a
// condition positively narrows who may call. An operator narrows only when
// it asserts that a supported scoping key equals/matches a concrete value:
// Null asserts the key is *absent*, a negated operator asserts the key is
// anything *but* the listed value, IfExists lets a caller omit the key
// entirely, and an operator IAM does not define cannot be assumed to
// constrain anything. None of those narrow the principal.
type condCase struct {
	name string
	// cond is the JSON value of the statement's Condition block.
	cond string
	// restricts is true when the condition genuinely narrows the caller.
	restricts bool
	// sourceScope marks the cases whose key is a confused-deputy source
	// key, i.e. the cases the service-trust path must agree on.
	sourceScope bool
}

var operatorTable = []condCase{
	{
		name:        "Null on SourceArn requires the key to be absent",
		cond:        `{"Null":{"aws:SourceArn":"true"}}`,
		sourceScope: true,
	},
	{
		name:        "Null on SourceAccount",
		cond:        `{"Null":{"aws:SourceAccount":"false"}}`,
		sourceScope: true,
	},
	{
		name: "Null on SourceIp",
		cond: `{"Null":{"aws:SourceIp":"false"}}`,
	},
	{
		name:        "StringNotEquals on SourceArn allows every other ARN",
		cond:        `{"StringNotEquals":{"aws:SourceArn":"arn:aws:s3:::example-bucket"}}`,
		sourceScope: true,
	},
	{
		name:        "ArnNotLike on SourceArn",
		cond:        `{"ArnNotLike":{"aws:SourceArn":"arn:aws:s3:::example-bucket"}}`,
		sourceScope: true,
	},
	{
		name: "NotIpAddress on SourceIp",
		cond: `{"NotIpAddress":{"aws:SourceIp":"10.0.0.0/8"}}`,
	},
	{
		name: "Bool on SecureTransport constrains the channel, not the caller",
		cond: `{"Bool":{"aws:SecureTransport":"true"}}`,
	},
	{
		name:        "IfExists lets the caller omit the key",
		cond:        `{"StringEqualsIfExists":{"aws:SourceAccount":"123456789012"}}`,
		sourceScope: true,
	},
	{
		name:        "an operator IAM does not define",
		cond:        `{"UnknownFutureOperator":{"aws:SourceArn":"arn:aws:s3:::example-bucket"}}`,
		sourceScope: true,
	},
	{
		name:        "StringEquals on SourceArn with a wildcard value matches every ARN",
		cond:        `{"StringEquals":{"aws:SourceArn":"*"}}`,
		sourceScope: true,
	},
	{
		name:        "StringEquals on SourceAccount",
		cond:        `{"StringEquals":{"aws:SourceAccount":"123456789012"}}`,
		restricts:   true,
		sourceScope: true,
	},
	{
		name:        "ArnLike on SourceArn",
		cond:        `{"ArnLike":{"aws:SourceArn":"arn:aws:s3:::example-bucket"}}`,
		restricts:   true,
		sourceScope: true,
	},
	{
		// ForAllValues is true when the request does not carry the key, and
		// an anonymous request carries no aws:PrincipalOrgID.
		name: "ForAllValues:StringEquals on PrincipalOrgID holds for a request without the key",
		cond: `{"ForAllValues:StringEquals":{"aws:PrincipalOrgID":"o-abc123"}}`,
	},
	{
		name:      "ForAnyValue:StringEquals on PrincipalOrgID",
		cond:      `{"ForAnyValue:StringEquals":{"aws:PrincipalOrgID":"o-abc123"}}`,
		restricts: true,
	},
	{
		name:      "IpAddress on a scoped SourceIp range",
		cond:      `{"IpAddress":{"aws:SourceIp":"203.0.113.0/24"}}`,
		restricts: true,
	},
	{
		name: "StringEquals on SourceIp compares an address to a literal, not to a range",
		cond: `{"StringEquals":{"aws:SourceIp":"203.0.113.10"}}`,
	},
	{
		name:        "StringEqualsIgnoreCase on SourceAccount",
		cond:        `{"StringEqualsIgnoreCase":{"aws:SourceAccount":"123456789012"}}`,
		restricts:   true,
		sourceScope: true,
	},
	{
		name:        "StringEquals on SourceOrgID",
		cond:        `{"StringEquals":{"aws:SourceOrgID":"o-abc123"}}`,
		restricts:   true,
		sourceScope: true,
	},
	{
		name:        "a SourceArn value whose letters spell the ARN scaffolding is still a concrete value",
		cond:        `{"StringEquals":{"aws:SourceArn":"arnaws"}}`,
		restricts:   true,
		sourceScope: true,
	},
	{
		name:        "ArnLike on SourceArn with a bare partition wildcard matches every ARN",
		cond:        `{"ArnLike":{"aws:SourceArn":"arn:*"}}`,
		sourceScope: true,
	},
	{
		name:        "a set prefix IAM does not define is an unknown operator",
		cond:        `{"Bogus:StringEquals":{"aws:SourceArn":"arn:aws:s3:::example-bucket"}}`,
		sourceScope: true,
	},
	{
		name: "FunctionUrlAuthType NONE lets anyone invoke the URL",
		cond: `{"StringEquals":{"lambda:FunctionUrlAuthType":"NONE"}}`,
	},
	// AWS_IAM demands a signed request, and a signed caller from any AWS
	// account passes a Principal "*" resource policy.
	{
		name: "FunctionUrlAuthType AWS_IAM admits a signed caller from any account",
		cond: `{"StringEquals":{"lambda:FunctionUrlAuthType":"AWS_IAM"}}`,
	},
	{
		name: "ViaService names the service the request comes through, not the account behind it",
		cond: `{"StringEquals":{"kms:ViaService":"s3.us-east-1.amazonaws.com"}}`,
	},
	{
		name: "Endpoint names where a notification is delivered, not who may subscribe",
		cond: `{"StringEquals":{"sns:Endpoint":"https://hooks.example.com/sns"}}`,
	},
	{
		name:      "the default KMS key policy pairs ViaService with CallerAccount, which does scope",
		cond:      `{"StringEquals":{"kms:CallerAccount":"123456789012","kms:ViaService":"s3.us-east-1.amazonaws.com"}}`,
		restricts: true,
	},
	// An ARN condition value whose account field is "*" matches a principal in
	// every account, exactly as the principal "arn:aws:iam::*:root" does. The
	// value side reads that ARN the way the principal side does.
	{
		name: "PrincipalArn with a wildcard account and a wildcard resource",
		cond: `{"ArnLike":{"aws:PrincipalArn":"arn:aws:iam::*:*"}}`,
	},
	{
		name: "PrincipalArn with a wildcard account and a named role",
		cond: `{"ArnLike":{"aws:PrincipalArn":"arn:aws:iam::*:role/x"}}`,
	},
	{
		name: "PrincipalArn naming every account's root user",
		cond: `{"ArnLike":{"aws:PrincipalArn":"arn:aws:iam::*:root"}}`,
	},
	// A grant is non-public only at fixed values, "values that don't contain a
	// wildcard" (S3 User Guide, Blocking public access, The meaning of
	// "public"): a '*' in any field of the ARN leaves it public.
	{
		name: "PrincipalArn with a concrete account and a wildcard role name",
		cond: `{"ArnLike":{"aws:PrincipalArn":"arn:aws:iam::123456789012:role/*"}}`,
	},
	{
		name: "PrincipalArn with a wildcard partition and a wildcard account",
		cond: `{"ArnLike":{"aws:PrincipalArn":"arn:*:iam::*:root"}}`,
	},
	{
		name: "PrincipalArn with a wildcard partition and a concrete account",
		cond: `{"ArnLike":{"aws:PrincipalArn":"arn:*:iam::123456789012:root"}}`,
	},
	{
		name: "a SourceArn with a wildcard object path",
		cond: `{"ArnLike":{"aws:SourceArn":"arn:aws:s3:::example-bucket/*"}}`,
	},
	{
		name:        "a SourceArn naming a bucket keeps its empty account field, which is not a wildcard",
		cond:        `{"ArnLike":{"aws:SourceArn":"arn:aws:s3:::example-bucket"}}`,
		restricts:   true,
		sourceScope: true,
	},
	{
		name:        "a SourceArn whose resource field carries its own colons stays whole",
		cond:        `{"ArnLike":{"aws:SourceArn":"arn:aws:lambda:us-east-1:123456789012:function:acme-fn"}}`,
		restricts:   true,
		sourceScope: true,
	},
}

// A wildcard-principal Allow is public unless its condition positively
// narrows who may call. Anything short of that leaves the grant open to
// every AWS caller, so it must be reported public rather than conditioned.
func TestEvaluate_OperatorTableDecidesRestrictiveness(t *testing.T) {
	for _, tt := range operatorTable {
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"Statement":{"Effect":"Allow","Principal":{"AWS":"*"},"Action":"s3:GetObject","Resource":"arn:aws:s3:::example-bucket/*","Condition":` + tt.cond + `}}`
			ex := iampolicy.Evaluate(mustParse(t, doc), "123456789012")
			if ex.Public == tt.restricts {
				t.Errorf("Public = %v, want %v for Condition %s", ex.Public, !tt.restricts, tt.cond)
			}
			if ex.Conditioned != tt.restricts {
				t.Errorf("Conditioned = %v, want %v for Condition %s", ex.Conditioned, tt.restricts, tt.cond)
			}
		})
	}
}

// A service principal is protected against the confused-deputy problem only
// when the source-scope key is positively constrained. Presence of the key
// under Null or a negated operator protects nothing, so the same table that
// decides public exposure must decide this verdict too.
func TestHasServicePrincipalWithoutSourceScope_OperatorTableDecidesScoping(t *testing.T) {
	for _, tt := range operatorTable {
		if !tt.sourceScope {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"Statement":{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole","Condition":` + tt.cond + `}}`
			var want []string
			if !tt.restricts {
				want = []string{"lambda"}
			}
			got := mustParse(t, doc).HasServicePrincipalWithoutSourceScope()
			if !strSliceEqual(got, want) {
				t.Errorf("HasServicePrincipalWithoutSourceScope() = %v, want %v for Condition %s", got, want, tt.cond)
			}
		})
	}
}

// The source-scope keys are the ones naming the account or resource a
// service acts on behalf of. Other keys narrow a wildcard principal on a
// resource policy without answering the confused-deputy question at all: a
// service calls the role from AWS-owned addresses whoever asked it to, and
// an organisation ID says nothing about which of that organisation's
// resources triggered the call. These are the cases where the two lanes must
// answer differently, which is why they cannot be rows of the shared table.
//
// Together with the shared table's three source-key rows, which pin that
// each source key scopes on both lanes, this fixes the membership of the
// derived source list from outside the package in both directions.
func TestHasServicePrincipalWithoutSourceScope_CallerKeysAreNotSourceScoping(t *testing.T) {
	conds := []string{
		`{"IpAddress":{"aws:SourceIp":"203.0.113.0/24"}}`,
		`{"StringEquals":{"aws:PrincipalOrgID":"o-abc123"}}`,
	}
	for _, cond := range conds {
		t.Run(cond, func(t *testing.T) {
			doc := `{"Statement":{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole","Condition":` + cond + `}}`
			got := mustParse(t, doc).HasServicePrincipalWithoutSourceScope()
			if !strSliceEqual(got, []string{"lambda"}) {
				t.Errorf("HasServicePrincipalWithoutSourceScope() = %v, want [lambda] for %s", got, cond)
			}
		})
	}
}

// sts:ExternalId does not scope a wildcard-principal trust policy under any
// operator: any principal in any account that knows or guesses the value can
// present it, and AWS pairs the external ID with the partner's account in
// Principal, never with "*" (IAM User Guide, Access to AWS accounts owned by
// third parties: "The external ID is not a special value that you need to
// create explicitly"). Null on it demands the caller pass no external ID at
// all.
func TestEvaluateTrust_ExternalIDOperatorAware(t *testing.T) {
	tests := []struct {
		name       string
		cond       string
		wantPublic bool
	}{
		{
			name:       "StringEquals on sts:ExternalId leaves the wildcard trust open",
			cond:       `{"StringEquals":{"sts:ExternalId":"a9s-external-id"}}`,
			wantPublic: true,
		},
		{
			name:       "Null on sts:ExternalId scopes nothing",
			cond:       `{"Null":{"sts:ExternalId":"true"}}`,
			wantPublic: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"Statement":{"Effect":"Allow","Principal":{"AWS":"*"},"Action":"sts:AssumeRole","Condition":` + tt.cond + `}}`
			ex := iampolicy.Evaluate(mustParse(t, doc), "123456789012")
			if ex.Public != tt.wantPublic {
				t.Errorf("EvaluateTrust Public = %v, want %v", ex.Public, tt.wantPublic)
			}
			if ex.Conditioned == tt.wantPublic {
				t.Errorf("EvaluateTrust Conditioned = %v, want %v", ex.Conditioned, !tt.wantPublic)
			}
		})
	}
}

// An IAM ARN naming account "*" and resource "root" is every account's root
// user in whichever partition it names. GovCloud and China policies carry
// their own partition, so recognising only the commercial one lets an
// equally public grant read as private.
func TestEvaluate_WildcardRootPrincipalInEveryPartition(t *testing.T) {
	tests := []struct {
		name       string
		principal  string
		wantPublic bool
		wantCross  []string
	}{
		{
			name:       "commercial partition",
			principal:  "arn:aws:iam::*:root",
			wantPublic: true,
		},
		{
			name:       "china partition",
			principal:  "arn:aws-cn:iam::*:root",
			wantPublic: true,
		},
		{
			name:       "govcloud partition",
			principal:  "arn:aws-us-gov:iam::*:root",
			wantPublic: true,
		},
		{
			name:       "isolated partition",
			principal:  "arn:aws-iso-b:iam::*:root",
			wantPublic: true,
		},
		{
			name:      "named account root is one account, not everyone",
			principal: "arn:aws:iam::210987654321:root",
			wantCross: []string{"210987654321"},
		},
		{
			name:      "named account root in the china partition",
			principal: "arn:aws-cn:iam::210987654321:root",
			wantCross: []string{"210987654321"},
		},
		{
			name:      "wildcard account but a named user, not root",
			principal: "arn:aws:iam::*:user/admin",
		},
		{
			name:      "wildcard resource on a non-iam service",
			principal: "arn:aws:s3:::*",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"Statement":{"Effect":"Allow","Principal":{"AWS":"` + tt.principal + `"},"Action":"s3:GetObject","Resource":"arn:aws:s3:::example-bucket/*"}}`
			ex := iampolicy.Evaluate(mustParse(t, doc), "123456789012")
			if ex.Public != tt.wantPublic {
				t.Errorf("Public = %v, want %v for principal %s", ex.Public, tt.wantPublic, tt.principal)
			}
			if !strSliceEqual(ex.CrossAccount, tt.wantCross) {
				t.Errorf("CrossAccount = %v, want %v for principal %s", ex.CrossAccount, tt.wantCross, tt.principal)
			}
		})
	}
}

// pw1FunctionURLPolicy grants a wildcard principal the two permissions a
// function URL needs since October 2025, lambda:InvokeFunctionUrl narrowed
// only by lambda:FunctionUrlAuthType and lambda:InvokeFunction narrowed to
// calls made through the URL: the statements AWS writes for a NONE URL. With
// NONE the grant is what it says, an endpoint anyone may invoke, and the
// enricher that reads it through the engine has to say so.
func pw1FunctionURLPolicy(name, authType string) string {
	arn := "arn:aws:lambda:us-east-1:123456789012:function:" + name
	return `{"Version":"2012-10-17","Id":"default","Statement":[{"Sid":"FunctionURLAllowPublicAccess",` +
		`"Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunctionUrl","Resource":"` + arn + `",` +
		`"Condition":{"StringEquals":{"lambda:FunctionUrlAuthType":"` + authType + `"}}},` +
		`{"Sid":"FunctionURLInvokeAllowPublicAccess","Effect":"Allow","Principal":"*","Action":"lambda:InvokeFunction","Resource":"` + arn + `",` +
		`"Condition":{"Bool":{"lambda:InvokedViaFunctionUrl":"true"}}}]}`
}

func TestLambda_FunctionURLAuthTypeNoneGrantIsTheURLFinding(t *testing.T) {
	const name = "acme-url-policy-none"
	fake := &pw1LambdaPostureFake{
		policies:   map[string]string{name: pw1FunctionURLPolicy(name, "NONE")},
		urlConfigs: map[string][]lambdatypes.FunctionUrlConfig{name: t4OpenURL("pqr678")},
	}
	res := pw1EnrichLambda(t, fake, name)
	pw1RequireFinding(t, res.Findings[name], pw1LambdaCodeURLPublic,
		"function endpoint open without authentication", domain.SevBroken, "wave2")
}

// With AWS_IAM a caller in another account needs "permissions granted to them
// in a resource-based policy on the function" (Lambda Developer Guide,
// Control access to Lambda function URLs); Principal "*" grants that to every
// AWS account.
func TestLambda_PublicPolicy_FunctionURLAuthTypeIAMIsPublic(t *testing.T) {
	const name = "acme-url-policy-iam"
	fake := &pw1LambdaPostureFake{
		policies: map[string]string{name: pw1FunctionURLPolicy(name, "AWS_IAM")},
		urlConfigs: map[string][]lambdatypes.FunctionUrlConfig{name: {{
			FunctionUrl: aws.String("https://stu901.lambda-url.us-east-1.on.aws/"),
			AuthType:    lambdatypes.FunctionUrlAuthTypeAwsIam,
		}}},
	}
	res := pw1EnrichLambda(t, fake, name)
	if got := t4LambdaExposures(res, name); len(got) != 1 || got[0].Severity != domain.SevBroken {
		t.Errorf("exposure findings = %+v, want one Broken finding: every AWS account may call the URL", got)
	}
}
