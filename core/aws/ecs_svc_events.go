// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchEcsSvcEvents calls the ECS DescribeServices API and extracts the
// Events list from the service. At most 100 events are returned (the API
// default maximum), so no pagination is needed. Uses FetchResult for consistency.
func FetchEcsSvcEvents(
	ctx context.Context,
	api ECSDescribeServicesAPI,
	cluster, serviceName string,
	continuationToken string,
) (resource.FetchResult, error) {
	output, err := api.DescribeServices(ctx, &ecs.DescribeServicesInput{
		Cluster:  aws.String(cluster),
		Services: []string{serviceName},
	})
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("describing ECS service events for %s: %w", serviceName, err)
	}

	if len(output.Services) == 0 {
		return resource.FetchResult{
			Pagination: &resource.PaginationMeta{IsTruncated: false},
		}, nil
	}

	svc := output.Services[0]
	serviceArn := ""
	if svc.ServiceArn != nil {
		serviceArn = *svc.ServiceArn
	}
	var resources []resource.Resource

	for _, event := range svc.Events {
		id := ""
		if event.Id != nil {
			id = *event.Id
		}

		timestamp := ""
		name := ""
		if event.CreatedAt != nil {
			timestamp = event.CreatedAt.UTC().Format(time.RFC3339)
			name = domain.FormatTime(*event.CreatedAt)
		}

		message := ""
		if event.Message != nil {
			message = strings.ReplaceAll(*event.Message, "\n", " ")
		}

		r := resource.Resource{
			ID:   id,
			Name: name,
			Fields: map[string]string{
				"timestamp":   timestamp,
				"message":     message,
				"service_arn": serviceArn,
			},
			RawStruct: event,
		}

		resources = append(resources, r)
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: false,
			TotalHint:   len(resources),
			PageSize:    len(resources),
		},
	}, nil
}
