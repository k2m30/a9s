// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// apigw_issue_enrichment.go — Wave 2 issue enrichment for the apigw resource type.
package aws

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	apigwtypes "github.com/aws/aws-sdk-go-v2/service/apigateway/types"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	apigatewayv2types "github.com/aws/aws-sdk-go-v2/service/apigatewayv2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// apigw canonical FindingCodes.
const (
	apigwCodeNoDeployedStages  domain.FindingCode = "apigw.no-deployed-stages"
	apigwCodeStageConfigIssues domain.FindingCode = "apigw.stage-config-issues"

	// CodeAPIGWNoAuthorizerPublic — a REST API reachable from the internet
	// with no authorizer and no scoped resource policy.
	CodeAPIGWNoAuthorizerPublic domain.FindingCode = "apigw.no-authorizer-public"
	// CodeAPIGWNoAuthorizer — any other API with no authorizer: a private
	// REST API, or an HTTP API, which has no private endpoint type.
	CodeAPIGWNoAuthorizer domain.FindingCode = "apigw.no-authorizer"
	// CodeAPIGWNoAccessLogs — a stage with no access log settings. One code
	// covers the REST and the HTTP lane so the badge counts the gap once.
	CodeAPIGWNoAccessLogs domain.FindingCode = "apigw.no-access-logs"
	// CodeAPIGWTracingOff — a REST stage with tracing switched off.
	CodeAPIGWTracingOff domain.FindingCode = "apigw.tracing-off"
	// CodeAPIGWStageVariableSecret — a REST stage variable whose value scans
	// as a credential. The value never leaves this package.
	CodeAPIGWStageVariableSecret domain.FindingCode = "apigw.stage-variable-secret" //nolint:gosec // G101 false positive: a finding code, not a credential
)

// EnrichAPIGatewayStage runs apigwSignals: GetStages per API, and the
// authorizer verdict of its methods or routes, returning a Finding for any API
// with stage-level throttling or access-log issues.
//
// Findings (severity "~" — informational):
//   - Any stage with DefaultRouteSettings.ThrottlingBurstLimit == 0 OR ThrottlingRateLimit == 0
//     → "no throttling configured (DoS risk)"
//   - Any stage with AccessLogSettings == nil → "access logs disabled"
//
// Findings are aggregated per API (one finding per API, covering all stages).
// Per-API errors → truncated.
func EnrichAPIGatewayStage(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, apigwSignals...)
}

// apigwAnswer is what one API's reads returned. The authorizer is read only
// for an API some stage deploys, which the stage read decides, so the two are
// one signal. The REST lane is a different API with different calls: an
// account with no REST client still gets its HTTP APIs enriched.
type apigwAnswer struct {
	read       bool
	ownAccount string

	// REST lane
	stages        *apigateway.GetStagesOutput
	stagesErr     error
	resources     []apigwtypes.Resource
	resComplete   bool
	resErr        error
	authorizerRan bool

	// HTTP and WebSocket lane
	v2Stages   []apigatewayv2types.Stage
	v2Complete bool
	v2Err      error
	routes     []apigatewayv2types.Route
	routesDone bool
	routesErr  error
	routesCut  error
}

var apigwSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[apigwAnswer]{
		Name: "GetStages and authorizers",
		Codes: []domain.FindingCode{
			apigwCodeNoDeployedStages, apigwCodeStageConfigIssues, CodeAPIGWNoAuthorizerPublic, CodeAPIGWNoAuthorizer,
			CodeAPIGWNoAccessLogs, CodeAPIGWTracingOff, CodeAPIGWStageVariableSecret,
		},
		Fields: []string{"stages_count"},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (apigwAnswer, error) {
			if p.Clients.APIGatewayV2 == nil {
				return apigwAnswer{}, nil
			}
			if apigwKind(r) == apigwKindREST {
				v1, ok := p.Clients.APIGatewayV1.(apigwV1API)
				if !ok {
					return apigwAnswer{}, nil
				}
				return apigwReadREST(ctx, p.Clients, v1, r), nil
			}
			return apigwReadHTTP(ctx, p.Clients, r), nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a apigwAnswer) error {
			switch {
			case !a.read:
				return nil
			case apigwKind(r) == apigwKindREST:
				return apigwJudgeREST(out, r, a)
			}
			return apigwJudgeHTTP(out, r, a)
		},
	},
}

