// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// ecr_issue_enrichment.go — Wave 2 issue enrichment for the ecr resource type.
package aws

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ecr canonical FindingCodes.
const (
	ecrCodeVulnerabilities domain.FindingCode = "ecr.vulnerabilities"
	// ecrCodeHighVulnerabilities — highs but no critical. A separate code
	// because it is a separate severity, and a code declares one.
	ecrCodeHighVulnerabilities domain.FindingCode = "ecr.vulnerabilities-high"

	ecrCodePublicPolicy       domain.FindingCode = "ecr.public-policy"
	ecrCodeCrossAccountPolicy domain.FindingCode = "ecr.cross-account-policy"

	// ecrCodeNoLifecyclePolicy — GetLifecyclePolicy reports no policy.
	ecrCodeNoLifecyclePolicy domain.FindingCode = "ecr.no-lifecycle-policy"
)

// ecrPageSize is the largest page DescribeImages and DescribeImageScanFindings
// accept (maxResults 1-1000,
// https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_DescribeImages.html,
// https://docs.aws.amazon.com/AmazonECR/latest/APIReference/API_DescribeImageScanFindings.html).
const ecrPageSize = 1000

// ecrRegistryScan is one repository's answer from the registry scanning
// configuration: scan is the Scan column's word, rows the supporting rows of
// the scan-on-push-off finding (raise says it stands).
type ecrRegistryScan struct {
	scan  string
	raise bool
	rows  []domain.DetailRow
}

// ecrRegistryScanning answers CodeECRScanOnPushOff for every repository whose
// images are not scanned as they arrive. Once the registry has scanning
// rules, only the rules count. Under enhanced scanning "repositories matching
// the scan filters are scanned using enhanced scanning only. Any repositories
// that don't match a filter will have an Off scan frequency and won't be
// scanned" (Amazon ECR User Guide, "Considerations for enhanced scanning").
// Under basic scanning "any repositories that don't match a scan on push
// filter are set to the manual scan frequency" (Amazon ECR User Guide, "Scan
// images for OS vulnerabilities in Amazon ECR"). A repository's own
// ScanOnPush counts only in a basic registry with no rules.
//
// The registry configuration is one read for the whole list. A failed read
// leaves every repository not inspected, since the scan type and rules it
// would have named decide whether the repository's own setting counts. A
// client without the call reads basic scanning with no rule.
func ecrRegistryScanning(ctx context.Context, p SignalPass) (map[string]ecrRegistryScan, error) {
	if p.Clients.ECR == nil {
		return nil, nil
	}
	var scanning ecrtypes.RegistryScanningConfiguration
	if registryAPI, ok := p.Clients.ECR.(ECRGetRegistryScanningConfigurationAPI); ok {
		out, err := registryAPI.GetRegistryScanningConfiguration(ctx, &ecr.GetRegistryScanningConfigurationInput{})
		if err != nil {
			return nil, err
		}
		if out.ScanningConfiguration != nil {
			scanning = *out.ScanningConfiguration
		}
	}
	enhanced := scanning.ScanType == ecrtypes.ScanTypeEnhanced
	answers := make(map[string]ecrRegistryScan, len(p.Rows))
	for _, r := range p.Rows {
		repo, _ := assertStruct[ecrtypes.Repository](r.RawStruct)
		ownScanOnPush := repo.ImageScanningConfiguration != nil && repo.ImageScanningConfiguration.ScanOnPush
		a := ecrRegistryScan{scan: ecrScanOff}
		switch frequency := ecrRegistryScanFrequency(scanning.Rules, r.ID); {
		case frequency == ecrtypes.ScanFrequencyContinuousScan:
			a.scan = ecrScanContinuous
		case frequency != "":
			a.scan = ecrScanOnPush
		case enhanced:
			a.raise, a.rows = true, []domain.DetailRow{{Label: "Registry scanning", Value: "enhanced, no rule matches this repository", Tier: tierOf(CodeECRScanOnPushOff)}}
		case len(scanning.Rules) > 0:
			a.raise, a.rows = true, []domain.DetailRow{{Label: "Registry scanning", Value: "basic, no scan-on-push filter matches this repository", Tier: tierOf(CodeECRScanOnPushOff)}}
		case ownScanOnPush:
			a.scan = ecrScanOnPush
		default:
			a.raise = true
		}
		answers[r.ID] = a
	}
	return answers, nil
}

