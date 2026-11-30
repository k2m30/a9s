// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// lambda_issue_enrichment.go — Wave 2 issue enrichment for the lambda
// resource type: the function's lifecycle state, who is allowed to invoke
// it, and whether it answers unauthenticated HTTP.
package aws

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// lambda Wave-2 canonical FindingCodes.
const (
	lambdaCodePublicPolicy       domain.FindingCode = "lambda.public-policy"
	lambdaCodeCrossAccountPolicy domain.FindingCode = "lambda.cross-account-policy"
	lambdaCodeFunctionURLPublic  domain.FindingCode = "lambda.function-url-public"
)

// EnrichLambdaPosture runs lambdaSignals: per function, GetFunction for its
// lifecycle state (ListFunctions returns none of State, StateReasonCode or
// LastUpdateStatus), GetPolicy and ListFunctionUrlConfigs for who may invoke
// it, and, for a function with no dead-letter queue,
// ListFunctionEventInvokeConfigs for an on-failure destination. All of them
// are read-only.
func EnrichLambdaPosture(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, lambdaSignals...)
}

// lambdaSignals are lambda's Wave 2 reads. The verdicts on the policy and the
// dead-letter queue are gated by the function's lifecycle state, which only
// GetFunction returns; it writes the state field, so it is judged first. The
// exposure reads take GetFunction's answer (lambdaFunction) before their own
// calls: a policy read of a deleted function answers "no policy", and only
// GetFunction can say the function is gone. The signals stay in the order
// their findings are listed.
var lambdaSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// Who may invoke the function and through which endpoint is one join of
	// the policy and the URL reads (lambdaExposure), so the reads are one
	// signal. A failed policy read decides neither exposure finding; a failed
	// URL read leaves the policy's own grants standing.
	&Signal[lambdaExposureAnswer]{
		Name:  "GetPolicy and ListFunctionUrlConfigs",
		Codes: []domain.FindingCode{lambdaCodePublicPolicy, lambdaCodeCrossAccountPolicy, lambdaCodeFunctionURLPublic},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (lambdaExposureAnswer, error) {
			api, ok := p.Clients.Lambda.(interface {
				LambdaGetPolicyAPI
				LambdaListFunctionUrlConfigsAPI
			})
			if !ok {
				return lambdaExposureAnswer{}, nil
			}
			if _, err := lambdaFunction(ctx, p, r); err != nil {
				if _, gone := errors.AsType[unreachableErr](err); gone {
					return lambdaExposureAnswer{}, err
				}
			}
			a := lambdaExposureAnswer{read: true, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore())}
			a.policy, a.policyErr = lambdaPolicy(ctx, api, r.ID, "")
			a.urls, a.urlErr = lambdaFunctionURLs(ctx, api, r.ID)
			a.urlPolicies, a.qualifierErrs = lambdaURLPolicies(ctx, api, r.ID, a.urls)
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a lambdaExposureAnswer) error {
			if !a.read {
				return nil
			}
			class, state, _ := lambdaLifecycle(r)
			read := func(doc string) policyReading { return readPolicy("lambda", doc, a.ownAccount, r.Fields["arn"]) }
			if a.policyErr == nil {
				a.urlPolicies[""] = a.policy
			}
			undecided := lambdaExposure(out, r.ID, read, a.urlPolicies, a.urls, a.urlErr == nil, class, state)
			// Two calls refused for two different actions are two grants the
			// operator needs, so each failed read is its own cause.
			var errs []error
			for _, err := range append([]error{a.policyErr, a.urlErr, undecided}, a.qualifierErrs...) {
				if err != nil && !isLambdaNoPolicy(err) {
					errs = append(errs, err)
				}
			}
			return errors.Join(errs...)
		},
	},
	&Signal[*lambdatypes.FunctionConfiguration]{
		Name: "GetFunction",
		Codes: []domain.FindingCode{
			CodeLambdaStatePending, CodeLambdaStateFailed, CodeLambdaInactive, CodeLambdaDeactivating,
			CodeLambdaDeactivated, CodeLambdaActiveNonInvocable, CodeLambdaDeleting, CodeLambdaUnrecognisedState,
			CodeLambdaLastUpdateFailed,
		},
		Fields: []string{"state", "last_update_status"},
		Read:   lambdaFunction,
		Judge: func(out *IssueEnricherResult, r resource.Resource, cfg *lambdatypes.FunctionConfiguration) error {
			if cfg == nil {
				return nil
			}
			out.FieldUpdates[r.ID] = map[string]string{
				"state":              string(cfg.State),
				"last_update_status": string(cfg.LastUpdateStatus),
			}
			if f, ok := StateFinding("lambda", string(cfg.State)); ok {
				setWave2Finding(out, r.ID, f.Code, nil, domain.HumanizeStatusPhrase(string(cfg.State)))
			}
			if cfg.LastUpdateStatus == lambdatypes.LastUpdateStatusFailed {
				setWave2Finding(out, r.ID, CodeLambdaLastUpdateFailed, nil)
			}
			return nil
		},
	},
	&Signal[bool]{
		Name:    "ListFunctionEventInvokeConfigs",
		Codes:   []domain.FindingCode{CodeLambdaNoDLQ},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["dlq_target_arn"] == "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
			api, ok := p.Clients.Lambda.(LambdaListFunctionEventInvokeConfigsAPI)
			if !ok {
				return true, nil
			}
			found, err := lambdaHasOnFailureDestination(ctx, api, r.ID)
			if noCallMade(err) {
				return true, nil
			}
			return found, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, failureTarget bool) error {
			if failureTarget {
				return nil
			}
			class, state, known := lambdaLifecycle(r)
			if !known {
				return notInspected(checkLambdaStateUnknown)
			}
			if catalog.Applies("lambda", CodeLambdaNoDLQ, class, state, "") {
				setWave2Finding(out, r.ID, CodeLambdaNoDLQ, nil)
			}
			return nil
		},
	},
}

