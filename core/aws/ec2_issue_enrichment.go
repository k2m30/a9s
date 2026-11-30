// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ec2_issue_enrichment.go — Wave 2 issue enrichment for the ec2 resource type.
package aws

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2svc "github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ec2 canonical FindingCodes. Each condition gets its OWN code so it carries
// its own FindingDef phrase, severity and Attention entry, instead of folding
// every status/event condition under one code and one phrase.
const (
	ec2CodeInstanceStatusImpaired     domain.FindingCode = "ec2.instance-status-impaired"
	ec2CodeInstanceStatusInitializing domain.FindingCode = "ec2.instance-status.initializing"
	ec2CodeInstanceStatusInsufficient domain.FindingCode = "ec2.instance-status.insufficient-data"
	ec2CodeScheduledEvent             domain.FindingCode = "ec2.scheduled-event"
	ec2CodeInternetExposed            domain.FindingCode = "ec2.internet-exposed"
	ec2CodeInternetExposedAll         domain.FindingCode = "ec2.internet-exposed-all"
	//nolint:gosec // G101 false positive: a finding code, not a credential
	ec2CodeUserDataSecret domain.FindingCode = "ec2.user-data-secret"
)

// classifyEC2Status maps an AWS instance/system status-check value to its
// FindingCode and severity per docs/resources/ec2.md. Only "impaired" is Broken;
// "initializing" and "insufficient-data" are Warning and must never carry
// the "impaired" wording, and each gets its own code. "ok" and
// "not-applicable" produce no finding — AWS classifies "not-applicable" as
// Healthy/informational.
func classifyEC2Status(status ec2types.SummaryStatus) (domain.FindingCode, bool) {
	switch status {
	case ec2types.SummaryStatusImpaired:
		return ec2CodeInstanceStatusImpaired, true
	case ec2types.SummaryStatusInitializing:
		return ec2CodeInstanceStatusInitializing, true
	case ec2types.SummaryStatusInsufficientData:
		return ec2CodeInstanceStatusInsufficient, true
	default:
		return "", false
	}
}

// EnrichEC2InstanceStatus runs ec2Signals: DescribeInstanceStatus
// (IncludeAllInstances=true, account-wide, paginated) for every instance whose
// system or instance status is not "ok" or that has a scheduled event within
// the next 7 days, each instance's user data for a plaintext credential, and
// the cross-reference of its addresses, security groups and route tables for
// a path from the internet.
func EnrichEC2InstanceStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ec2Signals...)
}

var ec2Signals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[ec2ExposureVerdict]{
		Name:  "VPC block public access",
		Codes: []domain.FindingCode{ec2CodeInternetExposed, ec2CodeInternetExposedAll},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			if !appliesAny("ec2", r.Fields["state"], ec2CodeInternetExposed, ec2CodeInternetExposedAll) {
				return false
			}
			inst, ok := assertStruct[ec2types.Instance](r.RawStruct)
			return ok && slices.ContainsFunc(ec2Interfaces(inst), ec2Interface.public)
		},
		Account: ec2InternetExposure,
		Judge: func(out *IssueEnricherResult, r resource.Resource, v ec2ExposureVerdict) error {
			if v.code != "" {
				setWave2Finding(out, r.ID, v.code, v.rows, v.values...)
			}
			return v.unread
		},
	},
	&Signal[string]{
		Name:  "DescribeInstanceAttribute(userData)",
		Codes: []domain.FindingCode{ec2CodeUserDataSecret},
		// The call is not part of the EC2API aggregate (see
		// ec2_interfaces.go), so a client that cannot serve it — every narrow
		// test double — reads as a script with nothing in it.
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (string, error) {
			api, ok := p.Clients.EC2.(EC2DescribeInstanceAttributeAPI)
			if !ok {
				return "", nil
			}
			out, err := api.DescribeInstanceAttribute(ctx, &ec2svc.DescribeInstanceAttributeInput{
				InstanceId: aws.String(r.ID),
				Attribute:  ec2types.InstanceAttributeNameUserData,
			})
			if err != nil {
				return "", err
			}
			var raw string
			if out != nil && out.UserData != nil {
				raw = aws.ToString(out.UserData.Value)
			}
			return raw, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, raw string) error {
			if rows := secretScanTextRows(decodeUserData(raw)); len(rows) > 0 {
				setWave2Finding(out, r.ID, ec2CodeUserDataSecret, rows)
			}
			return nil
		},
	},
	&Signal[[]ec2types.InstanceStatus]{
		Name: "DescribeInstanceStatus",
		Codes: []domain.FindingCode{
			ec2CodeInstanceStatusImpaired, ec2CodeInstanceStatusInitializing,
			ec2CodeInstanceStatusInsufficient, ec2CodeScheduledEvent,
		},
		Account: ec2InstanceStatuses,
		Judge:   judgeEC2InstanceStatus,
	},
}

