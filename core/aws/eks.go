// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// FetchEKSClustersPage fetches a single page of EKS clusters using the registered
// paginated fetcher pattern. For each cluster name returned by ListClusters,
// DescribeCluster is called. Per-item describe failures are aggregated into a
// composite error returned alongside partial results.
func FetchEKSClustersPage(ctx context.Context, c *ServiceClients, continuationToken string) (resource.FetchResult, error) {
	input := &eks.ListClustersInput{
		MaxResults: aws.Int32(DefaultPageSize),
	}
	if continuationToken != "" {
		input.NextToken = aws.String(continuationToken)
	}

	listOutput, err := c.EKS.ListClusters(ctx, input)
	if err != nil {
		return resource.FetchResult{}, fmt.Errorf("listing EKS clusters: %w", err)
	}

	var resources []resource.Resource
	var tally describeTally
	for _, name := range listOutput.Clusters {
		rows := tally.one("DescribeCluster", name, name, func() (*resource.Resource, error) {
			out, err := c.EKS.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: aws.String(name)})
			if err != nil {
				return nil, err
			}
			if out.Cluster == nil {
				return nil, UnusableAnswerErr{Call: "DescribeCluster", Field: "cluster"}
			}
			r := buildEKSResource(name, out.Cluster)
			return &r, nil
		}, func(err error) resource.Resource { return degradedRow(name, err) })
		resources = append(resources, rows...)
	}

	isTruncated := listOutput.NextToken != nil
	var nextToken string
	if listOutput.NextToken != nil {
		nextToken = *listOutput.NextToken
	}

	return resource.FetchResult{
		Resources: resources,
		Pagination: &resource.PaginationMeta{
			IsTruncated: isTruncated,
			NextToken:   nextToken,
			PageSize:    len(resources),
			TotalHint:   -1,
		},
	}, tally.err("eks: DescribeCluster")
}

// buildEKSResource constructs a Resource from a cluster name and EKS Cluster struct.
func buildEKSResource(name string, cluster *ekstypes.Cluster) resource.Resource {
	clusterName := ""
	if cluster.Name != nil {
		clusterName = *cluster.Name
	}

	version := ""
	if cluster.Version != nil {
		version = *cluster.Version
	}

	status := string(cluster.Status)

	endpoint := ""
	if cluster.Endpoint != nil {
		endpoint = *cluster.Endpoint
	}

	platformVersion := ""
	if cluster.PlatformVersion != nil {
		platformVersion = *cluster.PlatformVersion
	}

	// Wave 2: health.issues[] — populated by DescribeCluster (called per cluster in fetcher).
	healthIssuesCount := 0
	var issueCodes []string
	if cluster.Health != nil {
		for _, issue := range cluster.Health.Issues {
			healthIssuesCount++
			issueCodes = append(issueCodes, domain.HumanizeStatusPhrase(string(issue.Code)))
		}
	}

	subnetIDs := ""
	if cluster.ResourcesVpcConfig != nil {
		subnetIDs = strings.Join(cluster.ResourcesVpcConfig.SubnetIds, ",")
	}

	posture := eksPostureOf(cluster)

	r := resource.Resource{
		ID:   name,
		Name: clusterName,
		Fields: map[string]string{
			"cluster_name":          clusterName,
			"version":               version,
			"status":                status,
			"endpoint":              endpoint,
			"platform_version":      platformVersion,
			"arn":                   aws.ToString(cluster.Arn),
			"health_issues_count":   strconv.Itoa(healthIssuesCount),
			"health_issues":         strings.Join(issueCodes, ", "),
			"subnet_ids":            subnetIDs,
			"public_endpoint":       posture.PublicEndpoint,
			"control_plane_logging": posture.ControlPlaneLogging,
			"secrets_encryption":    posture.SecretsEncryption,
		},
		RawStruct: cluster,
	}

	findings, issueRows := eksClusterFindings(status, healthIssuesCount, issueCodes, version, posture)
	r = withWave1(r, findings...)
	if len(r.Findings) > 0 {
		// The rows belong to whichever finding built them — the failed state
		// folds them in, an active cluster leaves them on the health-issue
		// finding, and both put that finding first.
		addWave1Rows(&r, r.Findings[0].Code, issueRows...)
	}
	addEKSPostureRows(&r, cluster)
	return r
}