// The words the Scan column states for how a repository's images are
// scanned, as ecrRegistryScanning decides it.
const (
	ecrScanContinuous = "continuous"
	ecrScanOnPush     = "on push"
	ecrScanOff        = "off"
)

// ecrRegistryScanFrequency returns how the registry scanning rules scan the
// named repository as images arrive: CONTINUOUS_SCAN when a continuous rule's
// filter matches it, which ECR enforces over a scan-on-push one, else
// SCAN_ON_PUSH when a scan-on-push rule's does, else "". A MANUAL rule scans
// nothing on its own.
func ecrRegistryScanFrequency(rules []ecrtypes.RegistryScanningRule, repoName string) ecrtypes.ScanFrequency {
	var found ecrtypes.ScanFrequency
	for _, rule := range rules {
		if rule.ScanFrequency == ecrtypes.ScanFrequencyManual {
			continue
		}
		for _, f := range rule.RepositoryFilters {
			if ecrFilterMatches(aws.ToString(f.Filter), repoName) && found != ecrtypes.ScanFrequencyContinuousScan {
				found = rule.ScanFrequency
			}
		}
	}
	return found
}

// ecrFilterMatches applies a registry scanning filter to a repository name as
// ECR does: "a filter with no wildcard will match all repository names that
// contain the filter. A filter with a wildcard (*) matches on any repository
// name where the wildcard replaces zero or more characters in the repository
// name" (Amazon ECR User Guide, "Filters to choose which repositories are
// scanned").
func ecrFilterMatches(filter, repoName string) bool {
	if !strings.Contains(filter, "*") {
		return strings.Contains(repoName, filter)
	}
	return ebWildcard(filter, repoName)
}

// EnrichECRRepository runs ecrSignals.
//
// The vulnerability signal reads every DescribeImages page of each repository,
// picks the newest image by imagePushedAt — DescribeImages documents no order
// and cannot sort — and reads that image's scan results
// (ecrReadScanResults) for its CRITICAL and HIGH counts.
//
// Findings:
//   - Any CRITICAL in the newest image → "!" severity.
//   - Any HIGH (no CRITICAL) → "~" severity.
//
// fieldUpdates keys: "critical_vulns", "high_vulns", "images_scanned". A
// repository whose image list or scan results could not be read in full, or
// whose newest image's scan holds no findings to count (ecrScanUnread), gets
// no count and is marked not inspected: the newest image may be on a page
// nobody read, a scan may not have finished, and a partial count is neither
// the total nor a proven zero.
func EnrichECRRepository(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, ecrSignals...)
}

// ecrRepoName is the name a repository is read by: its own, or the row's ID.
func ecrRepoName(r resource.Resource) string { return cmp.Or(r.Name, r.ID) }

var ecrSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	&Signal[ecrRegistryScan]{
		Name:   "GetRegistryScanningConfiguration",
		Codes:  []domain.FindingCode{CodeECRScanOnPushOff},
		Fields: []string{"scanning"},
		Applies: func(_ SignalPass, r resource.Resource) bool {
			_, ok := assertStruct[ecrtypes.Repository](r.RawStruct)
			return ok
		},
		Account: ecrRegistryScanning,
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ecrRegistryScan) error {
			if a.scan == "" {
				return nil
			}
			out.FieldUpdates[r.ID] = map[string]string{"scanning": a.scan}
			if a.raise {
				setWave2Finding(out, r.ID, CodeECRScanOnPushOff, a.rows)
			}
			return nil
		},
	},
	&Signal[ecrImages]{
		Name:    "DescribeImages",
		Codes:   []domain.FindingCode{ecrCodeVulnerabilities, ecrCodeHighVulnerabilities},
		Fields:  []string{"critical_vulns", "high_vulns", "images_scanned"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ecrRepoName(r) != "" },
		Proves:  true,
		Read:    ecrNewestImage,
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ecrImages) error {
			if !a.read {
				return nil
			}
			latest := a.latest
			scannedCount := 0
			if latest != nil {
				scannedCount = 1
			}
			criticalTotal, highTotal := ecrSevereCounts(latest)
			count := func(n int32) string {
				if a.open != nil {
					return resource.FormatTruncated(int(n))
				}
				return resource.FormatExact(int(n))
			}
			out.FieldUpdates[r.ID] = map[string]string{
				"critical_vulns": count(criticalTotal),
				"high_vulns":     count(highTotal),
				"images_scanned": strconv.Itoa(scannedCount),
			}
			if criticalTotal == 0 && highTotal == 0 {
				return nil
			}
			var rows []domain.DetailRow
			if criticalTotal > 0 {
				rows = append(rows, domain.DetailRow{
					Label: "Critical",
					Value: count(criticalTotal) + " critical findings in the newest image",
					Tier:  "!",
				})
			}
			if highTotal > 0 {
				rows = append(rows, domain.DetailRow{
					Label: "High",
					Value: count(highTotal) + " high findings in the newest image",
					Tier:  "~",
				})
			}
			// A repository with a critical is a different signal from one
			// with highs alone, and a code declares one severity.
			if criticalTotal > 0 {
				setWave2Finding(out, r.ID, ecrCodeVulnerabilities, rows, count(criticalTotal), count(highTotal))
				return a.open
			}
			setWave2Finding(out, r.ID, ecrCodeHighVulnerabilities, rows, count(highTotal))
			return a.open
		},
	},
	&Signal[ecrPolicy]{
		Name:    "repository policy",
		Codes:   []domain.FindingCode{ecrCodePublicPolicy, ecrCodeCrossAccountPolicy},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ecrRepoName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (ecrPolicy, error) {
			policyAPI, ok := p.Clients.ECR.(ECRGetRepositoryPolicyAPI)
			if !ok {
				return ecrPolicy{}, nil
			}
			policy, found, err := ecrRepositoryPolicy(ctx, policyAPI, ecrRepoName(r))
			return ecrPolicy{text: policy, found: found, ownAccount: accountIDFromClients(ctx, p.Clients, p.Clients.IdentityStore())}, err
		},
		// A repository nobody could read is unknown, not clean: the row
		// renders "?" rather than claiming it is private.
		Judge: func(out *IssueEnricherResult, r resource.Resource, a ecrPolicy) error {
			if a.found {
				readPolicy("ecr", a.text, a.ownAccount, r.Fields["arn"]).raise(out, r.ID)
			}
			return nil
		},
	},
	&Signal[bool]{
		Name:    "lifecycle policy",
		Codes:   []domain.FindingCode{ecrCodeNoLifecyclePolicy},
		Applies: func(_ SignalPass, r resource.Resource) bool { return ecrRepoName(r) != "" },
		Read: func(ctx context.Context, p SignalPass, r resource.Resource) (bool, error) {
			return ecrLifecyclePolicyMissing(ctx, p.Clients.ECR, ecrRepoName(r))
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, missing bool) error {
			if missing {
				setWave2Finding(out, r.ID, ecrCodeNoLifecyclePolicy, nil)
			}
			return nil
		},
	},
}

// ecrPolicy is a repository's resource policy as read, with the account it is
// judged against.
type ecrPolicy struct {
	text       string
	found      bool
	ownAccount string
}

// ecrImages is a repository's newest image, nil for a repository with no
// image; read is false when the client predates the calls. open is what left
// the newest image's counts a lower bound.
type ecrImages struct {
	latest *ecrtypes.ImageDetail
	read   bool
	open   error
}

// ecrSevereCounts is the critical and the high findings an image's scan
// counted; none for an image with no summary.
func ecrSevereCounts(img *ecrtypes.ImageDetail) (critical, high int32) {
	if img == nil || img.ImageScanFindingsSummary == nil {
		return 0, 0
	}
	counts := img.ImageScanFindingsSummary.FindingSeverityCounts
	return counts[string(ecrtypes.FindingSeverityCritical)], counts[string(ecrtypes.FindingSeverityHigh)]
}

