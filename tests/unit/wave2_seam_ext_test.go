package unit_test

import (
	"context"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// wave2Sweep is e's sweep over rows, the call a list load makes.
func wave2Sweep(e awsclient.IssueEnricher) awsclient.IssueEnricherFunc {
	return func(ctx context.Context, c *awsclient.ServiceClients, rows []resource.Resource, cache resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
		return e.Run(ctx, c, rows, cache, false, nil)
	}
}

// noopWave2 is a pass that answers every row with nothing.
func noopWave2(context.Context, *awsclient.ServiceClients, []resource.Resource, resource.ResourceCache) (awsclient.IssueEnricherResult, error) {
	return awsclient.IssueEnricherResult{
		Findings:         map[string][]domain.Finding{},
		AttentionDetails: map[string]map[domain.FindingCode]domain.AttentionDetail{},
		TruncatedIDs:     map[string]string{},
		FieldUpdates:     map[string]map[string]string{},
	}, nil
}