// eksControlPlaneLogTypes is the full set AWS emits. "Complete" means all
// five; anything less leaves a gap in the record of an incident.
var eksControlPlaneLogTypes = []ekstypes.LogType{ //nolint:gochecknoglobals // static SDK enum set
	ekstypes.LogTypeApi, ekstypes.LogTypeAudit, ekstypes.LogTypeAuthenticator,
	ekstypes.LogTypeControllerManager, ekstypes.LogTypeScheduler,
}

// eksCatalogue is what AWS says about every Kubernetes minor, keyed by
// version; complete is false when the walk stopped at its page limit, so a
// version it does not list may be on a page nobody read.
type eksCatalogue struct {
	versions map[string]ekstypes.ClusterVersionInformation
	complete bool
}

// eksVersionCatalogue reads the catalogue once for the pass: the support state
// belongs to the version, not to the cluster, so a per-cluster lookup would
// ask the same question N times. A client that does not serve the call
// answers nil, which no verdict reads as a support state.
func eksVersionCatalogue(ctx context.Context, api EKSAPI) (eksCatalogue, error) {
	versionsAPI, ok := api.(EKSDescribeClusterVersionsAPI)
	if !ok {
		return eksCatalogue{}, nil
	}
	// DescribeClusterVersions pages by NextToken
	// (https://docs.aws.amazon.com/eks/latest/APIReference/API_DescribeClusterVersions.html).
	versions, complete, err := PageAll(ctx, PerParentPageCap, func(ctx context.Context, token *string) ([]ekstypes.ClusterVersionInformation, *string, error) {
		out, err := versionsAPI.DescribeClusterVersions(ctx, &eks.DescribeClusterVersionsInput{IncludeAll: aws.Bool(true), NextToken: token})
		if err != nil {
			return nil, nil, err
		}
		return out.ClusterVersions, out.NextToken, nil
	})
	if err != nil {
		return eksCatalogue{}, err
	}
	catalogue := eksCatalogue{versions: make(map[string]ekstypes.ClusterVersionInformation, len(versions)), complete: complete}
	for _, v := range versions {
		if key := aws.ToString(v.ClusterVersion); key != "" && v.VersionStatus != "" {
			catalogue.versions[key] = v
		}
	}
	return catalogue, nil
}

// EnrichEKSVersionSupport runs eksSignals: the support verdict of every
// cluster, from one DescribeClusterVersions catalogue for the pass. A version
// listed as ended raises the finding; one the catalogue does not list reads
// checkVersionUnlisted, one past the catalogue's page limit the page limit,
// and a refused read names the call.
func EnrichEKSVersionSupport(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, eksSignals...)
}

var eksSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[eksCatalogue]{
		Name:   "DescribeClusterVersions",
		Codes:  []domain.FindingCode{CodeEKSVersionUnsupported},
		Fields: []string{"version_support"},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			return r.Fields["version"] != "" && rowAppliesAny("eks", r, CodeEKSVersionUnsupported)
		},
		Account: func(ctx context.Context, p SignalPass) (map[string]eksCatalogue, error) {
			var api EKSAPI
			if p.Clients != nil {
				api = p.Clients.EKS
			}
			catalogue, err := eksVersionCatalogue(ctx, api)
			if err != nil {
				return nil, err
			}
			answers := make(map[string]eksCatalogue, len(p.Rows))
			for _, r := range p.Rows {
				answers[r.ID] = catalogue
			}
			return answers, nil
		},
		Judge: judgeEKSVersion,
	},
}

func judgeEKSVersion(out *IssueEnricherResult, r resource.Resource, c eksCatalogue) error {
	version := r.Fields["version"]
	switch versionSupportIn(c.versions, nil, version, eksVersionEnded) {
	case versionUnread:
		return notInspected("DescribeClusterVersions")
	case versionUnlisted:
		if !c.complete {
			return errPageCap
		}
		return notInspected(checkVersionUnlisted)
	case versionSupported:
		out.FieldUpdates[r.ID] = map[string]string{"version_support": eksSupportStandard}
		return nil
	}
	out.FieldUpdates[r.ID] = map[string]string{"version_support": eksSupportEnded}
	info := c.versions[version]
	support := eksSupportWords(info.VersionStatus)
	if info.EndOfStandardSupportDate != nil {
		support += ", standard support ended " + info.EndOfStandardSupportDate.Format("2006-01-02")
	}
	setWave2Finding(out, r.ID, CodeEKSVersionUnsupported, []domain.DetailRow{{Label: "Support", Value: support, Tier: tierOf(CodeEKSVersionUnsupported)}}, version)
	return nil
}

