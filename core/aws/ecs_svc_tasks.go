// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ecsSvcTasksCursor encodes the two independent ListTasks continuation
// cursors (RUNNING and STOPPED) into a single opaque token, since one
// invocation of FetchEcsSvcTasks combines one page of each status. Done
// marks a status as fully drained so a later page neither re-fetches nor
// re-appends its already-seen first page.
type ecsSvcTasksCursor struct {
	RunningNext string `json:"rn,omitempty"`
	RunningDone bool   `json:"rd,omitempty"`
	StoppedNext string `json:"sn,omitempty"`
	StoppedDone bool   `json:"sd,omitempty"`
}

// decodeEcsSvcTasksCursor decodes a compound continuation token previously
// produced by ecsSvcTasksCursor.encode(). An empty token legitimately means
// "first page" and returns the zero cursor. Any other input — one with
// unknown fields, or one that decodes without error to the exact zero value
// (a bare "null" or "{}", both of which json.Unmarshal accepts silently but
// which encode() itself never produces: a token is only ever encoded when
// there is real state — a non-empty Next or a Done flag — to resume from) —
// has no legitimate origin other than this same encoder, so it is always a
// bug elsewhere (a foreign cursor, a caller wiring mistake, a token that
// outlived a field-tag change) — never external input worth tolerating
// silently. Restarting from page 1 in that case would duplicate or drop
// tasks with no signal, so it is reported as an error instead.
func decodeEcsSvcTasksCursor(token string) (ecsSvcTasksCursor, error) {
	var cur ecsSvcTasksCursor
	if token == "" {
		return cur, nil
	}
	dec := json.NewDecoder(strings.NewReader(token))
	dec.DisallowUnknownFields()
	var trailing json.RawMessage
	if err := dec.Decode(&cur); err != nil || cur == (ecsSvcTasksCursor{}) || dec.Decode(&trailing) != io.EOF {
		return ecsSvcTasksCursor{}, fmt.Errorf("decoding ecs svc tasks continuation token: invalid or foreign cursor %q", token)
	}
	return cur, nil
}

func (c ecsSvcTasksCursor) encode() string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return string(b)
}

// fetchEcsTaskArnsPage fetches a single ListTasks page for one DesiredStatus,
// resuming from nextToken when non-empty. done is true when AWS reported no
// further NextToken for this status — a non-nil but empty NextToken is
// exhaustion, not "one more page", the same nil-or-empty contract every
// AWS-generated paginator in this SDK enforces; ListTasks has no generated
// paginator of its own to inherit it from. Without this, a status that
// returns a non-nil empty NextToken would never latch done, and the compound
// cursor's Done flag for that status would never become true.
func fetchEcsTaskArnsPage(ctx context.Context, listAPI ECSListTasksAPI, cluster, serviceName string, status ecstypes.DesiredStatus, nextToken string) (arns []string, newNextToken string, done bool, err error) {
	input := &ecs.ListTasksInput{
		Cluster:       aws.String(cluster),
		ServiceName:   aws.String(serviceName),
		DesiredStatus: status,
	}
	if nextToken != "" {
		input.NextToken = aws.String(nextToken)
	}

	output, err := listAPI.ListTasks(ctx, input)
	if err != nil {
		return nil, "", false, err
	}
	if output.NextToken != nil && *output.NextToken != "" {
		return output.TaskArns, *output.NextToken, false, nil
	}
	return output.TaskArns, "", true, nil
}