// ecrNewestImage reads every DescribeImages page of the repository and the
// scan results of its newest image. A client that predates the calls reads no
// count and no mark. An image list that stopped short, whose newest image may
// be one nobody read, or a newest image with no findings to count, leaves the
// repository not inspected; so does a scan read that stopped short, beside the
// critical and high findings it counted.
func ecrNewestImage(ctx context.Context, p SignalPass, r resource.Resource) (ecrImages, error) {
	if p.Clients.ECR == nil {
		return ecrImages{}, nil
	}
	describeAPI, ok := p.Clients.ECR.(ECRDescribeImagesAPI)
	if !ok {
		return ecrImages{}, nil
	}
	scanAPI, _ := p.Clients.ECR.(ECRDescribeImageScanFindingsAPI)
	repoName := ecrRepoName(r)
	images, imagesComplete, imagesErr := ecrImagesNewestFirst(ctx, describeAPI, repoName)
	var latest *ecrtypes.ImageDetail
	if len(images) > 0 {
		latest = &images[0]
	}
	scanComplete := true
	var scanErr error
	if imagesComplete && latest != nil {
		scanComplete, scanErr = ecrReadScanResults(ctx, scanAPI, repoName, latest)
	}
	switch {
	case imagesErr != nil:
		return ecrImages{}, goneIfNotFound(imagesErr)
	case !imagesComplete:
		return ecrImages{}, errPageCap
	case walkErr(scanComplete, scanErr) != nil:
		if critical, high := ecrSevereCounts(latest); critical+high == 0 {
			return ecrImages{}, walkErr(scanComplete, scanErr)
		}
		return ecrImages{latest: latest, read: true, open: walkErr(scanComplete, scanErr)}, nil
	case latest != nil && latest.ImageScanFindingsSummary == nil && scanAPI == nil:
		return ecrImages{}, nil
	case latest != nil && ecrScanUnread(*latest) != "":
		return ecrImages{}, notInspected(ecrScanUnread(*latest))
	}
	return ecrImages{latest: latest, read: true}, nil
}

// ecrRepositoryPolicy reads a repository's resource policy. A repository with
// no policy at all is a definite answer — the default, and the safe one — so
// it reports no policy and no failure. Anything else that stops the read
// leaves the repository unknown.
func ecrRepositoryPolicy(ctx context.Context, api ECRGetRepositoryPolicyAPI, repoName string) (policy string, found bool, err error) {
	out, err := api.GetRepositoryPolicy(ctx, &ecr.GetRepositoryPolicyInput{RepositoryName: aws.String(repoName)})
	if err != nil {
		if _, notFound := errors.AsType[*ecrtypes.RepositoryPolicyNotFoundException](err); notFound {
			return "", false, nil
		}
		return "", false, err
	}
	if out == nil {
		return "", true, nil
	}
	return aws.ToString(out.PolicyText), true, nil
}

// ecrLifecyclePolicyMissing reports whether the repository keeps images
// forever. Here the NotFound answer IS the finding, which is why it is read
// through its own standalone interface rather than the aggregate: a client
// that predates the call degrades to "nothing to say" instead of reporting
// every repository as unpolicied.
//
// The read gives three answers and they stay apart: NotFound is the finding,
// success is the healthy case, and anything else — a denial, a transient
// failure — is a read that did not happen. The second return says so, and a
// repository nobody could read is not a repository with a policy.
func ecrLifecyclePolicyMissing(ctx context.Context, api ECRAPI, repoName string) (missing bool, err error) {
	lifecycleAPI, ok := api.(ECRGetLifecyclePolicyAPI)
	if !ok {
		return false, nil
	}
	_, err = lifecycleAPI.GetLifecyclePolicy(ctx, &ecr.GetLifecyclePolicyInput{RepositoryName: aws.String(repoName)})
	if err == nil {
		return false, nil
	}
	if _, notFound := errors.AsType[*ecrtypes.LifecyclePolicyNotFoundException](err); notFound {
		return true, nil
	}
	return false, err
}