func apigwReadREST(ctx context.Context, clients *ServiceClients, api apigwV1API, r resource.Resource) apigwAnswer {
	a := apigwAnswer{read: true}
	a.stages, a.stagesErr = api.GetStages(ctx, &apigateway.GetStagesInput{RestApiId: aws.String(r.ID)})
	if a.stagesErr == nil && !slices.ContainsFunc(a.stages.Item, func(st apigwtypes.Stage) bool { return aws.ToString(st.DeploymentId) != "" }) {
		return a
	}
	a.authorizerRan = true
	a.ownAccount = accountIDFromClients(ctx, clients, clients.IdentityStore())
	a.resources, a.resComplete, a.resErr = apigwRESTResources(ctx, clients, api, r.ID)
	return a
}

func apigwReadHTTP(ctx context.Context, clients *ServiceClients, r resource.Resource) apigwAnswer {
	a := apigwAnswer{read: true}
	stages, complete, fetchErr := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]apigatewayv2types.Stage, *string, error) {
		out, err := clients.APIGatewayV2.GetStages(ctx, &apigatewayv2.GetStagesInput{
			ApiId:     aws.String(r.ID),
			NextToken: token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.Items, out.NextToken, nil
	})
	a.v2Stages, a.v2Complete, a.v2Err = stages, complete, fetchErr
	if apigwHTTPUndeployed(a) {
		return a
	}
	a.routesDone = true
	api, ok := clients.APIGatewayV2.(APIGatewayV2GetRoutesAPI)
	if !ok {
		a.routesErr = errClientMissing
		return a
	}
	// GetRoutes pages by NextToken
	// (https://docs.aws.amazon.com/apigatewayv2/latest/api-reference/apis-apiid-routes.html).
	routes, routesComplete, routesErr := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]apigatewayv2types.Route, *string, error) {
		out, err := api.GetRoutes(ctx, &apigatewayv2.GetRoutesInput{ApiId: aws.String(r.ID), NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.Items, out.NextToken, nil
	})
	a.routes, a.routesErr = routes, routesErr
	if routesErr == nil && !routesComplete {
		a.routesCut = errPageCap
	}
	return a
}

// apigwHTTPUndeployed reports an API no stage deploys, once the whole stage
// walk answered: an API no stage deploys answers no caller, so whether its
// routes check one is not an exposure; the no-deployed-stage finding says why.
func apigwHTTPUndeployed(a apigwAnswer) bool {
	deployed := slices.ContainsFunc(a.v2Stages, func(st apigatewayv2types.Stage) bool { return aws.ToString(st.DeploymentId) != "" })
	return !deployed && a.v2Complete && a.v2Err == nil
}