// lambdaExposureAnswer is what the policy and URL reads returned for one
// function; read is false when the session has no client that serves them.
type lambdaExposureAnswer struct {
	read          bool
	ownAccount    string
	policy        string
	policyErr     error
	urls          []lambdatypes.FunctionUrlConfig
	urlErr        error
	urlPolicies   map[string]string
	qualifierErrs []error
}

// checkLambdaStateUnknown is what a function records when the dead-letter
// verdict, which only some lifecycle states allow, has no state to read: the
// GetFunction read did not answer this pass.
const checkLambdaStateUnknown = "function state unknown"

// lambdaLifecycle is the lifecycle the GetFunction signal wrote on the row; a
// function whose state is empty is judged as running normally. known is
// false when the row holds no state at all: the GetFunction read did not
// answer.
func lambdaLifecycle(r resource.Resource) (class catalog.LifecycleClass, state string, known bool) {
	state, known = r.Fields["state"]
	if state == "" {
		return catalog.LifecycleNormal, "", known
	}
	return LifecycleClassOf("lambda", state), state, known
}

// lambdaHasOnFailureDestination reports whether the unpublished version of
// the function sends asynchronous events that exhausted their retries to an
// on-failure destination, which Lambda accepts "in addition to or instead of
// a dead-letter queue". The row is that version: ListFunctions returns "the
// version-specific configuration" of the unpublished version unless
// FunctionVersion is ALL, so its DeadLetterConfig is $LATEST's. An event
// invoke configuration belongs to "a function, version, or alias"
// (PutFunctionEventInvokeConfig), and only the one on the unqualified
// function or $LATEST applies to events sent to it. A function with no
// configuration lists none.
func lambdaHasOnFailureDestination(ctx context.Context, api LambdaListFunctionEventInvokeConfigsAPI, name string) (bool, error) {
	// ListFunctionEventInvokeConfigs pages by Marker and NextMarker
	// (https://docs.aws.amazon.com/lambda/latest/api/API_ListFunctionEventInvokeConfigs.html).
	configs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]lambdatypes.FunctionEventInvokeConfig, *string, error) {
		out, err := api.ListFunctionEventInvokeConfigs(ctx, &lambda.ListFunctionEventInvokeConfigsInput{FunctionName: aws.String(name), Marker: marker})
		if err != nil {
			return nil, nil, err
		}
		if out == nil {
			return nil, nil, UnusableAnswerErr{Call: "ListFunctionEventInvokeConfigs", Field: "event invoke configs"}
		}
		return out.FunctionEventInvokeConfigs, out.NextMarker, nil
	})
	if err != nil {
		return false, err
	}
	found := slices.ContainsFunc(configs, func(c lambdatypes.FunctionEventInvokeConfig) bool {
		q := lambdaQualifier(aws.ToString(c.FunctionArn))
		return (q == "" || q == "$LATEST") && c.DestinationConfig != nil && c.DestinationConfig.OnFailure != nil && aws.ToString(c.DestinationConfig.OnFailure.Destination) != ""
	})
	if !found && !complete {
		return false, errPageCap
	}
	return found, nil
}

// lambdaFunction is the function's GetFunction answer, read once per pass for
// every signal that needs it; nil without a client that serves it.
func lambdaFunction(ctx context.Context, p SignalPass, r resource.Resource) (*lambdatypes.FunctionConfiguration, error) {
	return passOnce(p, "lambda/function/"+r.ID, func() (*lambdatypes.FunctionConfiguration, error) {
		api, ok := p.Clients.Lambda.(LambdaGetFunctionAPI)
		if !ok {
			return nil, nil
		}
		cfg, err := lambdaGetConfiguration(ctx, api, r.ID)
		if isLambdaNoPolicy(err) {
			// Gone between the list call and this one: a race, not a
			// failure to log, and nothing was inspected either.
			return nil, unreachable(notInspected("GetFunction"))
		}
		return cfg, err
	})
}

