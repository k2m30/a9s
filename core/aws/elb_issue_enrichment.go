// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// elb_issue_enrichment.go — Wave 2 issue enrichment for the elb resource type.
package aws

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	elbtypes "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// elb canonical FindingCodes.
const (
	elbCodeMisconfigured       domain.FindingCode = "elb.misconfigured"
	elbCodeDesyncMitigationOff domain.FindingCode = "elb.desync-mitigation-off"
	elbCodeInvalidHeadersKept  domain.FindingCode = "elb.invalid-headers-kept"
	elbCodePlainHTTPListener   domain.FindingCode = "elb.plain-http-listener"
	elbCodeWeakTLSPolicy       domain.FindingCode = "elb.weak-tls-policy"
)

// elbDesyncMonitorMode is the desync mitigation mode that only observes.
// AWS defaults to "defensive"; "strictest" is stricter still.
const elbDesyncMonitorMode = "monitor"

// elbPolicyProtocols reads the protocols AWS states for every predefined
// security policy (DescribeSSLPolicies, which answers every policy when no
// name is given), keyed by policy name. It is the one source of the weak-TLS
// verdict: a policy is judged by what it negotiates, never by its name. A nil
// api reads nothing.
func elbPolicyProtocols(ctx context.Context, api ELBv2DescribeSSLPoliciesAPI) (map[string][]string, error) {
	if api == nil {
		return nil, nil
	}
	policies, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, marker *string) ([]elbtypes.SslPolicy, *string, error) {
		out, err := api.DescribeSSLPolicies(ctx, &elasticloadbalancingv2.DescribeSSLPoliciesInput{Marker: marker})
		if err != nil {
			return nil, nil, err
		}
		return out.SslPolicies, out.NextMarker, nil
	})
	protocols := make(map[string][]string, len(policies))
	for _, p := range policies {
		protocols[aws.ToString(p.Name)] = p.SslProtocols
	}
	return protocols, walkErr(complete, err)
}

// elbProtocolsBelowTLS12 are the protocol names DescribeSSLPolicies lists for
// versions older than TLS 1.2.
var elbProtocolsBelowTLS12 = []string{"TLSv1", "TLSv1.1"} //nolint:gochecknoglobals // AWS protocol names

// elbListenerLogged reports whether access logs record the listener's
// traffic: an Application Load Balancer logs the HTTP and HTTPS requests it
// serves, and a Network Load Balancer's access logs "are created only if the
// load balancer has a TLS listener" (ELB Network Load Balancers guide, "Access
// logs").
func elbListenerLogged(l elbtypes.Listener) bool {
	switch l.Protocol {
	case elbtypes.ProtocolEnumHttp, elbtypes.ProtocolEnumHttps, elbtypes.ProtocolEnumTls:
		return true
	}
	return false
}

// elbCheckPolicyUnknown is what a balancer records when a listener names a
// security policy DescribeSSLPolicies did not return.
const elbCheckPolicyUnknown = "security policy not returned by DescribeSSLPolicies"

// elbListenerExposure classifies one listener of a load balancer for
// cleartext exposure, returning the finding code and the Attention row, or
// ok=false when the listener is fine.
// The phrase is the caller's: the code names every offending port of the
// balancer at once, so no single listener knows what it will say. The
// security policy of an HTTPS or TLS listener is judged from the protocols
// elbPolicyProtocols reads, through elbBelowTLS12.
//
// A listener carrying traffic in the clear exposes it unless its default
// action redirects to HTTPS. The balancer type is not consulted: an
// Application Load Balancer speaks only HTTP and HTTPS and a Network one only
// TCP, TLS and the datagram protocols, so the listener protocol already says
// which kind of balancer this is.
func elbListenerExposure(listener elbtypes.Listener) (domain.FindingCode, domain.DetailRow, bool) {
	port := int32(0)
	if listener.Port != nil {
		port = *listener.Port
	}
	protocol := string(listener.Protocol)
	switch listener.Protocol {
	case elbtypes.ProtocolEnumHttp, elbtypes.ProtocolEnumTcp:
		if ELBListenerIsPlaintext(listener.Protocol, port) && !redirectsToHTTPS(listener) {
			return elbCodePlainHTTPListener,
				domain.DetailRow{Label: "Listener", Value: fmt.Sprintf("%d/%s", port, protocol), Tier: "~"}, true
		}
	}
	return "", domain.DetailRow{}, false
}