func apigwJudgeHTTP(out *IssueEnricherResult, r resource.Resource, a apigwAnswer) error {
	apiID := r.ID
	stages := a.v2Stages
	stagesCountStr := resource.FormatExact(len(stages))
	if !a.v2Complete || a.v2Err != nil {
		stagesCountStr = resource.FormatTruncated(len(stages))
	}
	var rows []domain.DetailRow

	for _, stage := range stages {
		stageName := stage.StageName
		if stageName == nil {
			stageName = aws.String("(unnamed)")
		}

		if drs := stage.DefaultRouteSettings; drs != nil {
			noThrottle := (drs.ThrottlingBurstLimit != nil && *drs.ThrottlingBurstLimit == 0) ||
				(drs.ThrottlingRateLimit != nil && *drs.ThrottlingRateLimit == 0)
			if noThrottle {
				rows = append(rows, domain.DetailRow{
					Label: "Stage",
					Value: *stageName,
					Tier:  "~",
				})
				rows = append(rows, domain.DetailRow{
					Label: "Issue",
					Value: "no throttling configured (DoS risk)",
					Tier:  "~",
				})
			}
		}

		if stage.AccessLogSettings == nil {
			rows = append(rows, domain.DetailRow{
				Label: "Stage",
				Value: *stageName,
				Tier:  "~",
			})
			rows = append(rows, domain.DetailRow{
				Label: "Issue",
				Value: "access logs disabled",
				Tier:  "~",
			})
		}
	}

	var errs []error
	if a.routesDone {
		if err := apigwHTTPNoAuthorizer(out, r, a); err != nil {
			errs = append(errs, err)
		}
	}

	// A stage-count page cap is not a coverage gap on the row: the "+" on
	// stages_count is where it is reported, and the authorizer verdict above
	// is a separate call the stage walk says nothing about. A walk refused on
	// a later page keeps the stages it read as a lower bound; one refused
	// before any stage answered has no count to state, and "0+" would only
	// restate the row's mark.
	if a.v2Err != nil {
		errs = append(errs, a.v2Err)
	}
	if a.v2Err == nil || len(stages) > 0 {
		out.FieldUpdates[apiID] = map[string]string{"stages_count": stagesCountStr}
	}

	switch {
	case apigwHTTPUndeployed(a):
		apigwUndeployed(out, r)
	case len(rows) > 0:
		setWave2Finding(out, apiID, apigwCodeStageConfigIssues, rows)
	}
	return errors.Join(errs...)
}

// apigwUndeployed raises the no-deployed-stage finding: no stage of the API
// carries a DeploymentId, so none serves a call. The phrase says there are
// none; the row says what kind of API is sitting undeployed, which the phrase
// cannot.
func apigwUndeployed(result *IssueEnricherResult, r resource.Resource) {
	setWave2Finding(result, r.ID, apigwCodeNoDeployedStages, []domain.DetailRow{{
		Label: "Protocol",
		Value: strings.ToLower(apigwKind(r)),
		Tier:  "~",
	}})
}

// apigwV1API is the set of REST calls the enricher needs. It is reached by
// type assertion off clients.APIGatewayV1 rather than by widening
// APIGatewayV1API, so a client or fake that implements only the aggregate
// still satisfies it. Same shape as CodeArtifactListPackagesAPI.
type apigwV1API interface {
	APIGatewayV1GetResourcesAPI
	APIGatewayV1GetStagesAPI
}

// apigwJudgeREST evaluates the REST posture rules for one API. A call that
// failed or a resource policy that does not parse marks the row rather than
// reporting an API whose posture it could not read as clean, and leaves the
// rules the other call answers running.
func apigwJudgeREST(result *IssueEnricherResult, r resource.Resource, a apigwAnswer) error {
	apiID := r.ID
	emit := func(code domain.FindingCode, rows ...domain.DetailRow) {
		setWave2Finding(result, apiID, code, rows)
	}
	var errs []error
	if a.authorizerRan {
		errs = apigwRESTAuthorizerFindings(result, r, a)
	}
	if a.stagesErr != nil {
		return errors.Join(append(errs, a.stagesErr)...)
	}
	if !a.authorizerRan {
		apigwUndeployed(result, r)
	}
	for _, st := range a.stages.Item {
		name := aws.ToString(st.StageName)
		if st.AccessLogSettings == nil {
			emit(CodeAPIGWNoAccessLogs,
				domain.DetailRow{Label: "Stage", Value: name, Tier: "~"})
		}
		if !st.TracingEnabled {
			emit(CodeAPIGWTracingOff,
				domain.DetailRow{Label: "Stage", Value: name, Tier: "~"})
		}
		// Rows carry where and what kind, never the value itself.
		if rows := secretScanRows(st.Variables); len(rows) > 0 {
			emit(CodeAPIGWStageVariableSecret,
				append([]domain.DetailRow{{Label: "Stage", Value: name, Tier: "!"}}, rows...)...)
		}
	}
	return errors.Join(errs...)
}

