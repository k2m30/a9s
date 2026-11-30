// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ecs_task_codes.go — canonical FindingCode constants for the ecs-task resource type.
// The fetcher writes Findings using these codes; the
// ecs-task Color func reads them (any Finding, wave1 or wave2) to color rows.
package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/domain"
)

const (
	// CodeECSTaskStateProvisioning — task is in the "PROVISIONING" lifecycle state.
	CodeECSTaskStateProvisioning domain.FindingCode = "ecs-task.state.provisioning"

	// CodeECSTaskStatePending — task is in the "PENDING" lifecycle state.
	CodeECSTaskStatePending domain.FindingCode = "ecs-task.state.pending"

	// CodeECSTaskStateActivating — task is in the "ACTIVATING" lifecycle state.
	CodeECSTaskStateActivating domain.FindingCode = "ecs-task.state.activating"

	// CodeECSTaskStateDeactivating — task is in the "DEACTIVATING" lifecycle state.
	CodeECSTaskStateDeactivating domain.FindingCode = "ecs-task.state.deactivating"

	// CodeECSTaskStateStopping — task is in the "STOPPING" lifecycle state.
	CodeECSTaskStateStopping domain.FindingCode = "ecs-task.state.stopping"

	// CodeECSTaskStateDeprovisioning — task is in the "DEPROVISIONING" lifecycle state.
	CodeECSTaskStateDeprovisioning domain.FindingCode = "ecs-task.state.deprovisioning"

	// CodeECSTaskStateStopped — task is in the "STOPPED" lifecycle state with a
	// a routine or empty stop code (a normal, non-error stop).
	CodeECSTaskStateStopped domain.FindingCode = "ecs-task.state.stopped"

	// CodeECSTaskStopCodeFailed — task is STOPPED with a stop code that names
	// a failure rather than the platform doing its job: it failed to start,
	// or its essential container exited.
	CodeECSTaskStopCodeFailed domain.FindingCode = "ecs-task.stop-code.failed"

	// CodeECSTaskHealthUnhealthy — task's container health check reports
	// UNHEALTHY while the task itself is still RUNNING.
	CodeECSTaskHealthUnhealthy domain.FindingCode = "ecs-task.health.unhealthy"

	CodeECSTaskStateDeleted      domain.FindingCode = "ecs-task.state.deleted"
	CodeECSTaskStateUnrecognised domain.FindingCode = "ecs-task.state.unrecognised"
)

// ecsTaskStatuses is the task lastStatus domain of the Amazon ECS Developer
// Guide, "Amazon ECS task lifecycle"; the SDK types it as a plain string.
// https://docs.aws.amazon.com/AmazonECS/latest/developerguide/task-lifecycle-explanation.html
var ecsTaskStatuses = []string{ //nolint:gochecknoglobals // static AWS status domain
	"PROVISIONING", "PENDING", "ACTIVATING", "RUNNING", "DEACTIVATING",
	"STOPPING", "DEPROVISIONING", "STOPPED", "DELETED",
}

// ecsTaskFindings is a task's state finding beside its container health and
// any posture the caller adds; shortName is the catalog entry the row is
// listed under, ecs-task or ecs_tasks.
func ecsTaskFindings(shortName, status, healthStatus string, posture ...domain.Finding) []domain.Finding {
	if strings.EqualFold(healthStatus, string(ecstypes.HealthStatusUnhealthy)) {
		posture = append([]domain.Finding{wave1Finding(CodeECSTaskHealthUnhealthy)}, posture...)
	}
	return withState(shortName, status, posture)
}

// ecsTaskDefinitionLookup reads a task definition revision by ARN; nil when
// the caller has no ECS client.
type ecsTaskDefinitionLookup func(ctx context.Context, arn string) (*ecstypes.TaskDefinition, error)

