// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// lambda_related.go contains Lambda function related-resource checker functions.
package aws

import (
	"cmp"
	"context"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// checkLambdaRole extracts the Role ARN from the Lambda FunctionConfiguration RawStruct.
// It extracts the role name from the last path segment of the ARN (after the last "/")
// and searches the role cache by name.
func checkLambdaRole(_ context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	fn, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	if !ok {
		return NotRead("role")
	}
	if fn.Role == nil || *fn.Role == "" {
		return foundNone("role", "fn.Role")
	}
	// The execution Role ARN normalizes to the role name, which is the role's
	// Resource.ID (roles keyed by name; role FetchByIDs drives the drill), so
	// it resolves by identity.
	return relatedRefs("role", []string{*fn.Role}, refContext(clients, cache, "role"))
}

func checkLambdaAlarms(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	return alarmIDsByDimension(ctx, clients, cache, "lambda", res)
}

// checkLambdaLogs searches the logs cache for the CloudWatch log group for this function.
// Default: /aws/lambda/{function-name}, with custom override via LoggingConfig.
func checkLambdaLogs(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	functionName := res.ID
	if functionName == "" {
		functionName = res.Name
	}
	if functionName == "" {
		return keyMissing("logs", "functionName")
	}

	expectedLogGroup := "/aws/lambda/" + functionName
	fn, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	if ok && fn.LoggingConfig != nil && fn.LoggingConfig.LogGroup != nil && *fn.LoggingConfig.LogGroup != "" {
		expectedLogGroup = *fn.LoggingConfig.LogGroup
	}

	logList, truncated, err := relatedResourcesFor(ctx, clients, cache, "logs")
	if err != nil {
		return ReadFailed("logs", err)
	}
	if logList == nil {
		return NotRead("logs")
	}

	var ids []string
	for _, logRes := range logList {
		if logRes.ID == expectedLogGroup {
			ids = append(ids, logRes.ID)
		}
	}
	return relatedResultTrunc("logs", ids, truncated)
}

// checkLambdaSG extracts security group IDs from the Lambda FunctionConfiguration's
// VpcConfig.SecurityGroupIds (only present for VPC-attached functions).
func checkLambdaSG(_ context.Context, _ any, res resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
	fn, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	if !ok {
		return NotRead("sg")
	}
	if fn.VpcConfig == nil {
		return foundNone("sg", "fn.VpcConfig")
	}
	var ids []string
	for _, sgID := range fn.VpcConfig.SecurityGroupIds {
		if sgID != "" {
			ids = append(ids, sgID)
		}
	}
	return relatedResultTrunc("sg", ids, false)
}

// checkLambdaVPC returns the VPC this Lambda function runs in.
// Reads FunctionConfiguration.VpcConfig.VpcId from the RawStruct.
// Returns Count: 0 for functions not attached to a VPC.
func checkLambdaVPC(_ context.Context, _ any, res resource.Resource, _ resource.ResourceCache) resource.RelatedCheckResult {
	fn, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	if !ok {
		return NotRead("vpc")
	}
	if fn.VpcConfig == nil || fn.VpcConfig.VpcId == nil || *fn.VpcConfig.VpcId == "" {
		return foundNone("vpc", "fn.VpcConfig.VpcId")
	}
	return relatedResultTrunc("vpc", []string{*fn.VpcConfig.VpcId}, false)
}

// checkLambdaKMS extracts the KMS key ARN from the Lambda FunctionConfiguration
// KMSKeyArn field (used for environment variable encryption). The ARN last
// segment after "/" is used as the key ID.
func checkLambdaKMS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	fn, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	if !ok || fn.KMSKeyArn == nil || *fn.KMSKeyArn == "" {
		if res.RawStruct == nil {
			return NotRead("kms")
		}
		return foundNone("kms", "fn.KMSKeyArn")
	}
	keyID := kmsRefFromField(*fn.KMSKeyArn, res.Type)
	return kmsRelated(ctx, clients, cache, []string{keyID})
}

