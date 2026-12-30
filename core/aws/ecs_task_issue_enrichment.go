// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ecs_task_issue_enrichment.go — Wave 2 issue enrichment for the ecs-task resource type.
package aws

import (
	"cmp"
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ecs-task canonical FindingCodes.
const (
	ecsTaskCodeTaskFailed    domain.FindingCode = "ecs-task.task-failed"
	ecsTaskCodePrivileged    domain.FindingCode = "ecs-task.privileged"
	ecsTaskCodeHostNamespace domain.FindingCode = "ecs-task.host-namespace"
	ecsTaskCodeWritableRoot  domain.FindingCode = "ecs-task.writable-root"
	ecsTaskCodeNoLogging     domain.FindingCode = "ecs-task.no-logging"
	//nolint:gosec // G101 false positive: a finding code, not a credential
	ecsTaskCodeEnvSecret domain.FindingCode = "ecs-task.env-secret"
)

// EnrichECSTasks runs ecsTaskSignals: DescribeTasks per task, to surface
// failures that Wave 1 status coloring cannot detect, and then
// DescribeTaskDefinition per distinct definition those answers name, for the
// posture of the containers. DescribeTasks raises task-failed from the
// task's termination verdict (ecsTaskVerdict).
func EnrichECSTasks(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ecsTaskSignals...)
}

var ecsTaskDefinitionCodes = []domain.FindingCode{ //nolint:gochecknoglobals // static declaration
	ecsTaskCodePrivileged, ecsTaskCodeHostNamespace, ecsTaskCodeWritableRoot, ecsTaskCodeNoLogging, ecsTaskCodeEnvSecret,
}

// ecsTaskDescribe is the pass's DescribeTasks answer for one task, kept under
// ecsTaskDescribedKey for the definition signal: the task's live status and
// its definition ARN, or the error the call failed with.
type ecsTaskDescribe struct {
	answer ecsAnswer[ecstypes.Task]
	err    error
}

// ecsTaskLive is the pass's DescribeTasks answer for one task and its
// termination verdict (ecsTaskVerdict).
type ecsTaskLive struct {
	ecsAnswer[ecstypes.Task]
	failed bool
	rows   []domain.DetailRow
	err    error
}

var ecsTaskSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// task-failed is the task's one termination verdict (ecsTaskVerdict), on
	// the task as this describe shows it.
	&Signal[ecsTaskLive]{
		Name:  "DescribeTasks",
		Codes: []domain.FindingCode{ecsTaskCodeTaskFailed},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return ecsTaskDescribable(r)
		},
		// DescribeTasks names up to 100 tasks of one cluster per call.
		Key:   func(r resource.Resource) string { return r.Fields["cluster"] },
		Batch: 100,
		Account: func(ctx context.Context, p SignalPass) (map[string]ecsTaskLive, error) {
			answers, err := ecsDescribeTasks(ctx, p)
			live := make(map[string]ecsTaskLive, len(answers))
			for _, r := range p.Rows {
				_, _ = passOnce(ctx, p, ecsTaskDescribedKey(r.ID), func(context.Context) (ecsTaskDescribe, error) { return ecsTaskDescribe{answers[r.ID], err}, nil })
				a, ok := answers[r.ID]
				if !ok {
					continue
				}
				l := ecsTaskLive{ecsAnswer: a}
				if a.item != nil {
					l.failed, l.rows, l.err = ecsTaskVerdict(ctx, *a.item, func(ctx context.Context, arn string) (*ecstypes.TaskDefinition, error) {
						return ecsTaskPassDefinition(ctx, p, arn)
					})
				}
				live[r.ID] = l
			}
			return live, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ecsTaskLive) error {
			if !a.read {
				return nil
			}
			// A task the answer left out was gone by the describe (Failures
			// "MISSING"): not inspected, and nothing failed.
			if a.item == nil {
				return notInspected("DescribeTasks")
			}
			if a.failed {
				setWave2Finding(out, r.ID, ecsTaskCodeTaskFailed, a.rows)
			}
			return a.err
		},
	},
	// The posture is the definition the describe names, gated on the status
	// the describe reports: a task listed running may have started stopping
	// since, and its definition is no open item then. Definitions are shared
	// by design — a service's tasks all run the same revision — so each is
	// described once per pass.
	&Signal[*ecstypes.TaskDefinition]{
		Name:    "DescribeTaskDefinition",
		Codes:   ecsTaskDefinitionCodes,
		Applies: func(_ SignalPass, r resource.Resource) bool { return ecsTaskDescribable(r) },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*ecstypes.TaskDefinition, error) {
			if p.Clients.ECS == nil {
				return nil, nil
			}
			// A task no describe call was made for was left at the deadline.
			got, _ := passOnce(ctx, p, ecsTaskDescribedKey(r.ID), func(context.Context) (ecsTaskDescribe, error) {
				return ecsTaskDescribe{err: notInspected(CheckDeadline)}, nil
			})
			switch task := got.answer.item; {
			case got.err != nil:
				cause, _, _ := skipCause(r.ID, got.err)
				return nil, notInspected(cmp.Or(cause, "DescribeTasks"))
			case !got.answer.read:
				return nil, nil
			case task == nil:
				return nil, notInspected("DescribeTasks")
			case aws.ToString(task.TaskDefinitionArn) == "" || !appliesAny("ecs-task", aws.ToString(task.LastStatus), ecsTaskDefinitionCodes...):
				return nil, nil
			}
			return ecsTaskPassDefinition(ctx, p, aws.ToString(got.answer.item.TaskDefinitionArn))
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, td *ecstypes.TaskDefinition) error {
			if td != nil {
				applyTaskDefinitionFindings(out, r.ID, *td)
			}
			return nil
		},
	},
}