// ec2InstanceStatuses walks DescribeInstanceStatus and answers each instance
// the walk names. One account-wide call answers for every row on screen, so a
// walk that stops early leaves the rows it never named uninspected, the same
// contract as the ebs-snap public-share query. An on-demand check asks about
// its instances alone.
func ec2InstanceStatuses(ctx context.Context, p SignalPass) (map[string][]ec2types.InstanceStatus, error) {
	if p.Clients == nil || p.Clients.EC2 == nil {
		return nil, nil
	}
	var only []string
	if p.OnDemand {
		for _, r := range p.Rows {
			only = append(only, r.ID)
		}
	}
	statuses, complete, err := PageAll(ctx, EnrichmentCap, func(ctx context.Context, token *string) ([]ec2types.InstanceStatus, *string, error) {
		out, err := p.Clients.EC2.DescribeInstanceStatus(ctx, &ec2svc.DescribeInstanceStatusInput{
			IncludeAllInstances: aws.Bool(true),
			InstanceIds:         only,
			NextToken:           token,
		})
		if err != nil {
			return nil, nil, err
		}
		return out.InstanceStatuses, out.NextToken, nil
	})
	if err == nil && !complete {
		err = errWalkCap
	}
	answers := make(map[string][]ec2types.InstanceStatus, len(statuses))
	for _, is := range statuses {
		if id := aws.ToString(is.InstanceId); id != "" {
			answers[id] = append(answers[id], is)
		}
	}
	return answers, err
}

// judgeEC2InstanceStatus raises one finding per condition on the instance
// (impaired / initializing / insufficient-data / scheduled-event), each under
// its own code, even when InstanceStatus and SystemStatus both classify to
// the same code. An instance the walk named more than once states each
// condition once, with every entry's rows.
func judgeEC2InstanceStatus(out *IssueEnricherResult, r resource.Resource, statuses []ec2types.InstanceStatus) error {
	for _, is := range statuses {
		judgeEC2StatusEntry(out, r.ID, is)
	}
	return nil
}

func judgeEC2StatusEntry(out *IssueEnricherResult, id string, is ec2types.InstanceStatus) {
	conditions := make(map[domain.FindingCode][]domain.DetailRow)
	if is.InstanceStatus != nil {
		if code, ok := classifyEC2Status(is.InstanceStatus.Status); ok {
			conditions[code] = append(conditions[code], domain.DetailRow{Label: "Instance Status", Value: domain.HumanizeStatusPhrase(string(is.InstanceStatus.Status)), Tier: tierOf(code)})
		}
	}
	if is.SystemStatus != nil {
		if code, ok := classifyEC2Status(is.SystemStatus.Status); ok {
			conditions[code] = append(conditions[code], domain.DetailRow{Label: "System Status", Value: domain.HumanizeStatusPhrase(string(is.SystemStatus.Status)), Tier: tierOf(code)})
		}
	}
	// An event is a window: AWS may start it at NotBefore and starts it by
	// NotBeforeDeadline. Either falling within 7d is actionable.
	cutoff := time.Now().Add(7 * 24 * time.Hour)
	for _, ev := range is.Events {
		// AWS keeps a finished event describable for a week and marks it by
		// prefixing the description with "[Completed]"; there is nothing left
		// for the operator to plan around.
		if strings.HasPrefix(aws.ToString(ev.Description), "[Completed]") {
			continue
		}
		soon := func(t *time.Time) bool { return t != nil && t.Before(cutoff) }
		if !soon(ev.NotBeforeDeadline) && !soon(ev.NotBefore) {
			continue
		}
		value := string(ev.Code)
		if ev.NotBefore != nil {
			value += ", earliest start " + domain.FormatTime(*ev.NotBefore)
		}
		if ev.NotBeforeDeadline != nil {
			value += ", deadline " + domain.FormatTime(*ev.NotBeforeDeadline)
		}
		conditions[ec2CodeScheduledEvent] = append(conditions[ec2CodeScheduledEvent], domain.DetailRow{
			Label: "Scheduled Event",
			Value: value,
			Tier:  "~",
		})
	}
	// A stable order so output is deterministic across runs.
	for _, code := range slices.Sorted(maps.Keys(conditions)) {
		setWave2Finding(out, id, code, conditions[code])
	}
}