// checkLambdaSQS counts the queues that trigger this function
// (lambda:ListEventSourceMappings: FunctionConfiguration embeds no mappings)
// and its dead-letter queue.
func checkLambdaSQS(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	functionName := res.ID
	if functionName == "" {
		functionName = res.Name
	}
	if functionName == "" {
		return keyMissing("sqs", "functionName")
	}
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Lambda == nil {
		return NotRead("sqs")
	}
	rc := refContext(clients, cache, "sqs")
	return relatedAnswer("sqs", joinReads(
		readOf(lambdaEventSourceRefs(ctx, c.Lambda, functionName, "sqs", "sqs", rc)),
		readOf(listedRelated(ctx, clients, cache, "sqs", lambdaDLQ(res, "sqs"), false)),
	))
}

// lambdaDLQ is the function's dead-letter queue or topic when it is an ARN of
// service: DeadLetterConfig.TargetArn names "an Amazon SQS queue or Amazon SNS
// topic" (https://docs.aws.amazon.com/lambda/latest/api/API_DeadLetterConfig.html).
func lambdaDLQ(res resource.Resource, service string) []string {
	arn := lambdaDeadLetterTarget(res)
	if _, ok := ARNForService(arn, service); !ok {
		return nil
	}
	return []string{arn}
}

// lambdaDLQUsers reads the functions whose dead-letter target is arn, from
// the lambda list's dlq_target_arn.
func lambdaDLQUsers(ctx context.Context, clients any, cache resource.ResourceCache, arn string) relatedRead {
	fns, truncated, err := FetchRelatedTarget(ctx, clients, cache, "lambda")
	if fns == nil {
		return unreadBy(err)
	}
	read := relatedRead{partial: truncated, failure: err}
	for _, fn := range fns {
		if lambdaDeadLetterTarget(fn) == arn {
			read.ids = append(read.ids, fn.ID)
		}
	}
	return read
}

// lambdaEventSourceRefs is the result of an event-source pivot of a function:
// the sources of every mapping whose ARN is service's, read through target's
// resolver.
func lambdaEventSourceRefs(ctx context.Context, api LambdaListEventSourceMappingsAPI, functionName, target, service string, rc domain.RefContext) resource.RelatedCheckResult {
	mappings, complete, err := listEventSourceMappings(ctx, api, lambda.ListEventSourceMappingsInput{FunctionName: &functionName})
	ids, dropped := resolveRefs(target, eventSourceARNs(mappings, service), rc)
	return alsoRead(relatedResultTrunc(target, ids, dropped), pagedRead(complete, err))
}

// listEventSourceMappings walks ListEventSourceMappings for the function or
// event source in filter. complete is false when the walk stopped at the page
// cap.
func listEventSourceMappings(ctx context.Context, api LambdaListEventSourceMappingsAPI, filter lambda.ListEventSourceMappingsInput) ([]lambdatypes.EventSourceMappingConfiguration, bool, error) {
	return PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]lambdatypes.EventSourceMappingConfiguration, *string, error) {
		in := filter
		in.Marker = marker
		out, err := api.ListEventSourceMappings(ctx, &in)
		if err != nil {
			return nil, nil, err
		}
		return out.EventSourceMappings, out.NextMarker, nil
	})
}

// checkLambdaCFN finds the CloudFormation stack that owns this Lambda by reading
// the function's tags. FunctionConfiguration carries no tags, so this calls
// lambda:ListTags on the function ARN and then matches
// the aws:cloudformation:stack-name tag against the cfn cache.
// Returns an unknown result when neither clients nor a usable ARN are available.
func checkLambdaCFN(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	fn, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	if !ok {
		return NotRead("cfn")
	}
	if fn.FunctionArn == nil || *fn.FunctionArn == "" {
		return foundNone("cfn", "fn.FunctionArn")
	}
	c, sok := clients.(*ServiceClients)
	if !sok || c == nil || c.Lambda == nil {
		return NotRead("cfn")
	}
	tagsOut, err := c.Lambda.ListTags(ctx, &lambda.ListTagsInput{Resource: fn.FunctionArn})
	if err != nil {
		return ReadFailed("cfn", err)
	}
	stackName := tagsOut.Tags["aws:cloudformation:stack-name"]
	if stackName == "" {
		return foundNone("cfn", "stackName")
	}
	cfnList, truncated, err := relatedResourcesFor(ctx, clients, cache, "cfn")
	if err != nil {
		return ReadFailed("cfn", err)
	}
	if cfnList == nil {
		return NotRead("cfn")
	}
	var ids []string
	for _, cfnRes := range cfnList {
		if cfnRes.ID == stackName || cfnRes.Name == stackName || cfnRes.Fields["stack_name"] == stackName {
			ids = append(ids, cfnRes.ID)
		}
	}
	return relatedResultTrunc("cfn", ids, truncated)
}

