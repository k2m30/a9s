// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// r53_issue_enrichment.go — Wave 2 issue enrichment for the r53 resource type.
package aws

import (
	"context"

	"net/netip"

	"github.com/aws/aws-sdk-go-v2/aws"
	r53svc "github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// r53 canonical FindingCodes.
const (
	r53CodeOrphanPrivateZone domain.FindingCode = "r53.orphan-private-zone"

	// CodeR53QueryLoggingOff — a public zone with no query-logging config.
	CodeR53QueryLoggingOff domain.FindingCode = "r53.query-logging-off"

	// CodeR53DanglingRecord — an A record in a public zone whose address is
	// an elastic IP this account holds with nothing attached to it.
	CodeR53DanglingRecord domain.FindingCode = "r53.dangling-record"
)

// The four answers R53AddressOwnership gives about one address. They are a
// closed vocabulary: a record is only dangling when the account can prove the
// address reaches nothing, and every other answer renders as something other
// than broken.
const (
	// R53AddrHeld — an instance in this account carries the address, or an
	// elastic IP this account holds is attached to something.
	R53AddrHeld = "held"
	// R53AddrUnattached — an elastic IP this account holds carries the
	// address and has nothing behind it. This is the only dangling case the
	// account's own inventory can prove.
	R53AddrUnattached = "unattached"
	// R53AddrOutside — nothing in this account's inventory carries the
	// address, so it belongs to another account, another provider or
	// somewhere off AWS entirely, and this account cannot judge it.
	R53AddrOutside = "outside"
	// R53AddrUnknown — an inventory the verdict depends on was absent or
	// truncated, so the address may simply be on a page nobody loaded.
	R53AddrUnknown = "unknown"
)

// R53AddressOwnership says what this account can prove about a public address
// a record points at. It reads the account's own inventory out of the cache,
// which is the only evidence a read-only session has.
//
// An address the account does not hold is not thereby released: absence from
// an inventory is absence of evidence, and treating it as proof turns a record
// pointing at a CDN, another account or on-premises into a broken finding.
func R53AddressOwnership(addr string, cache resource.ResourceCache) string {
	held := heldPublicAddresses(cache)
	if held == nil {
		return R53AddrUnknown
	}
	if word, ours := held[addr]; ours {
		return word
	}
	return R53AddrOutside
}

// heldPublicAddresses maps every public address this account holds to what the
// inventory says about it: R53AddrHeld when something is behind it,
// R53AddrUnattached for an elastic IP with nothing behind it. It returns nil
// when either cache is absent or truncated, in which case an address missing
// from them may simply be on a page nobody loaded.
//
// An instance address is always held: it exists because the instance does.
// Only an elastic IP can outlive what it pointed at, and eip.go writes that
// state into Fields["status"] rather than making every reader re-derive it.
// The ec2 cache is read last for that reason: should both inventories claim
// one address, being attached to a running instance is the stronger evidence
// and must not be overwritten by an idle-elastic-IP verdict.
//
// An address carried only by a network interface reads as outside the
// account and emits nothing: the eni cache carries no public_ip.
func heldPublicAddresses(cache resource.ResourceCache) map[string]string {
	held := make(map[string]string)
	for _, name := range []string{"eip", "ec2"} {
		rows, check := completeList(cache, name)
		if check != "" {
			return nil
		}
		for _, r := range rows {
			ip := r.Fields["public_ip"]
			if ip == "" {
				continue
			}
			word := R53AddrHeld
			if name == "eip" && r.Fields["status"] == eipStatusUnattached {
				word = R53AddrUnattached
			}
			held[ip] = word
		}
	}
	return held
}

// r53Dangling keeps the address that dangles, which need not be the record's
// first.
type r53Dangling struct {
	record r53types.ResourceRecordSet
	target string
}

// r53DanglingRecords returns the records pointing at an elastic IP this
// account holds with nothing behind it — the one unreachable target the
// inventory proves — each with that address. Only plain A records carry a
// comparable address: an alias target names a resource rather than an
// address, AAAA and CNAME are outside this check, and a private address
// cannot be claimed.
func r53DanglingRecords(records []r53types.ResourceRecordSet, held map[string]string) []r53Dangling {
	var out []r53Dangling
	for _, rec := range records {
		if rec.Type != r53types.RRTypeA || rec.AliasTarget != nil {
			continue
		}
		for _, rr := range rec.ResourceRecords {
			ip, err := netip.ParseAddr(aws.ToString(rr.Value))
			if err != nil || !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
				continue
			}
			if held[ip.String()] == R53AddrUnattached {
				out = append(out, r53Dangling{record: rec, target: aws.ToString(rr.Value)})
				break
			}
		}
	}
	return out
}

// EnrichRoute53Zone runs r53Signals: GetHostedZone per zone the list row does
// not name public, raising a finding for private zones that have no VPC
// associations (orphaned private zone), and the query-logging and record
// checks of a public zone.
//
// Findings:
//   - HostedZone.Config.PrivateZone == true AND VPCs[] empty → "~" finding
//     "private zone with no VPC associations (orphan)"
//
// Per-zone errors → Truncated.
func EnrichRoute53Zone(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, r53Signals...)
}