// ec2ExposureVerdict is one instance's internet-exposure answer: the finding
// to raise (code empty for none), and what left the answer undecided.
type ec2ExposureVerdict struct {
	code   domain.FindingCode
	rows   []domain.DetailRow
	values []string
	unread error
}

// ec2InternetExposure is the ec2 ↔ sg ↔ rtb cross-reference: a public
// address whose interface's security groups open a sensitive port, or every
// port, to everyone on that address's family, in a subnet whose route table
// sends that family's default route to an internet gateway, is reachable from
// the internet unless the Region's VPC block public access closes the
// interface's VPC and subnet (vpcIngressAllowed, read only for an interface
// that would otherwise be exposed). The exposure rule per address family is
// owned by sg.go (sgFamilyExposure), and this pass only joins it to each
// interface.
//
// A NAT gateway or an egress-only gateway admits nothing inbound, so an
// address behind one is not exposed. A group or a route table the loaded
// lists cannot answer for leaves the row not inspected — beside the finding
// when one was found, since the unread part could widen it.
func ec2InternetExposure(ctx context.Context, p SignalPass) (map[string]ec2ExposureVerdict, error) {
	sgRows, sgCheck := completeList(p.Cache, "sg")
	tables, rtbCheck := completeList(p.Cache, "rtb")
	groups := make(map[string]ec2types.SecurityGroup, len(sgRows))
	for _, sg := range sgRows {
		if raw, ok := assertStruct[ec2types.SecurityGroup](sg.RawStruct); ok {
			groups[sg.ID] = raw
		}
	}
	verdicts := make(map[string]ec2ExposureVerdict, len(p.Rows))
	for _, r := range p.Rows {
		if len(sgRows) == 0 && sgCheck != "" {
			verdicts[r.ID] = ec2ExposureVerdict{unread: notInspected(sgCheck)}
			continue
		}
		verdicts[r.ID] = ec2ExposureOf(ctx, p.Clients, r, groups, tables, rtbCheck == "")
	}
	return verdicts, nil
}