// ecsTaskPassDefinition is the pass's one read of a revision, shared by the
// verdict and the posture, so a failed read is reported once.
func ecsTaskPassDefinition(ctx context.Context, p SignalPass, arn string) (*ecstypes.TaskDefinition, error) {
	return passOnce(ctx, p, "ecs-task/definition/"+arn, func(ctx context.Context) (*ecstypes.TaskDefinition, error) {
		return ecsTaskDefinitionOf(ctx, p.Clients, arn)
	})
}

func ecsTaskDescribedKey(id string) string { return "ecs-task/described/" + id }

func ecsTaskDescribable(r resource.Resource) bool {
	return r.Fields["cluster"] != "" && r.Fields["task_id"] != "" && describedRow(r)
}

// ecsDescribeTasks is one DescribeTasks call for the tasks of p.Rows, which
// share a cluster.
func ecsDescribeTasks(ctx context.Context, p SignalPass) (map[string]ecsAnswer[ecstypes.Task], error) {
	if p.Clients.ECS == nil {
		return nil, nil
	}
	ids := make([]string, len(p.Rows))
	for i, r := range p.Rows {
		ids[i] = r.Fields["task_id"]
	}
	out, err := p.Clients.ECS.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: aws.String(p.Rows[0].Fields["cluster"]),
		Tasks:   ids,
	})
	if err != nil {
		return nil, err
	}
	described := make(map[string]*ecstypes.Task, len(out.Tasks))
	for i := range out.Tasks {
		if id, _ := ecsTaskRefToID(aws.ToString(out.Tasks[i].TaskArn), domain.RefContext{}); id != "" {
			described[id] = &out.Tasks[i]
		}
	}
	answers := make(map[string]ecsAnswer[ecstypes.Task], len(p.Rows))
	for _, r := range p.Rows {
		answers[r.ID] = ecsAnswer[ecstypes.Task]{item: described[r.Fields["task_id"]], read: true}
	}
	return answers, nil
}

// applyTaskDefinitionFindings evaluates every task-definition posture rule
// independently: one definition can trip all five, and each keeps its own
// code, phrase and supporting rows.
func applyTaskDefinitionFindings(result *IssueEnricherResult, taskID string, td ecstypes.TaskDefinition) {
	var privileged, writableRoot, noLogging []domain.DetailRow
	var secretRows []domain.DetailRow
	// ReadonlyRootFilesystem is not supported for Windows containers, so a
	// Windows definition has no setting to change.
	windows := td.RuntimePlatform != nil && strings.HasPrefix(string(td.RuntimePlatform.OperatingSystemFamily), "WINDOWS_")
	for _, c := range td.ContainerDefinitions {
		name := aws.ToString(c.Name)
		if c.Privileged != nil && *c.Privileged {
			privileged = append(privileged, domain.DetailRow{Label: "Container", Value: name, Tier: "!"})
		}
		if !windows && (c.ReadonlyRootFilesystem == nil || !*c.ReadonlyRootFilesystem) {
			writableRoot = append(writableRoot, domain.DetailRow{Label: "Container", Value: name, Tier: "~"})
		}
		if c.LogConfiguration == nil {
			noLogging = append(noLogging, domain.DetailRow{Label: "Container", Value: name, Tier: "~"})
		}
		env := make(map[string]string, len(c.Environment))
		for _, kv := range c.Environment {
			if kv.Name != nil {
				env[*kv.Name] = aws.ToString(kv.Value)
			}
		}
		if rows := secretScanRows(env); len(rows) > 0 {
			secretRows = append(secretRows, domain.DetailRow{Label: "Container", Value: name, Tier: "!"})
			secretRows = append(secretRows, rows...)
		}
	}

	if len(privileged) > 0 {
		setWave2Finding(result, taskID, ecsTaskCodePrivileged, privileged)

	}
	var nsRows []domain.DetailRow
	if td.NetworkMode == ecstypes.NetworkModeHost {
		nsRows = append(nsRows, domain.DetailRow{Label: "Network mode", Value: "host", Tier: "~"})
	}
	if td.PidMode == ecstypes.PidModeHost {
		nsRows = append(nsRows, domain.DetailRow{Label: "Process namespace", Value: "host", Tier: "~"})
	}
	if len(nsRows) > 0 {
		setWave2Finding(result, taskID, ecsTaskCodeHostNamespace, nsRows)

	}
	if len(writableRoot) > 0 {
		setWave2Finding(result, taskID, ecsTaskCodeWritableRoot, writableRoot)

	}
	if len(noLogging) > 0 {
		setWave2Finding(result, taskID, ecsTaskCodeNoLogging, noLogging)

	}
	if len(secretRows) > 0 {
		setWave2Finding(result, taskID, ecsTaskCodeEnvSecret, secretRows)

	}
}