// lambdaGetConfiguration reads the function's configuration through
// GetFunction. An answer without one is an error, never an empty state.
func lambdaGetConfiguration(ctx context.Context, api LambdaGetFunctionAPI, name string) (*lambdatypes.FunctionConfiguration, error) {
	out, err := api.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: aws.String(name)})
	if err != nil {
		return nil, err
	}
	if out == nil || out.Configuration == nil {
		return nil, UnusableAnswerErr{Call: "GetFunction", Field: "configuration"}
	}
	return out.Configuration, nil
}

// lambdaPolicy reads the resource policy of the function, or of one of its
// aliases or versions when qualifier is set. A missing policy is the healthy
// answer, returned as ResourceNotFoundException.
func lambdaPolicy(ctx context.Context, api LambdaGetPolicyAPI, name, qualifier string) (string, error) {
	in := &lambda.GetPolicyInput{FunctionName: aws.String(name)}
	if qualifier != "" {
		in.Qualifier = aws.String(qualifier)
	}
	out, err := api.GetPolicy(ctx, in)
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", nil
	}
	return aws.ToString(out.Policy), nil
}

func lambdaFunctionURLs(ctx context.Context, api LambdaListFunctionUrlConfigsAPI, name string) ([]lambdatypes.FunctionUrlConfig, error) {
	// ListFunctionUrlConfigs pages by Marker and NextMarker
	// (https://docs.aws.amazon.com/lambda/latest/api/API_ListFunctionUrlConfigs.html).
	configs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]lambdatypes.FunctionUrlConfig, *string, error) {
		out, err := api.ListFunctionUrlConfigs(ctx, &lambda.ListFunctionUrlConfigsInput{FunctionName: aws.String(name), Marker: marker})
		if err != nil {
			return nil, nil, err
		}
		if out == nil {
			return nil, nil, UnusableAnswerErr{Call: "ListFunctionUrlConfigs", Field: "function URL configs"}
		}
		return out.FunctionUrlConfigs, out.NextMarker, nil
	})
	if err != nil {
		return nil, err
	}
	if !complete {
		return nil, errPageCap
	}
	return configs, nil
}

// lambdaURLQualifier is the alias a function URL belongs to; "" for a URL on
// the function itself.
func lambdaURLQualifier(u lambdatypes.FunctionUrlConfig) string {
	return lambdaQualifier(aws.ToString(u.FunctionArn))
}

// lambdaQualifier is the version or alias a function ARN names
// ("…:function:<name>:<qualifier>"); "" for an unqualified ARN.
func lambdaQualifier(functionARN string) string {
	a, ok := ARNForService(functionARN, "lambda")
	if !ok {
		return ""
	}
	if parts := strings.Split(a.Resource, ":"); len(parts) == 3 {
		return parts[2]
	}
	return ""
}

// lambdaURLPolicies reads the resource policy of each alias a URL belongs to,
// once per alias: a policy is per qualifier, so an alias URL is authorized by
// its alias's policy alone ("The scope of that permission depends on whether
// you apply it to an alias, a version, or the entire function"). An alias
// with no policy maps to "". The unqualified policy is the caller's own read.
func lambdaURLPolicies(ctx context.Context, api LambdaGetPolicyAPI, name string, urls []lambdatypes.FunctionUrlConfig) (map[string]string, []error) {
	policies := map[string]string{}
	var errs []error
	for _, u := range urls {
		q := lambdaURLQualifier(u)
		if _, seen := policies[q]; seen || q == "" {
			continue
		}
		doc, err := lambdaPolicy(ctx, api, name, q)
		if err != nil && !isLambdaNoPolicy(err) {
			errs = append(errs, err)
			continue
		}
		policies[q] = doc
	}
	return policies, errs
}

// lambdaInvokeURLAction is the action a function URL call is authorized by.
// "If you delete your function URL with auth type NONE, Lambda doesn't
// automatically delete the associated resource-based policy", and the grant
// reaches nothing without a URL.
const lambdaInvokeURLAction = "lambda:InvokeFunctionUrl"

const lambdaInvokeAction = "lambda:InvokeFunction"

// "Starting in October 2025, new function URLs will require both
// lambda:InvokeFunctionUrl and lambda:InvokeFunction permissions" (Lambda
// Developer Guide, "Control access to Lambda function URLs"). The day in
// October is not stated: a URL created before the month is authorized by
// lambda:InvokeFunctionUrl alone, one created after it needs both, and one
// created during it falls under either.
var (
	lambdaURLOneGrantBefore = time.Date(2025, time.October, 1, 0, 0, 0, 0, time.UTC)  //nolint:gochecknoglobals // a documented AWS date
	lambdaURLBothGrantsFrom = time.Date(2025, time.November, 1, 0, 0, 0, 0, time.UTC) //nolint:gochecknoglobals // a documented AWS date
)