// ec2ExposureOf judges one instance against the loaded groups and route
// tables; tablesComplete says whether the route table list is whole.
func ec2ExposureOf(ctx context.Context, clients *ServiceClients, r resource.Resource, groups map[string]ec2types.SecurityGroup, tables []resource.Resource, tablesComplete bool) ec2ExposureVerdict {
	inst, _ := assertStruct[ec2types.Instance](r.RawStruct)
	var all ec2Exposure
	var addresses, groupIDs []string
	groupUnread, routeUnread := false, ""
	var blockErr error
	for _, ifc := range ec2Interfaces(inst) {
		for _, fam := range []struct {
			ipv6  bool
			addrs []string
			dest  string
		}{{false, ifc.ipv4, "0.0.0.0/0"}, {true, ifc.ipv6, "::/0"}} {
			if len(fam.addrs) == 0 {
				continue
			}
			var e ec2Exposure
			for _, g := range ifc.groups {
				id := aws.ToString(g.GroupId)
				sg, known := groups[id]
				// A live instance's group cannot be absent from the account's
				// groups; missing from any list, the list is short or stale,
				// and says nothing about its rules.
				if !known {
					groupUnread = true
					continue
				}
				if !slices.Contains(groupIDs, id) {
					groupIDs = append(groupIDs, id)
				}
				e.add(sgFamilyExposure(sg, fam.ipv6))
			}
			if !e.exposed() {
				continue
			}
			routed, unread := ec2RoutedToInternet(aws.ToString(inst.VpcId), ifc.subnet, fam.dest, tables, tablesComplete)
			if routeUnread == "" || unread == checkInspectionEndpointRoute {
				routeUnread = unread
			}
			if !routed || blockErr != nil {
				continue
			}
			allowed, err := vpcIngressAllowed(ctx, clients, aws.ToString(inst.VpcId), ifc.subnet)
			if err != nil {
				blockErr = err
				continue
			}
			if !allowed {
				continue
			}
			all.add(e.wideOpen, strings.Join(e.ports, ", "))
			addresses = append(addresses, fam.addrs...)
		}
	}
	var v ec2ExposureVerdict
	var unread []error
	switch {
	case groupUnread:
		unread = append(unread, notInspected(checkListIncomplete("sg")))
	case routeUnread != "":
		unread = append(unread, notInspected(routeUnread))
	}
	if blockErr != nil {
		unread = append(unread, blockErr)
	}
	v.unread = errors.Join(unread...)
	if !all.exposed() {
		return v
	}
	portList := "all"
	if !all.wideOpen {
		sort.Slice(all.ports, func(i, j int) bool {
			a, _ := strconv.Atoi(all.ports[i])
			b, _ := strconv.Atoi(all.ports[j])
			return a < b
		})
		portList = strings.Join(all.ports, ", ")
	}
	sort.Strings(groupIDs)
	v.rows = []domain.DetailRow{
		{Label: "Public address", Value: strings.Join(addresses, ", "), Tier: "!"},
		{Label: "Security groups", Value: strings.Join(groupIDs, ", "), Tier: "!"},
		{Label: "Ports", Value: portList, Tier: "!"},
	}
	// A group admitting every protocol is a different statement from a list
	// of ports, so it carries its own code and its own sentence rather than a
	// list whose only member is the word "all".
	if all.wideOpen {
		v.code = ec2CodeInternetExposedAll
		return v
	}
	v.code, v.values = ec2CodeInternetExposed, []string{portList}
	return v
}

// ec2Exposure accumulates sgFamilyExposure verdicts across groups and
// interfaces: wide open when any is, else the union of their ports.
type ec2Exposure struct {
	wideOpen bool
	ports    []string
}

func (e *ec2Exposure) add(wideOpen bool, ports string) {
	e.wideOpen = e.wideOpen || wideOpen
	for p := range strings.SplitSeq(ports, ", ") {
		if p != "" && !slices.Contains(e.ports, p) {
			e.ports = append(e.ports, p)
		}
	}
}

func (e ec2Exposure) exposed() bool { return e.wideOpen || len(e.ports) > 0 }

// ec2Interface is one network interface's public addresses, security groups
// and subnet: AWS applies groups and routes per interface, not per instance.
type ec2Interface struct {
	subnet string
	groups []ec2types.GroupIdentifier
	ipv4   []string
	ipv6   []string
}

func (i ec2Interface) public() bool { return len(i.ipv4)+len(i.ipv6) > 0 }

