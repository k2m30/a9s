// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// apigw_issue_enrichment.go — Wave 2 issue enrichment for the apigw resource type.
package aws

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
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
//     → "throttling limit of 0: every request rejected (HTTP 429)"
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

	// REST lane: deployed maps each deployment a stage names to the methods
	// it serves, path by path and verb by verb.
	stages        *apigateway.GetStagesOutput
	stagesErr     error
	deployed      map[string]map[string]map[string]apigwtypes.MethodSnapshot
	deployErr     error
	region        string
	authorizerRan bool

	// HTTP and WebSocket lane
	v2Stages   []apigatewayv2types.Stage
	v2Complete bool
	v2Err      error
	// routeSets are the routes each deployed stage serves: an auto-deploy
	// stage the API's current routes, any other stage its own deployment's.
	routeSets    []apigwRouteSet
	routesDone   bool
	routesErr    error
	routesCut    error
	routesUnread error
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
	if a.stagesErr != nil {
		return a
	}
	a.authorizerRan = true
	a.ownAccount = accountIDFromClients(ctx, clients, clients.IdentityStore())
	a.region = clients.Region
	a.deployed, a.deployErr = apigwDeployedMethods(ctx, api, r.ID, a.stages.Item)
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
	if a.v2Err != nil && len(stages) == 0 {
		return a
	}
	a.routesDone = true
	current := false
	var exported []string
	for _, st := range stages {
		switch {
		case aws.ToString(st.DeploymentId) == "":
		case aws.ToBool(st.AutoDeploy):
			current = true
		case apigwKind(r) == "WEBSOCKET":
			a.routesUnread = notInspected(checkAPIGWDeployedRoutesUnreadable)
		default:
			exported = append(exported, aws.ToString(st.StageName))
		}
	}
	for _, got := range readEach(ctx, exported, func(ctx context.Context, stage string) (apigwRouteSet, error) {
		return apigwExportedRoutes(ctx, clients.APIGatewayV2, r.ID, stage)
	}) {
		if got.err != nil {
			a.routesErr = errors.Join(a.routesErr, got.err)
			continue
		}
		a.routeSets = append(a.routeSets, got.answer)
	}
	// A stage past the walk's last page may serve routes no read here
	// judged, so with none found open the route verdict is not reached.
	if !complete {
		a.routesCut = errPageCap
	}
	if !current {
		return a
	}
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
	if routesErr != nil {
		a.routesErr = errors.Join(a.routesErr, routesErr)
	}
	set := apigwRouteSet{complete: routesComplete}
	for _, rt := range routes {
		set.routes = append(set.routes, apigwRoute{key: aws.ToString(rt.RouteKey), open: rt.AuthorizationType == apigatewayv2types.AuthorizationTypeNone})
	}
	if !routesComplete {
		a.routesCut = errPageCap
	}
	a.routeSets = append(a.routeSets, set)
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
			zeroLimit := (drs.ThrottlingBurstLimit != nil && *drs.ThrottlingBurstLimit == 0) ||
				(drs.ThrottlingRateLimit != nil && *drs.ThrottlingRateLimit == 0)
			if zeroLimit {
				rows = append(rows, domain.DetailRow{
					Label: "Stage",
					Value: *stageName,
					Tier:  "~",
				})
				rows = append(rows, domain.DetailRow{
					Label: "Issue",
					Value: "throttling limit of 0: every request rejected (HTTP 429)",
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
	APIGatewayV1GetDeploymentAPI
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
	// Without the stage list nothing says which deployment serves callers,
	// so no verdict that depends on one is reached.
	if a.stagesErr != nil {
		return a.stagesErr
	}
	result.FieldUpdates[apiID] = map[string]string{"stages_count": resource.FormatExact(len(a.stages.Item))}
	var err error
	if a.authorizerRan {
		err = apigwRESTAuthorizerFindings(result, r, a)
	} else {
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
	return err
}

// apigwRESTAuthorizerFindings is the no-authorizer rule for one REST API,
// judged from what its deployed stages serve: a change to the API reaches
// callers only once it is deployed. It stands apart from the stage checks so
// a refused deployment read cannot take them with it.
//
// The fact is each served method's AuthorizationType: an authorizer the API
// defines guards only the methods that name it, so the count of authorizers
// says nothing about whether a caller is checked. A method with no
// authorization admits an anonymous caller only when the resource policy has
// none, or grants that stage, verb and resource
// ("arn:partition:execute-api:region:account-id:api-id/stage/http-method/resource-path")
// and no Deny matches it.
func apigwRESTAuthorizerFindings(result *IssueEnricherResult, r resource.Resource, a apigwAnswer) error {
	apiID := r.ID
	policy := readPolicy("apigw", apigwRESTPolicy(r), a.ownAccount, "")
	opens := map[string]bool{}
	undecided := false
	for _, st := range a.stages.Item {
		stage := aws.ToString(st.StageName)
		for _, served := range apigwServedDeployments(st) {
			for path, verbs := range a.deployed[served] {
				for verb, m := range verbs {
					if !apigwOpenMethod(verb, aws.ToString(m.AuthorizationType)) {
						continue
					}
					if policy.absent() {
						opens[verb+" "+path] = true
						continue
					}
					if policy.unread() || a.region == "" || a.ownAccount == "" {
						undecided = true
						continue
					}
					methodARN := "arn:" + PartitionForRegion(a.region) + ":execute-api:" + a.region + ":" + a.ownAccount + ":" + apiID + "/" + stage + "/" + apigwRequestPattern(verb, path)
					public, decided := policy.publicFor("execute-api:Invoke", methodARN)
					undecided = undecided || !decided
					if public {
						opens[verb+" "+path] = true
					}
				}
			}
		}
	}
	err := a.deployErr
	switch {
	case undecided && policy.markUnread(result, apiID):
		return err
	case undecided && len(opens) == 0:
		err = errors.Join(err, notInspected(checkAPIGWMethodGrantUnknown))
	}
	openMethods := apigwOpenRow("Open methods", len(opens), a.deployErr != nil)
	endpoint := strings.ToLower(r.Fields["endpoint"])
	switch {
	case len(opens) == 0:
	case endpoint == "":
		// The endpoint type is unknown, and the common contract's nil rule
		// makes an unread field unknown rather than misconfigured.
	case endpoint == "private":
		setWave2Finding(result, apiID, CodeAPIGWNoAuthorizer, []domain.DetailRow{
			openMethods("~"),
			{Label: "Endpoint", Value: endpoint, Tier: "~"}})
	default:
		setWave2Finding(result, apiID, CodeAPIGWNoAuthorizerPublic, []domain.DetailRow{
			openMethods("!"),
			{Label: "Endpoint", Value: endpoint, Tier: "!"}})
	}
	return err
}

// apigwServedDeployments are the deployments a stage sends calls to: its
// own, and the canary deployment its CanarySettings name, which takes
// PercentTraffic of them.
func apigwServedDeployments(st apigwtypes.Stage) []string {
	var out []string
	for _, id := range []*string{st.DeploymentId, canaryDeployment(st)} {
		if aws.ToString(id) != "" {
			out = append(out, aws.ToString(id))
		}
	}
	return out
}

func canaryDeployment(st apigwtypes.Stage) *string {
	if st.CanarySettings == nil {
		return nil
	}
	return st.CanarySettings.DeploymentId
}

// apigwRequestPattern is "<verb>/<resource-path>" of the execute-api ARN as
// a pattern over the requests a method serves: ANY serves every verb, and a
// path parameter ({id}) or a greedy one ({proxy+}) stands for any value.
func apigwRequestPattern(verb, path string) string {
	if strings.EqualFold(verb, "ANY") {
		verb = "*"
	}
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, seg := range segments {
		if strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") {
			segments[i] = "*"
		}
	}
	return verb + "/" + strings.Join(segments, "/")
}

// checkAPIGWMethodGrantUnknown is the cause for an API whose resource policy
// decides an open method and whose method ARN, which names the session's
// Region and account, is not known.
const checkAPIGWMethodGrantUnknown = "Region or account unknown"

// apigwOpenRow is the count of what lets a caller through; cut says something
// was not read, where more of them may be.
func apigwOpenRow(label string, opens int, cut bool) func(tier string) domain.DetailRow {
	value := resource.FormatExact(opens)
	if cut {
		value = resource.FormatTruncated(opens)
	}
	return func(tier string) domain.DetailRow { return domain.DetailRow{Label: label, Value: value, Tier: tier} }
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
	api, ok := assertStruct[apigwtypes.RestApi](r.RawStruct)
	if !ok {
		return ""
	}
	return aws.ToString(api.Policy)
}

// apigwHTTPNoAuthorizer evaluates the no-authorizer rule for one HTTP or
// WebSocket (v2) API from the authorization of the routes its stages serve.
// There is no private endpoint type on v2, so an unauthorized one is always
// the warn code. A WebSocket API authorizes the connection on its $connect
// route alone, and a WebSocket API without one accepts every connection.
func apigwHTTPNoAuthorizer(result *IssueEnricherResult, r resource.Resource, a apigwAnswer) error {
	websocket := apigwKind(r) == "WEBSOCKET"
	opens := map[string]bool{}
	for _, set := range a.routeSets {
		connect := false
		for _, rt := range set.routes {
			if websocket && rt.key != "$connect" {
				continue
			}
			connect = connect || rt.key == "$connect"
			if verb, _, _ := strings.Cut(rt.key, " "); rt.open && !strings.EqualFold(verb, "OPTIONS") {
				opens[rt.key] = true
			}
		}
		if websocket && !connect && set.complete {
			opens["$connect"] = true
		}
	}
	switch {
	case len(opens) > 0:
	case a.routesErr != nil:
		return a.routesErr
	case a.routesCut != nil:
		return a.routesCut
	default:
		return a.routesUnread
	}
	setWave2Finding(result, r.ID, CodeAPIGWNoAuthorizer, []domain.DetailRow{apigwOpenRow("Open routes", len(opens), a.routesErr != nil || a.routesCut != nil || a.routesUnread != nil)(tierOf(CodeAPIGWNoAuthorizer))})
	return a.routesErr
}

// apigwRoute is one route a stage serves, and whether it lets a caller
// through unchecked.
type apigwRoute struct {
	key  string
	open bool
}

// apigwRouteSet is the routes one stage serves; complete is false when the
// read stopped short of the last page.
type apigwRouteSet struct {
	routes   []apigwRoute
	complete bool
}

// checkAPIGWDeployedRoutesUnreadable is the cause for a WebSocket API stage
// that serves a deployment, not the current routes: no read answers a
// WebSocket deployment's routes, and export covers HTTP APIs only.
const checkAPIGWDeployedRoutesUnreadable = "deployed routes not readable"

// apigwExportedRoutes is what an HTTP API stage serves: ExportApi with the
// stage's name exports that stage's definition rather than the latest
// configuration, as OpenAPI 3.0. A route an authorizer or IAM guards carries
// a security requirement, its own or the document's; one with none, or with
// an empty requirement, lets every caller through. The $default route is the
// "/$default" path, and ANY the x-amazon-apigateway-any-method operation.
func apigwExportedRoutes(ctx context.Context, client APIGatewayV2API, apiID, stage string) (apigwRouteSet, error) {
	api, ok := client.(APIGatewayV2ExportAPI)
	if !ok {
		return apigwRouteSet{}, errClientMissing
	}
	out, err := api.ExportApi(ctx, &apigatewayv2.ExportApiInput{
		ApiId:             aws.String(apiID),
		Specification:     aws.String("OAS30"),
		OutputType:        aws.String("JSON"),
		StageName:         aws.String(stage),
		IncludeExtensions: aws.Bool(true),
	})
	if err != nil {
		return apigwRouteSet{}, err
	}
	var doc struct {
		Security []map[string][]string                 `json:"security"`
		Paths    map[string]map[string]json.RawMessage `json:"paths"`
	}
	if out == nil || json.Unmarshal(out.Body, &doc) != nil || doc.Paths == nil {
		return apigwRouteSet{}, UnusableAnswerErr{Call: "ExportApi", Field: "paths"}
	}
	set := apigwRouteSet{complete: true}
	for path, ops := range doc.Paths {
		for name, raw := range ops {
			verb, isOp := apigwExportVerb(name)
			if !isOp {
				continue
			}
			var op struct {
				Security *[]map[string][]string `json:"security"`
			}
			if json.Unmarshal(raw, &op) != nil {
				return apigwRouteSet{}, UnusableAnswerErr{Call: "ExportApi", Field: "operation " + name + " " + path}
			}
			security := doc.Security
			if op.Security != nil {
				security = *op.Security
			}
			key := verb + " " + path
			if path == "/$default" {
				key = "$default"
			}
			set.routes = append(set.routes, apigwRoute{key: key, open: len(security) == 0 || slices.ContainsFunc(security, func(req map[string][]string) bool { return len(req) == 0 })})
		}
	}
	return set, nil
}

func apigwExportVerb(name string) (string, bool) {
	if name == "x-amazon-apigateway-any-method" {
		return "ANY", true
	}
	switch v := strings.ToUpper(name); v {
	case "GET", "PUT", "POST", "DELETE", "OPTIONS", "HEAD", "PATCH", "TRACE":
		return v, true
	}
	return "", false
}