// opens says whether g lets everyone call u, and whether that is decided.
// With both grants or neither the creation time does not matter; with one
// of the two it decides the permission model, and a URL whose creation time
// is unknown or inside October 2025 is undecided.
func (g functionURLGrant) opens(u lambdatypes.FunctionUrlConfig) (open, decided bool) {
	if g.url == g.invoke {
		return g.url, true
	}
	created, ok := lambdaTime(aws.ToString(u.CreationTime))
	switch {
	case !ok:
		return false, false
	case created.Before(lambdaURLOneGrantBefore):
		return g.url, true
	case created.Before(lambdaURLBothGrantsFrom):
		return false, false
	}
	return false, true
}

// lambdaTime parses the ISO-8601 time Lambda returns
// ("YYYY-MM-DDThh:mm:ss.sTZD").
func lambdaTime(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.000-0700", "2006-01-02T15:04:05-0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// lambdaExposure is the one join of the function's resource policies and its
// URLs, raising both exposure findings so one fact is one finding. policies
// holds the document of the function (absent when the function has no policy
// or its read failed) and of each alias a URL belongs to; a qualifier missing from it is
// one whose read failed, and its URLs are undecided. Each URL is judged by the
// policy of its own qualifier, through functionURLGrant.opens:
//   - a URL whose AuthType is NONE that the grants open is
//     lambda.function-url-public: anyone on the internet can call it;
//   - a public grant that reaches the function directly is
//     lambda.public-policy, and so are URL grants that open the function's
//     own URL when that URL requires signed requests, which any AWS account
//     can sign;
//   - URL grants with no URL raise nothing.
//
// urlsRead is false when the URL read failed: the URL grants are then
// undecided, and the failed read marks the row. The error names a URL whose
// grants do not decide it.
func lambdaExposure(result *IssueEnricherResult, id string, read func(doc string) policyReading, policies map[string]string, urls []lambdatypes.FunctionUrlConfig, urlsRead bool, class catalog.LifecycleClass, state string) error {
	var open *lambdatypes.FunctionUrlConfig
	signed, undecided := false, false
	for i, u := range urls {
		q := lambdaURLQualifier(u)
		doc, ok := policies[q]
		if !ok {
			continue
		}
		grant, _ := read(doc).functionURLGrants()
		opens, decided := grant.opens(u)
		undecided = undecided || !decided
		if !opens {
			continue
		}
		switch {
		case u.AuthType == lambdatypes.FunctionUrlAuthTypeNone:
			if open == nil {
				open = &urls[i]
			}
		case q == "":
			signed = true
		}
	}
	if open != nil && catalog.Applies("lambda", lambdaCodeFunctionURLPublic, class, state, "") {
		rows := []domain.DetailRow{{Label: "Endpoint auth", Value: "none", Tier: "!"}}
		if q := lambdaURLQualifier(*open); q != "" {
			rows = append(rows, domain.DetailRow{Label: "Alias", Value: q, Tier: "!"})
		}
		if open.Cors != nil && slices.Contains(open.Cors.AllowOrigins, "*") {
			rows = append(rows, domain.DetailRow{Label: "Allowed origins", Value: "any", Tier: "!"})
		}
		setWave2Finding(result, id, lambdaCodeFunctionURLPublic, rows)
	}
	var err error
	if undecided {
		err = notInspected(checkLambdaURLModelUndetermined)
	}
	doc, hasPolicy := policies[""]
	if !hasPolicy {
		return err
	}
	p := read(doc)
	if p.public() {
		_, otherGrant := p.functionURLGrants()
		ownNoneURL := slices.ContainsFunc(urls, func(u lambdatypes.FunctionUrlConfig) bool {
			return lambdaURLQualifier(u) == "" && u.AuthType == lambdatypes.FunctionUrlAuthTypeNone
		})
		p = p.publicOnlyIf(otherGrant || (urlsRead && signed && !ownNoneURL))
	}
	p.raiseIn(result, id, class, state)
	return err
}

// checkLambdaURLModelUndetermined is the cause for a function URL whose
// policy grants one of the two actions a call may need and whose creation
// time does not say whether the second is needed.
const checkLambdaURLModelUndetermined = "function URL permission model undetermined"

// isLambdaNoPolicy reports the wire code Lambda answers when the thing asked
// for is absent: "no resource policy / no URL config" (healthy) from GetPolicy
// and ListFunctionUrlConfigs, "the function no longer exists" from
// GetFunction.
func isLambdaNoPolicy(err error) bool {
	return ErrCodeIs(err, "ResourceNotFoundException")
}