// ec2Interfaces reads the instance's interfaces: each one's public IPv4
// addresses (the association of each of its private addresses, which is
// where an Elastic IP on a secondary interface lands) and its IPv6 addresses.
// The instance-level public address, IPv6 address, subnet and groups are the
// primary interface's (device index 0); they fill in whatever the reported
// interfaces leave out, and stand alone for an instance reported without any.
func ec2Interfaces(inst ec2types.Instance) []ec2Interface {
	out := make([]ec2Interface, 0, len(inst.NetworkInterfaces)+1)
	primary := 0
	for _, eni := range inst.NetworkInterfaces {
		i := ec2Interface{subnet: aws.ToString(eni.SubnetId), groups: eni.Groups}
		if eni.Association != nil {
			i.ipv4 = appendNew(i.ipv4, aws.ToString(eni.Association.PublicIp))
		}
		for _, p := range eni.PrivateIpAddresses {
			if p.Association != nil {
				i.ipv4 = appendNew(i.ipv4, aws.ToString(p.Association.PublicIp))
			}
		}
		for _, a := range eni.Ipv6Addresses {
			i.ipv6 = appendNew(i.ipv6, aws.ToString(a.Ipv6Address))
		}
		if eni.Attachment != nil && aws.ToInt32(eni.Attachment.DeviceIndex) == 0 {
			primary = len(out)
		}
		out = append(out, i)
	}
	if len(out) == 0 {
		out = append(out, ec2Interface{})
	}
	carried := func(addr string, v6 bool) bool {
		return slices.ContainsFunc(out, func(i ec2Interface) bool {
			if v6 {
				return slices.Contains(i.ipv6, addr)
			}
			return slices.Contains(i.ipv4, addr)
		})
	}
	p := &out[primary]
	if v4 := aws.ToString(inst.PublicIpAddress); !carried(v4, false) {
		p.ipv4 = appendNew(p.ipv4, v4)
	}
	if v6 := aws.ToString(inst.Ipv6Address); !carried(v6, true) {
		p.ipv6 = appendNew(p.ipv6, v6)
	}
	if p.subnet == "" {
		p.subnet = aws.ToString(inst.SubnetId)
	}
	if len(p.groups) == 0 {
		p.groups = inst.SecurityGroups
	}
	return out
}

// appendNew appends s to list unless it is empty or already there.
func appendNew(list []string, s string) []string {
	if s == "" || slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// checkInspectionEndpointRoute is what an instance records when its subnet
// sends a default route to a VPC endpoint: a Gateway Load Balancer endpoint
// in front of an inspection appliance, or a Network Firewall endpoint
// (docs.aws.amazon.com/elasticloadbalancing/latest/gateway/getting-started-cli.html#configure-routing-aws-cli,
// docs.aws.amazon.com/network-firewall/latest/developerguide/vpc-config-route-tables.html).
// The appliance's rules decide what reaches the instance, and neither the
// security groups nor the route tables say what they are. DescribeRouteTables
// reports the endpoint ID in the route's GatewayId
// (docs.aws.amazon.com/AWSEC2/latest/APIReference/API_Route.html). A gateway
// endpoint (S3, DynamoDB) carries a vpce- GatewayId too, on a prefix-list
// destination, so only the default route's target is read this way.
const checkInspectionEndpointRoute = "default route through an inspection endpoint"

// ec2RoutedToInternet reports whether subnet's route table sends dest (an
// address family's default route, "0.0.0.0/0" or "::/0") to an internet
// gateway. unread is "" when the loaded rtb list tells, and otherwise the
// check the route could not decide: the rtb list, or a default route to an
// inspection endpoint. subnetRouteTableIDs owns which table serves the
// subnet, falling back to the VPC's main table only on a complete list.
func ec2RoutedToInternet(vpc, subnet, dest string, tables []resource.Resource, complete bool) (routed bool, unread string) {
	unread = checkListIncomplete("rtb")
	ids := subnetRouteTableIDs(subnet, vpc, tables, complete)
	for _, row := range tables {
		if !slices.Contains(ids, row.ID) {
			continue
		}
		table, ok := assertStruct[ec2types.RouteTable](row.RawStruct)
		if !ok {
			continue
		}
		unread = ""
		for _, route := range table.Routes {
			to := aws.ToString(route.DestinationCidrBlock)
			if dest == "::/0" {
				to = aws.ToString(route.DestinationIpv6CidrBlock)
			}
			switch {
			case to != dest || route.State == ec2types.RouteStateBlackhole:
			case routeGatewayTarget(route, "igw") != "":
				return true, ""
			case strings.HasPrefix(aws.ToString(route.GatewayId), "vpce-"):
				return false, checkInspectionEndpointRoute
			}
		}
	}
	return false, unread
}