// lambdaRunsImage reports whether the function is packaged as a container
// image, the packaging that runs an image out of a repository.
func lambdaRunsImage(res resource.Resource) bool {
	if pkg := res.Fields["package_type"]; pkg != "" {
		return pkg == "Image"
	}
	raw, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct)
	return ok && raw.PackageType == lambdatypes.PackageTypeImage
}

// lambdaImageURI reads the image URI a container-packaged function runs.
// Only GetFunction's Code.ImageUri carries it — never
// ListFunctions/FunctionConfiguration — so it is one call per function.
func lambdaImageURI(ctx context.Context, clients any, fnName string) (string, error) {
	c, ok := clients.(*ServiceClients)
	if !ok || c == nil || c.Lambda == nil || fnName == "" {
		return "", errClientMissing
	}
	out, err := c.Lambda.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: &fnName})
	if err != nil {
		return "", err
	}
	if out == nil || out.Code == nil {
		return "", nil
	}
	return aws.ToString(out.Code.ImageUri), nil
}

// checkLambdaECR reports the repository this container-packaged function
// runs an image of (in budget: one call per open Image-package function,
// per docs/resources/lambda.md).
func checkLambdaECR(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	if !lambdaRunsImage(res) {
		return foundNone("ecr", "the function's package type")
	}
	fnName := cmp.Or(res.ID, res.Name)
	image, err := lambdaImageURI(ctx, clients, fnName)
	if err != nil {
		return ReadFailed("ecr", err)
	}
	if image == "" {
		return NotRead("ecr")
	}
	return ecrWorkloadRepos(ctx, clients, cache, []string{image})
}

// checkLambdaEBRule finds EventBridge rules that target this Lambda
// There is no field on FunctionConfiguration that
// enumerates incoming rules, and scanning the eb-rule cache alone is
// insufficient because Rule structs do not include targets — each would require
// a separate events:ListTargetsByRule call. We iterate the cached rules and
// look for Lambda ARN targets when live clients are available.
func checkLambdaEBRule(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
	if _, ok := assertStruct[lambdatypes.FunctionConfiguration](res.RawStruct); !ok {
		return NotRead("eb-rule")
	}
	if res.ID == "" {
		return keyMissing("eb-rule", "res.ID")
	}
	rc := refContext(clients, cache, "lambda")
	c, sok := clients.(*ServiceClients)
	if !sok || c == nil || c.EventBridge == nil {
		// Without live EventBridge access there is no cached field on the rule
		// struct that links to Lambda targets — targets come from a separate API.
		return NotRead("eb-rule")
	}
	ruleList, truncated, err := relatedResourcesFor(ctx, clients, cache, "eb-rule")
	if err != nil {
		return ReadFailed("eb-rule", err)
	}
	if ruleList == nil {
		return NotRead("eb-rule")
	}
	var ids []string
	var reads rowReads
	ruleList, capped := fanOut(ruleList)
	truncated = truncated || capped
	fetch := resource.GetPaginatedChildFetcher("eb_rule_targets")
	for _, got := range readEach(ctx, ruleList, func(ctx context.Context, ruleRes resource.Resource) (pagedItems[resource.Resource], error) {
		parentCtx := resource.ParentContext{
			"rule_name": ruleRes.Fields["name"],
			"event_bus": ruleRes.Fields["event_bus"],
		}
		return paged(PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]resource.Resource, *string, error) {
			page, err := fetch(ctx, c, parentCtx, aws.ToString(token))
			if err != nil {
				return nil, nil, err
			}
			if page.Pagination == nil || page.Pagination.NextToken == "" {
				return page.Resources, nil, nil
			}
			return page.Resources, &page.Pagination.NextToken, nil
		}))
	}) {
		if slices.ContainsFunc(got.answer.items, func(tgt resource.Resource) bool {
			arn := tgt.Fields["target_arn"]
			return arn != "" && lambdaRefNamesFunction(arn, res.ID, rc)
		}) {
			ids = append(ids, got.item.ID)
		}
		if got.err != nil {
			reads.fail(got.item.ID, got.err)
			continue
		}
		reads.read++
		truncated = truncated || !got.answer.complete
	}
	return reads.answer("eb-rule", "lambda-related: ListTargetsByRule", ids, truncated)
}