// apigwRESTAuthorizerFindings is the no-authorizer rule for one REST API. It
// stands apart from the stage checks so a refused method read cannot take
// them with it.
//
// The fact is each method's AuthorizationType: an authorizer the API defines
// guards only the methods that name it, so the count of authorizers says
// nothing about whether a caller is checked.
func apigwRESTAuthorizerFindings(result *IssueEnricherResult, r resource.Resource, a apigwAnswer) []error {
	apiID := r.ID

	var opens []string
	for _, res := range a.resources {
		for verb, m := range res.ResourceMethods {
			if apigwOpenMethod(verb, aws.ToString(m.AuthorizationType)) {
				opens = append(opens, verb+" "+aws.ToString(res.Path))
			}
		}
	}
	open := len(opens) > 0
	err := a.resErr
	if err == nil && !open && !a.resComplete {
		err = errPageCap
	}
	var errs []error
	if err != nil {
		errs = append(errs, err)
	}
	if !open {
		return errs
	}
	endpoint := strings.ToLower(r.Fields["endpoint"])
	// A method with no IAM authorization admits an anonymous caller only
	// when the resource policy grants it and no Deny matches, so the API is
	// scoped unless it has no policy or an unscoped wildcard grant survives.
	policy := readPolicy("apigw", apigwRESTPolicy(r), a.ownAccount, "")
	switch {
	case policy.markUnread(result, apiID):
	case !policy.absent() && !policy.public():
	case endpoint == "":
		// The endpoint type is unknown, and the common contract's nil rule
		// makes an unread field unknown rather than misconfigured.
	case endpoint == "private":
		setWave2Finding(result, apiID, CodeAPIGWNoAuthorizer, []domain.DetailRow{
			apigwOpenRow("Open methods", opens, "~"),
			{Label: "Endpoint", Value: endpoint, Tier: "~"}})
	default:
		setWave2Finding(result, apiID, CodeAPIGWNoAuthorizerPublic, []domain.DetailRow{
			apigwOpenRow("Open methods", opens, "!"),
			{Label: "Endpoint", Value: endpoint, Tier: "!"}})
	}
	return errs
}

func apigwOpenRow(label string, opens []string, tier string) domain.DetailRow {
	return domain.DetailRow{Label: label, Value: strconv.Itoa(len(opens)), Tier: tier}
}

// apigwOpenMethod reports whether a method or route lets a caller through
// unchecked: its AuthorizationType is NONE. An OPTIONS method answers the
// browser's CORS preflight, which carries no credentials, so it is not an
// open method.
func apigwOpenMethod(verb, authorizationType string) bool {
	return authorizationType == "NONE" && !strings.EqualFold(verb, "OPTIONS")
}

// apigwRESTPolicy returns the API's resource policy document, which the
// fetcher keeps on the retained RestApi.
func apigwRESTPolicy(r resource.Resource) string {
	api, ok := r.RawStruct.(apigwtypes.RestApi)
	if !ok {
		return ""
	}
	return aws.ToString(api.Policy)
}

// apigwHTTPNoAuthorizer evaluates the no-authorizer rule for one HTTP or
// WebSocket (v2) API from its routes' AuthorizationType. There is no private
// endpoint type on v2, so an unauthorized one is always the warn code. A
// WebSocket API authorizes the connection on its $connect route alone, and a
// WebSocket API without one accepts every connection.
func apigwHTTPNoAuthorizer(result *IssueEnricherResult, r resource.Resource, a apigwAnswer) error {
	websocket := apigwKind(r) == "WEBSOCKET"
	connect := false
	var opens []string
	for _, rt := range a.routes {
		key := aws.ToString(rt.RouteKey)
		if websocket && key != "$connect" {
			continue
		}
		connect = connect || key == "$connect"
		if verb, _, _ := strings.Cut(key, " "); apigwOpenMethod(verb, string(rt.AuthorizationType)) {
			opens = append(opens, key)
		}
	}
	switch {
	case len(opens) > 0:
	case a.routesErr != nil:
		return a.routesErr
	case a.routesCut != nil:
		return a.routesCut
	case !websocket || connect:
		return nil
	default:
		opens = []string{"$connect"}
	}
	setWave2Finding(result, r.ID, CodeAPIGWNoAuthorizer, []domain.DetailRow{apigwOpenRow("Open routes", opens, tierOf(CodeAPIGWNoAuthorizer))})
	return a.routesErr
}