func r53ZoneIDOf(r resource.Resource) string {
	if id := r.Fields["zone_id"]; id != "" {
		return id
	}
	return r.ID
}

// r53DanglingAnswer is what one public zone's record walk returned. The walk
// stops at the page cap, so records are what the pages read held; err is the
// walk's failure, and unread says the address inventory the verdict joins
// against is absent or truncated, so no record was read.
type r53DanglingAnswer struct {
	read     bool
	unread   bool
	records  []r53types.ResourceRecordSet
	held     map[string]string
	complete bool
	err      error
}

var r53Signals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// GetHostedZone answers the private-zone orphan check alone. The list row
	// already says whether the zone is public, so a public zone is not asked,
	// and a refusal of that call cannot leave its public-zone checks unread.
	&Signal[*r53svc.GetHostedZoneOutput]{
		Name:    "GetHostedZone",
		Codes:   []domain.FindingCode{r53CodeOrphanPrivateZone},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["private_zone"] != "false" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (*r53svc.GetHostedZoneOutput, error) {
			if p.Clients.Route53 == nil {
				return nil, nil
			}
			return p.Clients.Route53.GetHostedZone(ctx, &r53svc.GetHostedZoneInput{Id: aws.String(r53ZoneIDOf(r))})
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, zone *r53svc.GetHostedZoneOutput) error {
			switch {
			case zone == nil:
				return nil
			case zone.HostedZone == nil:
				return UnusableAnswerErr{Call: "GetHostedZone", Field: "hosted zone"}
			case zone.HostedZone.Config == nil || !zone.HostedZone.Config.PrivateZone || len(zone.VPCs) > 0:
				return nil
			}
			// The zone identifier is the row's whole job: the phrase already says
			// what is wrong, so a second row repeating it prints one fact twice.
			setWave2Finding(out, r.ID, r53CodeOrphanPrivateZone, []domain.DetailRow{
				{Label: "Zone ID", Value: r53ZoneIDOf(r), Tier: "~"},
			})
			return nil
		},
	},
	// A zone with no config on any page has none at all.
	&Signal[bool]{
		Name:    "ListQueryLoggingConfigs",
		Codes:   []domain.FindingCode{CodeR53QueryLoggingOff},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["private_zone"] == "false" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
			if p.Clients.Route53 == nil {
				return false, nil
			}
			// ListQueryLoggingConfigs pages by NextToken
			// (https://docs.aws.amazon.com/Route53/latest/APIReference/API_ListQueryLoggingConfigs.html).
			configs, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]r53types.QueryLoggingConfig, *string, error) {
				out, err := p.Clients.Route53.ListQueryLoggingConfigs(ctx, &r53svc.ListQueryLoggingConfigsInput{HostedZoneId: aws.String(r53ZoneIDOf(r)), NextToken: token})
				if err != nil {
					return nil, nil, err
				}
				if len(out.QueryLoggingConfigs) > 0 {
					// One config means query logging is on: the walk ends at the first.
					return out.QueryLoggingConfigs, nil, nil
				}
				return out.QueryLoggingConfigs, out.NextToken, nil
			})
			if err == nil && len(configs) == 0 && !complete {
				err = errPageCap
			}
			return err == nil && len(configs) == 0, err
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, off bool) error {
			if off {
				setWave2Finding(out, r.ID, CodeR53QueryLoggingOff, []domain.DetailRow{{Label: "Zone type", Value: "public", Tier: tierOf(CodeR53QueryLoggingOff)}})
			}
			return nil
		},
	},
	// When the address inventory is absent or truncated the zone is marked not
	// inspected for this check: it cannot distinguish a released address from
	// an unloaded page, and calling that a takeover sends an operator chasing
	// a healthy record.
	&Signal[r53DanglingAnswer]{
		Name:    "ListResourceRecordSets",
		Codes:   []domain.FindingCode{CodeR53DanglingRecord},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.Fields["private_zone"] == "false" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (r53DanglingAnswer, error) {
			if p.Clients.Route53 == nil {
				return r53DanglingAnswer{}, nil
			}
			held, _ := passOnce(ctx, p, "r53/held-addresses", func(context.Context) (map[string]string, error) { return heldPublicAddresses(p.Cache), nil })
			if held == nil {
				return r53DanglingAnswer{read: true, unread: true}, nil
			}
			a := r53DanglingAnswer{read: true, held: held}
			a.records, a.complete, a.err = r53ZoneRecords(ctx, p.Clients.Route53, r53ZoneIDOf(r))
			return a, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a r53DanglingAnswer) error {
			if !a.read {
				return nil
			}
			if a.unread {
				return notInspected(checkListIncomplete("address"))
			}
			// A dangling record found on the pages that were read is real; what a
			// scan that did not read the whole zone cannot say is that the rest is
			// clean.
			for _, d := range r53DanglingRecords(a.records, a.held) {
				setWave2Finding(out, r.ID, CodeR53DanglingRecord, []domain.DetailRow{
					{Label: "Record", Value: aws.ToString(d.record.Name), Tier: "!"},
					{Label: "Target", Value: d.target, Tier: "!"},
				})
			}
			switch {
			case a.err != nil:
				return a.err
			case !a.complete:
				return errPageCap
			}
			return nil
		},
	},
}