// elbListenerSecurityPolicy returns the security policy an HTTPS or TLS
// listener terminates with, or "" for a listener that has none to judge.
func elbListenerSecurityPolicy(listener elbtypes.Listener) string {
	if listener.Protocol != elbtypes.ProtocolEnumHttps && listener.Protocol != elbtypes.ProtocolEnumTls {
		return ""
	}
	return aws.ToString(listener.SslPolicy)
}

// elbBelowTLS12 reports whether a protocol name DescribeSSLPolicies lists is a
// version older than TLS 1.2.
func elbBelowTLS12(protocol string) bool { return slices.Contains(elbProtocolsBelowTLS12, protocol) }

// ELBListenerIsPlaintext reports whether a listener carries traffic no one
// encrypted. HTTP does. TCP is a byte pipe, so what it carries depends on the
// port: a TCP listener on 443 is TLS passthrough — the session terminates on
// the target rather than on the balancer — while one on a conventionally
// plaintext port is clear traffic. TLS and HTTPS terminate on the balancer
// and are never plaintext.
//
// The load balancer type is not a parameter: an Application Load Balancer
// speaks only HTTP and HTTPS, a Network one only TCP, TLS, UDP and the rest,
// so the protocol already says which kind of balancer it is on.
func ELBListenerIsPlaintext(protocol elbtypes.ProtocolEnum, port int32) bool {
	switch protocol {
	case elbtypes.ProtocolEnumHttp:
		return true
	case elbtypes.ProtocolEnumTcp:
		return port == 80 || port == 8080
	default:
		return false
	}
}

// redirectsToHTTPS reports whether every default action of the listener sends
// the client to HTTPS instead of serving the request in the clear.
func redirectsToHTTPS(listener elbtypes.Listener) bool {
	for _, action := range listener.DefaultActions {
		if action.Type != elbtypes.ActionTypeEnumRedirect || action.RedirectConfig == nil {
			return false
		}
		if !strings.EqualFold(aws.ToString(action.RedirectConfig.Protocol), "HTTPS") {
			return false
		}
	}
	return len(listener.DefaultActions) > 0
}

// EnrichELBAttributes runs elbSignals over each load balancer: its
// attributes, its listeners, and the security policies its TLS listeners
// name. The misconfigured finding is "~" (SevWarn) for a balancer missing
// deletion protection or access logging, as its FindingDef in
// catalog_networking.go declares: both missing at once is the AWS
// create-load-balancer default and must not escalate to SevBroken, which
// would paint every freshly-created, unhardened balancer red.
//
// The calls take the balancer's ARN, which the elb fetcher stores in
// Fields["load_balancer_arn"]; its ID is the bare name, which the calls
// refuse with ValidationError.
func EnrichELBAttributes(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, elbSignals...)
}

func elbReadable(_ SignalPass, r resource.Resource) bool { return r.Fields["load_balancer_arn"] != "" }

// elbAttributes is the balancer's attributes, read once for the signals
// that judge them; nil without an ELB client.
func elbAttributes(ctx context.Context, p SignalPass, r resource.Resource) (map[string]string, error) {
	return passOnce(ctx, p, "elb/attributes/"+r.ID, func(ctx context.Context) (map[string]string, error) {
		if p.Clients.ELBv2 == nil {
			return nil, nil
		}
		out, err := p.Clients.ELBv2.DescribeLoadBalancerAttributes(ctx, &elasticloadbalancingv2.DescribeLoadBalancerAttributesInput{
			LoadBalancerArn: aws.String(r.Fields["load_balancer_arn"]),
		})
		if err != nil {
			return nil, err
		}
		attrs := make(map[string]string, len(out.Attributes))
		for _, a := range out.Attributes {
			if a.Key != nil && a.Value != nil {
				attrs[*a.Key] = *a.Value
			}
		}
		return attrs, nil
	})
}

