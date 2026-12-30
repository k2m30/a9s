// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// redshift_issue_enrichment.go — Wave 2 issue enrichment for the redshift
// resource type: the two cluster-security settings that are not carried on
// DescribeClusters and each need their own read-only call.
package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	redshifttypes "github.com/aws/aws-sdk-go-v2/service/redshift/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// redshift canonical Wave-2 FindingCodes.
const (
	redshiftCodeAuditLoggingOff domain.FindingCode = "redshift.audit-logging-off"
	redshiftCodeRequireSSLOff   domain.FindingCode = "redshift.require-ssl-off"
)

// EnrichRedshiftPosture runs redshiftSignals, which report the two
// cluster-security settings DescribeClusters does not carry:
//
//   - DescribeLoggingStatus per cluster → redshift.audit-logging-off
//   - DescribeClusterParameters per distinct parameter group → redshift.require-ssl-off
//
// Parameter groups are shared across clusters in every fleet worth the name,
// so each group's walk is made once per pass, however many clusters use it.
func EnrichRedshiftPosture(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, redshiftSignals...)
}

// redshiftRequireSSLAnswer is a cluster's effective require_ssl; known is
// false when no parameter group could be read, in which case no finding is
// emitted: an unread setting is unknown, not disabled. unread is the first
// group read that failed: a group that did answer still decides the verdict
// beside it.
type redshiftRequireSSLAnswer struct {
	value  string
	known  bool
	unread error
}

var redshiftSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[*redshift.DescribeLoggingStatusOutput]{
		Name:  "DescribeLoggingStatus",
		Codes: []domain.FindingCode{redshiftCodeAuditLoggingOff},
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*redshift.DescribeLoggingStatusOutput, error) {
			if p.Clients == nil || p.Clients.Redshift == nil {
				return nil, nil
			}
			return p.Clients.Redshift.DescribeLoggingStatus(ctx, &redshift.DescribeLoggingStatusInput{ClusterIdentifier: aws.String(r.ID)})
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, logging *redshift.DescribeLoggingStatusOutput) error {
			// No supporting row: "Audit logging: off" is the phrase split on a
			// colon, and a row restating the phrase says one fact twice.
			if logging != nil && !aws.ToBool(logging.LoggingEnabled) {
				setWave2Finding(out, r.ID, redshiftCodeAuditLoggingOff, nil)
			}
			return nil
		},
	},
	&Signal[redshiftRequireSSLAnswer]{
		Name:    "DescribeClusterParameters",
		Codes:   []domain.FindingCode{redshiftCodeRequireSSLOff},
		Applies: func(_ SignalPass, r resource.Resource) bool { return len(redshiftParamGroupNames(r)) > 0 },
		Key:     func(r resource.Resource) string { return strings.Join(redshiftParamGroupNames(r), ",") },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (redshiftRequireSSLAnswer, error) {
			if p.Clients == nil || p.Clients.Redshift == nil {
				return redshiftRequireSSLAnswer{}, nil
			}
			a, err := redshiftRequireSSL(ctx, p, r)
			a.unread = err
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a redshiftRequireSSLAnswer) error {
			if !a.known || strings.EqualFold(a.value, "true") {
				return a.unread
			}
			// The parameter's stored value is the string "false"; the row says
			// what that means for connections.
			shown := "off"
			if a.value == "" {
				shown = "unset"
			}
			// The row exists to name the parameter an operator edits, so the
			// identifier rides along as an aside beside the value.
			shown += " (require_ssl)"
			setWave2Finding(out, r.ID, redshiftCodeRequireSSLOff, []domain.DetailRow{{Label: "Requires encrypted connections", Value: shown, Tier: tierOf(redshiftCodeRequireSSLOff)}})
			return a.unread
		},
	},
}

// redshiftParamGroupNames are the names of the parameter groups a cluster
// uses; none for a row that is not a cluster.
func redshiftParamGroupNames(r resource.Resource) []string {
	cluster, ok := assertStruct[redshifttypes.Cluster](r.RawStruct)
	if !ok {
		return nil
	}
	var names []string
	for _, pg := range cluster.ClusterParameterGroups {
		if name := aws.ToString(pg.ParameterGroupName); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// errRedshiftParamsCutShort is the answer a parameter walk gives when it ran
// out of pages before require_ssl appeared: the setting is unread, which the
// caller marks as a coverage gap on the cluster rather than a value.
var errRedshiftParamsCutShort = fmt.Errorf("%w: require_ssl not found within %d pages of parameters", errPageCap, PerParentPageCap)

// redshiftRequireSSL returns the effective require_ssl value for a cluster.
// The first read failure is the read's error: the cluster is marked with it.
func redshiftRequireSSL(ctx context.Context, p SignalPass, r resource.Resource) (redshiftRequireSSLAnswer, error) {
	a := redshiftRequireSSLAnswer{}
	var firstErr error
	for _, name := range redshiftParamGroupNames(r) {
		v, err := passOnce(ctx, p, "redshift/group/"+name, func(ctx context.Context) (string, error) {
			return redshiftGroupRequireSSL(ctx, p.Clients, name)
		})
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		a.known = true
		// Any group that requires SSL settles the question for the cluster.
		if strings.EqualFold(v, "true") {
			return redshiftRequireSSLAnswer{value: v, known: true}, firstErr
		}
		a.value = v
	}
	return a, firstErr
}

// redshiftGroupRequireSSL reads one parameter group's require_ssl.
func redshiftGroupRequireSSL(ctx context.Context, clients *ServiceClients, name string) (string, error) {
	if clients.Redshift == nil {
		return "", errClientMissing
	}
	// A parameter group holds dozens of parameters and AWS pages them, so
	// require_ssl can land past the first page; the walk ends on the page
	// that holds it.
	values, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]string, *string, error) {
		out, err := clients.Redshift.DescribeClusterParameters(ctx, &redshift.DescribeClusterParametersInput{
			ParameterGroupName: aws.String(name),
			Marker:             marker,
		})
		if err != nil {
			return nil, nil, err
		}
		for _, param := range out.Parameters {
			if strings.EqualFold(aws.ToString(param.ParameterName), "require_ssl") && aws.ToString(param.ParameterValue) != "" {
				return []string{aws.ToString(param.ParameterValue)}, nil, nil
			}
		}
		return nil, out.Marker, nil
	})
	if err != nil {
		return "", err
	}
	if !complete {
		// The cap is a limit on what a9s read, not evidence the parameter is
		// unset.
		return "", errRedshiftParamsCutShort
	}
	if len(values) > 0 {
		return values[0], nil
	}
	return "", nil
}