// FetchEcsSvcTasks calls ListTasks for RUNNING and STOPPED statuses (one page
// each), then DescribeTasks for full details. A single ListTasks call is made
// per status per invocation. continuationToken is a compound cursor (see
// ecsSvcTasksCursor) that resumes each status independently; a status already
// marked done is skipped rather than re-fetched. defOf reads the definition
// a stopped task's verdict needs (ecsTaskVerdict).
func FetchEcsSvcTasks(
	ctx context.Context,
	listAPI ECSListTasksAPI,
	describeAPI ECSDescribeTasksAPI,
	defOf ecsTaskDefinitionLookup,
	cluster, serviceName string,
	continuationToken string,
) (resource.FetchResult, error) {
	cur, err := decodeEcsSvcTasksCursor(continuationToken)
	if err != nil {
		return resource.FetchResult{}, err
	}
	next := cur

	var allTaskArns []string
	var listFailures []Failure
	var firstErr error
	listed := 0
	// A status whose tasks could not be listed costs its own tasks, recorded
	// as a failure, and is not asked again on a later page; the other status
	// still lists.
	listStatus := func(status ecstypes.DesiredStatus, token string) (string, bool) {
		listed++
		arns, nextTok, done, err := fetchEcsTaskArnsPage(ctx, listAPI, cluster, serviceName, status, token)
		if err != nil {
			if !IsNotFoundErr(err) {
				listFailures = append(listFailures, FailedCall(string(status), err))
				firstErr = cmp.Or(firstErr, err)
			}
			return "", true
		}
		allTaskArns = append(allTaskArns, arns...)
		return nextTok, done
	}
	if !cur.RunningDone {
		next.RunningNext, next.RunningDone = listStatus(ecstypes.DesiredStatusRunning, cur.RunningNext)
	}
	if !cur.StoppedDone {
		next.StoppedNext, next.StoppedDone = listStatus(ecstypes.DesiredStatusStopped, cur.StoppedNext)
	}
	// Every status refused is no list at all: the failure is the page's.
	if listed > 0 && len(listFailures) == listed {
		return resource.FetchResult{}, fmt.Errorf("listing ECS tasks for %s: %w", serviceName, firstErr)
	}

	isTruncated := !next.RunningDone || !next.StoppedDone

	// DescribeTasks API accepts max 100 ARNs per call — batch if needed.
	const descBatchSize = 100
	var resources []resource.Resource
	var failures, verdictFailures []Failure
	type described struct {
		tasks []itemRead[ecstypes.Task, bool] // answered whether the task failed
		gone  map[string]bool
	}
	for _, got := range readEach(ctx, slices.Collect(slices.Chunk(allTaskArns, descBatchSize)), func(ctx context.Context, chunk []string) (described, error) {
		// Tags are returned only when named in Include.
		out, err := describeAPI.DescribeTasks(ctx, &ecs.DescribeTasksInput{
			Cluster: aws.String(cluster),
			Tasks:   chunk,
			Include: []ecstypes.TaskField{ecstypes.TaskFieldTags},
		})
		if err != nil {
			return described{}, err
		}
		return described{gone: ecsGone(out.Failures), tasks: readEach(ctx, out.Tasks, func(ctx context.Context, task ecstypes.Task) (bool, error) {
			failed, _, err := ecsTaskVerdict(ctx, task, defOf)
			return failed, err
		})}, nil
	}) {
		ans := listedAnswer{gone: got.answer.gone}
		for _, task := range got.answer.tasks {
			r := convertEcsTask(task.item, task.answer, task.err)
			if task.err != nil {
				verdictFailures = append(verdictFailures, FailedCall(r.ID, task.err))
			}
			ans.rows = append(ans.rows, r)
		}
		rows, chunkFailures := keepListed("DescribeTasks", got.item, ecsTaskRowID, ans, got.err, func(arn string, err error) resource.Resource {
			taskID := ecsTaskRowID(arn)
			r := degradedRow(taskID, err)
			r.Fields["task_id"], r.Fields["arn"] = taskID, arn
			return r
		})
		resources = append(resources, rows...)
		failures = append(failures, chunkFailures...)
	}

	totalHint := len(resources)
	nextToken := ""
	if isTruncated {
		totalHint = -1
		nextToken = next.encode()
	}

	return resource.FetchResult{
			Resources: resources,
			Pagination: &resource.PaginationMeta{
				IsTruncated: isTruncated,
				NextToken:   nextToken,
				PageSize:    len(resources),
				TotalHint:   totalHint,
			},
		}, JoinAggregates(
			JoinAggregates(
				AggregateFailures("ecs_tasks: ListTasks", listFailures, listed),
				AggregateFailures("ecs_tasks: DescribeTasks", failures, len(allTaskArns)),
			),
			AggregateFailures("ecs_tasks: DescribeTaskDefinition", verdictFailures, len(resources)),
		)
}

// convertEcsTask converts a single ECS Task into a generic Resource. failed is
// the task's verdict (ecsTaskVerdict), and verdictErr the definition read's
// error when it could not be decided without it.
func convertEcsTask(task ecstypes.Task, failed bool, verdictErr error) resource.Resource {
	taskArn := ""
	taskIDShort := ""
	if task.TaskArn != nil {
		taskArn = *task.TaskArn
		taskIDShort, _ = ecsTaskRefToID(taskArn, domain.RefContext{})
	}

	status := ""
	if task.LastStatus != nil {
		status = *task.LastStatus
	}

	health := ecsTaskHealthWords(task.HealthStatus)

	taskDefShort := ""
	if task.TaskDefinitionArn != nil {
		taskDefShort = taskDefRevision(*task.TaskDefinitionArn)
	}

	startedAt := ""
	if task.StartedAt != nil {
		startedAt = domain.TimeValue(*task.StartedAt)
	}

	stoppedReason := ""
	if task.StoppedReason != nil {
		stoppedReason = strings.ReplaceAll(*task.StoppedReason, "\n", " ")
	}

	stopCode := string(task.StopCode)

	// The child kind has no Wave 2 pass, so it states the task's termination
	// verdict (ecsTaskVerdict) as its stop-code finding, or its mark when the
	// verdict is undecided; ecs-task states the same verdict as its Wave 2
	// task-failed.
	var stopped []domain.Finding
	if failed {
		stopped = append(stopped, wave1Finding(CodeECSTaskStopCodeFailed, stopCode))
	}
	findings := ecsTaskFindings("ecs_tasks", status, health, stopped...)

	fields := map[string]string{
		"task_id":        taskIDShort,
		"status":         status,
		"health":         health,
		"task_def_short": taskDefShort,
		"started_at":     startedAt,
		"stopped_reason": stoppedReason,
		"stop_code":      stopCode,
		"arn":            taskArn,
	}
	// An undecided verdict is not inspected for the cause the ecs-task signal
	// marks it with.
	if verdictErr != nil {
		fields[catalog.UninspectedField], _, _ = skipCause(taskIDShort, verdictErr)
	}
	return withWave1(resource.Resource{
		ID:        taskIDShort,
		Name:      taskIDShort,
		Fields:    fields,
		RawStruct: task,
	}, findings...)
}