func eksVersionEnded(info ekstypes.ClusterVersionInformation) bool {
	return info.VersionStatus != ekstypes.VersionStatusStandardSupport
}

// eksSupportWords renders a version status as the words AWS uses in its own
// console: EXTENDED_SUPPORT reads "extended support". The input is always
// VersionStatus, never the deprecated lowercase Status, which AWS leaves empty
// — a reader that consults it flags nothing and says nothing about why.
func eksSupportWords(status ekstypes.VersionStatus) string {
	return strings.ToLower(strings.ReplaceAll(string(status), "_", " "))
}

// The closed vocabulary of the four posture words. eksPostureFindings matches
// these and nothing else, so a token the fetcher never wrote — a stale cache, a
// hand-built row, a later spelling — reports nothing rather than reading as the
// bad value.
const (
	eksEndpointPrivate    = "no"
	eksEndpointRestricted = "restricted"
	eksEndpointOpen       = "open"

	eksLoggingComplete   = "complete"
	eksLoggingIncomplete = "incomplete"

	eksSecretsKMS  = "kms"
	eksSecretsNone = "none"

	eksSupportStandard = "standard"
	eksSupportEnded    = "out of standard support"
)

// eksPosture is the three config verdicts, each a word the fetcher derives
// from the DescribeCluster struct and writes into Fields so the classifier can
// read back what the fetcher decided instead of deciding again.
type eksPosture struct {
	PublicEndpoint      string // no | restricted | open
	ControlPlaneLogging string // complete | incomplete
	SecretsEncryption   string // kms | none
}

func eksPostureOf(cluster *ekstypes.Cluster) eksPosture {
	p := eksPosture{
		PublicEndpoint:      eksEndpointPrivate,
		ControlPlaneLogging: eksLoggingComplete,
		SecretsEncryption:   eksSecretsNone,
	}

	if vpc := cluster.ResourcesVpcConfig; vpc != nil && vpc.EndpointPublicAccess {
		// AWS defaults PublicAccessCidrs to 0.0.0.0/0 and omits it when it was
		// never narrowed, so an empty list on a public endpoint is the open
		// case rather than the unknown one.
		p.PublicEndpoint = eksEndpointRestricted
		if len(vpc.PublicAccessCidrs) == 0 || CIDROpenToEveryone(vpc.PublicAccessCidrs) {
			p.PublicEndpoint = eksEndpointOpen
		}
	}

	if len(eksMissingLogTypes(cluster)) > 0 {
		p.ControlPlaneLogging = eksLoggingIncomplete
	}

	for _, ec := range cluster.EncryptionConfig {
		// Resources is the only field that says WHICH resources a key covers,
		// and "covers secrets specifically" is the condition being reported.
		// The SDK marks it deprecated because EKS encrypts API data by
		// default, but it is still what DescribeCluster returns and still what
		// distinguishes a cluster with its own key from one without.
		//nolint:staticcheck // SA1019: no replacement field carries this fact
		if slices.Contains(ec.Resources, "secrets") {
			p.SecretsEncryption = eksSecretsKMS
		}
	}
	return p
}

// eksEncryptsByDefault reports whether this Kubernetes version envelope-encrypts
// API data with an AWS-owned key without being asked. AWS turned that on for
// 1.28 and every version after it.
//
// An unparseable or absent version reads as false: the finding then fires,
// which is the safe direction for a security signal. A patch
// component is ignored and a major above 1 is ahead of the change, so neither
// shape reads as a version that leaves secrets unencrypted.
func eksEncryptsByDefault(version string) bool {
	majorStr, rest, ok := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorStr)
	if !ok || err != nil {
		return false
	}
	if major != 1 {
		return major > 1
	}
	minorStr, _, _ := strings.Cut(rest, ".")
	minor, err := strconv.Atoi(minorStr)
	return err == nil && minor >= eksDefaultEnvelopeEncryptionMinor
}