// ecsTaskVerdict is a stopped task's one termination verdict, with the rows
// that show it. ECS sends SIGTERM, then SIGKILL after stopTimeout, on every
// stop it initiates, so a routine stop code is no failure whatever the exit
// codes. A task that failed to start failed, and so did one stopped for any
// other reason that is not routine. AWS stops a task once an essential
// container exits, for any reason, so EssentialContainerExited is a failure
// only when an essential container exited non-zero or shows no exit code: a
// one-shot task whose essential containers all exit 0 completed. A container
// the definition does not mark non-essential is essential, the ECS default,
// and every task definition has at least one essential container. The
// definition is read only for EssentialContainerExited; when it cannot be
// read the verdict is still decided when every container exited 0, or every
// one did not, and is otherwise the read's error.
func ecsTaskVerdict(ctx context.Context, task ecstypes.Task, defOf ecsTaskDefinitionLookup) (bool, []domain.DetailRow, error) {
	if task.StopCode == "" || ecsStopCodeIsRoutine(string(task.StopCode)) {
		return false, nil, nil
	}
	rows := []domain.DetailRow{{Label: "Stop Code", Value: string(task.StopCode), Tier: "!"}}
	if task.StopCode != ecstypes.TaskStopCodeEssentialContainerExited {
		return true, rows, nil
	}
	var def *ecstypes.TaskDefinition
	if arn := aws.ToString(task.TaskDefinitionArn); arn != "" && defOf != nil {
		var err error
		if def, err = defOf(ctx, arn); err != nil {
			switch _, failed := ecsTaskEssentialExits(task, nil); len(failed) {
			case len(task.Containers):
			case 0:
				return false, nil, nil
			default:
				return false, nil, err
			}
		}
	}
	essential, failed := ecsTaskEssentialExits(task, def)
	if essential > 0 && len(failed) == 0 {
		return false, nil, nil
	}
	for _, c := range failed {
		if c.ExitCode != nil {
			rows = append(rows, domain.DetailRow{Label: "Container", Value: fmt.Sprintf("%s exited with code %d", aws.ToString(c.Name), *c.ExitCode), Tier: "!"})
		}
	}
	return true, rows, nil
}

// ecsTaskEssentialExits counts a stopped task's essential containers and
// returns those that did not exit 0.
func ecsTaskEssentialExits(task ecstypes.Task, def *ecstypes.TaskDefinition) (essential int, failed []ecstypes.Container) {
	nonEssential := map[string]bool{}
	if def != nil {
		for _, c := range def.ContainerDefinitions {
			if c.Essential != nil && !*c.Essential {
				nonEssential[aws.ToString(c.Name)] = true
			}
		}
	}
	for _, c := range task.Containers {
		if nonEssential[aws.ToString(c.Name)] {
			continue
		}
		essential++
		if c.ExitCode == nil || *c.ExitCode != 0 {
			failed = append(failed, c)
		}
	}
	return essential, failed
}

// ecsStopCodeIsRoutine reports whether a StopCode names the platform doing its
// job rather than the task failing. The scheduler stops tasks on every
// deployment and scale-in, Spot reclaims capacity it warned about, and a
// termination notice is the instance going away — none of them says anything
// about the workload, and colouring them broken puts a red row on a normal
// deployment.
func ecsStopCodeIsRoutine(stopCode string) bool {
	switch stopCode {
	case string(ecstypes.TaskStopCodeUserInitiated),
		string(ecstypes.TaskStopCodeServiceSchedulerInitiated),
		string(ecstypes.TaskStopCodeSpotInterruption),
		string(ecstypes.TaskStopCodeTerminationNotice):
		return true
	}
	return false
}

// ecsTaskHealthWords renders a container health status as the word an operator
// says. HEALTHY is the SDK's spelling of the enum; a task AWS reports no
// health for at all stays empty, which is not the same as reporting unknown.
//
// Both task fetchers route through here, so the column and the finding can
// never disagree about what the string is.
func ecsTaskHealthWords(status ecstypes.HealthStatus) string {
	return strings.ToLower(string(status))
}