// elbListeners is the balancer's listeners, read once for the signals that
// judge them, with what the walk left open; nil without an ELB client.
func elbListeners(ctx context.Context, p SignalPass, r resource.Resource) ([]elbtypes.Listener, error) {
	return passOnce(ctx, p, "elb/listeners/"+r.ID, func(ctx context.Context) ([]elbtypes.Listener, error) {
		if p.Clients.ELBv2 == nil {
			return nil, nil
		}
		return allELBListeners(ctx, p.Clients, r.Fields["load_balancer_arn"])
	})
}

// elbWeakTLS is a balancer's security policy verdict: the offending
// listeners, and what left a policy undecided.
type elbWeakTLS struct {
	offenders []elbOffendingListener
	unread    error
}

// elbMisconfigured is what a balancer's attributes and listeners show of its
// configuration: the rows of each setting that is off, and the listener read
// that failed, leaving the access-log setting unjudged.
type elbMisconfigured struct {
	rows   []domain.DetailRow
	unread error
}

var elbSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[map[string]string]{
		Name:    "DescribeLoadBalancerAttributes",
		Codes:   []domain.FindingCode{elbCodeDesyncMitigationOff, elbCodeInvalidHeadersKept},
		Applies: elbReadable,
		Proves:  true,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (map[string]string, error) {
			attrs, err := elbAttributes(ctx, p, r)
			return attrs, goneIfNotFound(err)
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, attrs map[string]string) error {
			if v, ok := attrs["routing.http.desync_mitigation_mode"]; ok && v == elbDesyncMonitorMode {
				setWave2Finding(out, r.ID, elbCodeDesyncMitigationOff, []domain.DetailRow{{Label: "Desync mitigation", Value: elbDesyncMonitorMode, Tier: tierOf(elbCodeDesyncMitigationOff)}})
			}
			if v, ok := attrs["routing.http.drop_invalid_header_fields.enabled"]; ok && v != "true" {
				setWave2Finding(out, r.ID, elbCodeInvalidHeadersKept, []domain.DetailRow{{Label: "Drop invalid headers", Value: "disabled", Tier: tierOf(elbCodeInvalidHeadersKept)}})
			}
			return nil
		},
	},
	// Access logs record what a listener of a logged protocol carries, so the
	// access-log setting is judged with the listeners; a listener read that
	// fails leaves only that half open, beside the deletion protection the
	// attributes already decided.
	&Signal[elbMisconfigured]{
		Name:    "deletion protection and access logs",
		Codes:   []domain.FindingCode{elbCodeMisconfigured},
		Applies: elbReadable,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (elbMisconfigured, error) {
			attrs, err := elbAttributes(ctx, p, r)
			if err != nil {
				return elbMisconfigured{}, err
			}
			var a elbMisconfigured
			if attrs["deletion_protection.enabled"] == "false" {
				a.rows = append(a.rows, domain.DetailRow{Label: "Deletion Protection", Value: "disabled", Tier: "~"})
			}
			if attrs["access_logs.s3.enabled"] != "false" {
				return a, nil
			}
			listeners, err := elbListeners(ctx, p, r)
			if slices.ContainsFunc(listeners, elbListenerLogged) {
				a.rows = append(a.rows, domain.DetailRow{Label: "Access Logs", Value: "disabled", Tier: "~"})
				return a, nil
			}
			a.unread = err
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a elbMisconfigured) error {
			if len(a.rows) > 0 {
				setWave2Finding(out, r.ID, elbCodeMisconfigured, a.rows)
			}
			return a.unread
		},
	},
	// Every offending port is a port to fix, so each finding names all of
	// them rather than sending the operator back to the console for the rest
	// of a list only the balancer knows. DescribeListeners does not promise an
	// order, so the ports are sorted numerically and the rows follow them: an
	// unchanged balancer must render the same cell twice.
	&Signal[walked[elbtypes.Listener]]{
		Name:    "DescribeListeners",
		Codes:   []domain.FindingCode{elbCodePlainHTTPListener},
		Applies: elbReadable,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (walked[elbtypes.Listener], error) {
			listeners, err := elbListeners(ctx, p, r)
			return walked[elbtypes.Listener]{listeners, err}, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, listeners walked[elbtypes.Listener]) error {
			var offenders []elbOffendingListener
			for _, listener := range listeners.items {
				if _, row, bad := elbListenerExposure(listener); bad {
					offenders = append(offenders, elbOffendingListener{port: aws.ToInt32(listener.Port), row: row})
				}
			}
			if ports, rows := elbOffendersInPortOrder(offenders); ports != "" {
				setWave2Finding(out, r.ID, elbCodePlainHTTPListener, rows, ports)
			}
			return listeners.open
		},
	},
	// The policies are region-wide and matter only to a listener that
	// terminates TLS, so they are read once, when the first such one is found.
	&Signal[elbWeakTLS]{
		Name:    "DescribeSSLPolicies",
		Codes:   []domain.FindingCode{elbCodeWeakTLSPolicy},
		Applies: elbReadable,
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (elbWeakTLS, error) {
			listeners, open := elbListeners(ctx, p, r)
			v := elbWeakTLS{unread: open}
			api, _ := p.Clients.ELBv2.(ELBv2DescribeSSLPoliciesAPI)
			if api == nil || !slices.ContainsFunc(listeners, func(l elbtypes.Listener) bool { return elbListenerSecurityPolicy(l) != "" }) {
				return v, nil
			}
			protocols, err := passOnce(ctx, p, "elb/ssl-policies", func(ctx context.Context) (map[string][]string, error) {
				return elbPolicyProtocols(ctx, api)
			})
			for _, listener := range listeners {
				policy := elbListenerSecurityPolicy(listener)
				if policy == "" {
					continue
				}
				stated, known := protocols[policy]
				switch {
				case !known && err != nil:
					v.unread = errors.Join(open, err)
				case !known:
					v.unread = errors.Join(open, notInspected(elbCheckPolicyUnknown))
				case slices.ContainsFunc(stated, elbBelowTLS12):
					port := aws.ToInt32(listener.Port)
					v.offenders = append(v.offenders, elbOffendingListener{port: port,
						row: domain.DetailRow{Label: "Security policy", Value: fmt.Sprintf("%d: %s", port, policy), Tier: "~"}})
				}
			}
			return v, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, v elbWeakTLS) error {
			if ports, rows := elbOffendersInPortOrder(v.offenders); ports != "" {
				setWave2Finding(out, r.ID, elbCodeWeakTLSPolicy, rows, ports)
			}
			return v.unread
		},
	},
}