// eksDefaultEnvelopeEncryptionMinor is the 1.x minor from which AWS supplies
// envelope encryption itself.
const eksDefaultEnvelopeEncryptionMinor = 28

// eksMissingLogTypes returns the control-plane log types not being sent. A
// LogSetup entry that lists a type with Enabled=false does not enable it, and
// the five may arrive spread across several enabled entries, so this is the
// complement of the union of the enabled ones.
func eksMissingLogTypes(cluster *ekstypes.Cluster) []string {
	enabled := make(map[ekstypes.LogType]bool, len(eksControlPlaneLogTypes))
	if cluster.Logging != nil {
		for _, setup := range cluster.Logging.ClusterLogging {
			if !aws.ToBool(setup.Enabled) {
				continue
			}
			for _, lt := range setup.Types {
				enabled[lt] = true
			}
		}
	}
	var missing []string
	for _, lt := range eksControlPlaneLogTypes {
		if !enabled[lt] {
			missing = append(missing, string(lt))
		}
	}
	return missing
}

// eksPostureFindings decides the three posture findings from the words alone. An
// absent word is unknown rather than bad — the fetcher always writes all three,
// so a missing one means a row built outside it.
func eksPostureFindings(version string, p eksPosture) []domain.Finding {
	var findings []domain.Finding
	switch p.PublicEndpoint {
	case eksEndpointOpen:
		findings = append(findings, wave1Finding(CodeEKSPublicEndpoint))
	case eksEndpointRestricted:
		findings = append(findings, wave1Finding(CodeEKSPublicEndpointRestricted))
	}
	if p.ControlPlaneLogging == eksLoggingIncomplete {
		findings = append(findings, wave1Finding(CodeEKSControlPlaneLoggingOff))
	}
	// From 1.28 AWS envelope-encrypts Kubernetes API data with an AWS-owned
	// key on every cluster, so an empty EncryptionConfig there means no
	// CUSTOMER-managed key rather than no encryption. Below 1.28 it does mean
	// the secrets are stored with etcd's own protection alone.
	if p.SecretsEncryption == eksSecretsNone && !eksEncryptsByDefault(version) {
		findings = append(findings, wave1Finding(CodeEKSSecretsNotKMS))
	}
	return findings
}

// addEKSPostureRows attaches the supporting rows for whichever posture
// findings fired. They name the CIDR list and the missing log types, neither
// of which Fields carries — a detail row is the fetcher's alone, and only the
// colour has to survive a stripped row.
func addEKSPostureRows(r *resource.Resource, cluster *ekstypes.Cluster) {
	for _, code := range []domain.FindingCode{CodeEKSPublicEndpoint, CodeEKSPublicEndpointRestricted} {
		if !hasFinding(r.Findings, code) {
			continue
		}
		ranges := "0.0.0.0/0"
		if vpc := cluster.ResourcesVpcConfig; vpc != nil && len(vpc.PublicAccessCidrs) > 0 {
			ranges = strings.Join(vpc.PublicAccessCidrs, ", ")
		}
		addWave1Rows(r, code, domain.DetailRow{Label: "Reachable from", Value: ranges, Tier: tierOf(code)})
	}
	if hasFinding(r.Findings, CodeEKSControlPlaneLoggingOff) {
		addWave1Rows(r, CodeEKSControlPlaneLoggingOff, domain.DetailRow{
			Label: "Not being sent", Value: strings.Join(eksMissingLogTypes(cluster), ", "), Tier: "~",
		})
	}
}

func eksClusterFindings(status string, healthIssuesCount int, issueCodes []string, version string, p eksPosture) ([]domain.Finding, []domain.DetailRow) {
	var posture []domain.Finding
	if healthIssuesCount > 0 {
		posture = append(posture, wave1Finding(CodeEKSHealthIssue))
	}
	findings := withState("eks", status, append(posture, eksPostureFindings(version, p)...))
	return findings, healthIssueRows(findings, issueCodes, CodeEKSStateFailed, CodeEKSHealthIssue)
}
