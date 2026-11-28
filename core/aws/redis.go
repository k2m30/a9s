// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// shardIssue names one non-available NodeGroup: the two values the
// redis.warn.shard_issue phrase declares slots for, kept apart so the wording
// that joins them stays the catalog's.
type shardIssue struct{ id, status string }

// computeShardIssues returns one entry per non-available NodeGroup on a
// multi-shard (cluster-mode-enabled) replication group, ordered alphabetically
// by shard id so precedence is stable. Returns nil when the RG has ≤1
// NodeGroup — single-shard RGs use the RG-level phrase instead.
func computeShardIssues(nodeGroups []elasticachetypes.NodeGroup) []shardIssue {
	if len(nodeGroups) <= 1 {
		return nil
	}
	var out []shardIssue
	for _, ng := range nodeGroups {
		ngStatus := strings.ToLower(aws.ToString(ng.Status))
		if ngStatus == "" || ngStatus == "available" {
			continue
		}
		ngID := aws.ToString(ng.NodeGroupId)
		if ngID == "" {
			continue
		}
		out = append(out, shardIssue{id: ngID, status: ngStatus})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// RedisListsEngine reports whether a replication group of engine belongs in
// the redis list: Valkey groups carry the same encryption, authentication and
// backup fields as Redis OSS ones.
func RedisListsEngine(engine string) bool {
	return strings.EqualFold(engine, "redis") || strings.EqualFold(engine, "valkey")
}

// FetchRedisPage fetches a single page of ElastiCache ReplicationGroups and maps
// each to a resource.Resource. RawStruct is set to the full ReplicationGroup struct.
func FetchRedisPage(ctx context.Context, api ElastiCacheDescribeReplicationGroupsAPI, continuationToken string) (resource.FetchResult, error) {
	input := &elasticache.DescribeReplicationGroupsInput{
		MaxRecords: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.Marker = &continuationToken
	}

	output, err := api.DescribeReplicationGroups(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("fetching Redis replication groups: %w", err)
	}

	var resources []resource.Resource

	for _, rg := range output.ReplicationGroups {
		if !RedisListsEngine(aws.ToString(rg.Engine)) {
			continue
		}

		rgID := ""
		if rg.ReplicationGroupId != nil {
			rgID = *rg.ReplicationGroupId
		}

		nodeType := ""
		if rg.CacheNodeType != nil {
			nodeType = *rg.CacheNodeType
		}

		nodes := fmt.Sprintf("%d", len(rg.MemberClusters))

		endpoint := ""
		if rg.ConfigurationEndpoint != nil && rg.ConfigurationEndpoint.Address != nil {
			endpoint = *rg.ConfigurationEndpoint.Address
		}

		arn := ""
		if rg.ARN != nil {
			arn = *rg.ARN
		}

		status := ""
		if rg.Status != nil {
			status = strings.ToLower(*rg.Status)
		}
		multiAZ := rg.MultiAZ == elasticachetypes.MultiAZStatusEnabled
		autoFailover := rg.AutomaticFailover == elasticachetypes.AutomaticFailoverStatusEnabled

		findings, attentionDetails := computeRedisFindings(status, multiAZ, autoFailover, rg)

		r := withWave1(resource.Resource{
			ID:   rgID,
			Name: rgID,
			Fields: map[string]string{
				"cluster_id": rgID,
				"node_type":  nodeType,
				"nodes":      nodes,
				"endpoint":   endpoint,
				"status":     status,
				"status_raw": status,
				"arn":        arn,
			},
			RawStruct:        rg,
			AttentionDetails: attentionDetails,
		}, findings...)

		resources = append(resources, r)
	}

	nextToken := ""
	isTruncated := false
	if output.Marker != nil {
		nextToken = *output.Marker
		isTruncated = true
	}

	totalHint := len(resources)
	if isTruncated {
		totalHint = -1
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   totalHint,
		},
	}, nil
}

// redisReplicationGroupStatuses is the ReplicationGroup Status list of the
// ElastiCache API reference: "The current state of this replication group -
// creating, available, modifying, deleting, create-failed, snapshotting."
var redisReplicationGroupStatuses = []string{ //nolint:gochecknoglobals // static AWS status domain
	"creating", "available", "modifying", "deleting", "create-failed", "snapshotting",
}

// computeRedisFindings derives the ordered findings slice for a ReplicationGroup
// plus the supporting AttentionDetail rows keyed by the finding that owns them.
// A shard not in a normal state is reported beside the group's own state.
func computeRedisFindings(status string, multiAZ bool, autoFailover bool, rg elasticachetypes.ReplicationGroup) ([]domain.Finding, map[domain.FindingCode]domain.AttentionDetail) {
	var warnings []domain.Finding
	for _, si := range computeShardIssues(rg.NodeGroups) {
		warnings = append(warnings, wave1Finding(CodeRedisShardIssue, si.id, si.status))
	}
	if multiAZ && !autoFailover {
		warnings = append(warnings, wave1Finding(CodeRedisMultiAZWithoutAutoFailover))
	}
	sort.Slice(warnings, func(i, j int) bool { return warnings[i].Phrase < warnings[j].Phrase })
	posture, details := redisPostureFindings(rg)
	return withState("redis", status, append(warnings, posture...)), details
}

// redisPostureFindings evaluates the four encryption/authentication/backup
// posture rows against the ReplicationGroup. Every predicate treats a nil
// pointer as "off": ElastiCache omits these fields exactly when the feature
// was never enabled, so unknown and disabled are the same state here.
func redisPostureFindings(rg elasticachetypes.ReplicationGroup) ([]domain.Finding, map[domain.FindingCode]domain.AttentionDetail) {
	var findings []domain.Finding
	details := map[domain.FindingCode]domain.AttentionDetail{}

	add := func(code domain.FindingCode, sev domain.Severity, rows []domain.DetailRow) {
		findings = append(findings, wave1Finding(code))
		details[code] = domain.AttentionDetail{Rows: rows}
	}

	// AtRestEncryptionEnabled is false on some encrypted groups; the SDK
	// points at StorageEncryptionType for the effective state, where "none"
	// is the only value that means off. The bool decides only when
	// ElastiCache reports no type at all.
	atRestOff := !aws.ToBool(rg.AtRestEncryptionEnabled)
	if rg.StorageEncryptionType != "" {
		atRestOff = rg.StorageEncryptionType == elasticachetypes.StorageEncryptionTypeNone
	}
	if atRestOff {
		add(CodeRedisAtRestOff, domain.SevWarn, nil)
	}
	// In preferred mode the group accepts encrypted and cleartext client
	// connections alike, the migration step AWS documents on the way to
	// required; TransitEncryptionEnabled is true in both modes. An empty mode
	// is a group from before modes existed, which encrypts every connection.
	transitOn := aws.ToBool(rg.TransitEncryptionEnabled)
	switch {
	case !transitOn:
		add(CodeRedisTransitOff, domain.SevWarn, nil)
	case rg.TransitEncryptionMode == elasticachetypes.TransitEncryptionModePreferred:
		add(CodeRedisTransitOff, domain.SevWarn,
			[]domain.DetailRow{{Label: "Transit encryption mode", Value: "preferred (accepts cleartext)", Tier: "~"}})
	}
	// AWS only accepts an AUTH token on a group that also encrypts in
	// transit, so a group without in-transit encryption is already reported
	// by the row above — reporting a missing AUTH token there too would name
	// the same misconfiguration twice. A user group is the other way to
	// authenticate and ElastiCache refuses it alongside an AUTH token
	// ("User group can't be associated with auth token enabled"), so an RBAC
	// group has authentication precisely because the token is absent.
	if transitOn && !aws.ToBool(rg.AuthTokenEnabled) && len(rg.UserGroupIds) == 0 {
		add(CodeRedisNoAuth, domain.SevBroken,
			[]domain.DetailRow{{Label: "Authentication token", Value: "none", Tier: "!"}})
	}
	if rg.SnapshotRetentionLimit == nil || *rg.SnapshotRetentionLimit == 0 {
		add(CodeRedisNoBackup, domain.SevWarn,
			[]domain.DetailRow{{Label: "Snapshot retention", Value: "0 days", Tier: "~"}})
	}

	if len(details) == 0 {
		return findings, nil
	}
	return findings, details
}