// allELBListeners reads a balancer's listeners to the end. DescribeListeners
// pages, and a cleartext listener on the second page is as exposed as one on
// the first; a walk that stopped before the last page answers with the
// listeners read and what it left open (walkErr).
func allELBListeners(ctx context.Context, clients *ServiceClients, lbARN string) ([]elbtypes.Listener, error) {
	fetch := resource.GetPaginatedChildFetcher("elb_listeners")
	listeners, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]elbtypes.Listener, *string, error) {
		page, err := fetch(ctx, clients, resource.ParentContext{"load_balancer_arn": lbARN}, aws.ToString(token))
		if err != nil {
			return nil, nil, err
		}
		var out []elbtypes.Listener
		for _, lr := range page.Resources {
			if listener, ok := assertStruct[elbtypes.Listener](lr.RawStruct); ok {
				out = append(out, listener)
			}
		}
		if page.Pagination == nil {
			return out, nil, nil
		}
		return out, &page.Pagination.NextToken, nil
	})
	return listeners, walkErr(complete, err)
}

// elbOffendingListener pairs a listener's port with the row that describes it,
// so sorting one keeps the other alongside.
type elbOffendingListener struct {
	port int32
	row  domain.DetailRow
}

// elbOffendersInPortOrder renders the joined port list and the rows in the
// same numeric order. An empty port list means there is nothing to report.
func elbOffendersInPortOrder(offenders []elbOffendingListener) (string, []domain.DetailRow) {
	if len(offenders) == 0 {
		return "", nil
	}
	slices.SortFunc(offenders, func(a, b elbOffendingListener) int { return cmp.Compare(a.port, b.port) })
	ports := make([]string, 0, len(offenders))
	rows := make([]domain.DetailRow, 0, len(offenders))
	for _, o := range offenders {
		ports = append(ports, strconv.Itoa(int(o.port)))
		rows = append(rows, o.row)
	}
	return strings.Join(ports, ", "), rows
}
