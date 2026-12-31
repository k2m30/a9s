// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"

	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"

	"github.com/k2m30/a9s/v3/core/resource"
)

// ServiceEnriched is a service with what its task definition runs.
type ServiceEnriched struct {
	ecstypes.Service
	ContainerDefinitions []ecstypes.ContainerDefinition `json:"ContainerDefinitions,omitempty" yaml:"ContainerDefinitions,omitempty"`
	TaskRoleArn          *string                        `json:"TaskRoleArn,omitempty" yaml:"TaskRoleArn,omitempty"`
	ExecutionRoleArn     *string                        `json:"ExecutionRoleArn,omitempty" yaml:"ExecutionRoleArn,omitempty"`
	Cpu                  *string                        `json:"Cpu,omitempty" yaml:"Cpu,omitempty"`
	Memory               *string                        `json:"Memory,omitempty" yaml:"Memory,omitempty"`
	Volumes              []ecstypes.Volume              `json:"Volumes,omitempty" yaml:"Volumes,omitempty"`
}

func enrichEcsSvc(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[ServiceEnriched]{
		id: func(s ServiceEnriched, _ resource.Resource) (string, error) {
			return firstID("service has no task definition", s.TaskDefinition)
		},
		reads: []detailRead[ServiceEnriched]{taskDefinitionRead(
			[]string{"ContainerDefinitions", "TaskRoleArn", "ExecutionRoleArn", "Cpu", "Memory", "Volumes"},
			func(s *ServiceEnriched, td *ecstypes.TaskDefinition) {
				s.ContainerDefinitions, s.Volumes = td.ContainerDefinitions, td.Volumes
				s.TaskRoleArn, s.ExecutionRoleArn = td.TaskRoleArn, td.ExecutionRoleArn
				s.Cpu, s.Memory = td.Cpu, td.Memory
			},
		)},
	})
}

// TaskEnriched is a task with what its task definition runs. Its own Cpu and
// Memory already say what it was given.
type TaskEnriched struct {
	ecstypes.Task
	ContainerDefinitions []ecstypes.ContainerDefinition `json:"ContainerDefinitions,omitempty" yaml:"ContainerDefinitions,omitempty"`
	TaskRoleArn          *string                        `json:"TaskRoleArn,omitempty" yaml:"TaskRoleArn,omitempty"`
	ExecutionRoleArn     *string                        `json:"ExecutionRoleArn,omitempty" yaml:"ExecutionRoleArn,omitempty"`
	Volumes              []ecstypes.Volume              `json:"Volumes,omitempty" yaml:"Volumes,omitempty"`
}

func enrichEcsTask(ctx context.Context, clients any, res resource.Resource) (resource.Resource, error) {
	return enrichDetail(ctx, clients, res, detailEnrichSpec[TaskEnriched]{
		id: func(t TaskEnriched, _ resource.Resource) (string, error) {
			return firstID("task has no task definition", t.TaskDefinitionArn)
		},
		reads: []detailRead[TaskEnriched]{taskDefinitionRead(
			[]string{"ContainerDefinitions", "TaskRoleArn", "ExecutionRoleArn", "Volumes"},
			func(t *TaskEnriched, td *ecstypes.TaskDefinition) {
				t.ContainerDefinitions, t.Volumes = td.ContainerDefinitions, td.Volumes
				t.TaskRoleArn, t.ExecutionRoleArn = td.TaskRoleArn, td.ExecutionRoleArn
			},
		)},
	})
}

// taskDefinitionRead is the read of the task definition the ID names. A
// revision's answer is the session's; a refusal is asked again by the next open
// or refresh.
func taskDefinitionRead[E any](members []string, fill func(*E, *ecstypes.TaskDefinition)) detailRead[E] {
	return detailRead[E]{
		op: "DescribeTaskDefinition", members: members,
		read: func(ctx context.Context, c *ServiceClients, arn string, item *E) error {
			forgetRefusedSetting[*ecstypes.TaskDefinition](c, ecsTaskDefinitionKey(arn))
			td, err := ecsTaskDefinitionOf(ctx, c, arn)
			if err == nil {
				fill(item, td)
			}
			return err
		},
	}
}
