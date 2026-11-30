// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

// cb_issue_enrichment.go — Wave 2 issue enrichment for the cb resource type.
package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	cbtypes "github.com/aws/aws-sdk-go-v2/service/codebuild/types"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// cb canonical FindingCodes.
const (
	cbCodeLatestBuildFailed domain.FindingCode = "cb.latest-build-failed"
)

// EnrichCodeBuildStatus runs cbSignals: it judges each project by its newest
// build, AWS lists a project's build IDs in descending build number by default.
func EnrichCodeBuildStatus(ctx context.Context, clients *ServiceClients, resources []resource.Resource, cache resource.ResourceCache) (IssueEnricherResult, error) {
	return runSignals(ctx, clients, resources, cache, cbSignals...)
}

// cbBuild is a project's newest build. gone: the list named a build the
// describe does not find. err: the project's list call failed.
type cbBuild struct {
	build *cbtypes.Build
	gone  bool
	err   error
}

// cbNewestBuildID is the id of the project's newest build, "" for a project
// with none, read once per pass for both signals.
func cbNewestBuildID(ctx context.Context, p SignalPass, r resource.Resource) (string, error) {
	return passOnce(p, "cb/newest/"+r.ID, func() (string, error) {
		if p.Clients.CodeBuild == nil {
			return "", nil
		}
		// Descending is already the default, and setting the sort order at
		// all is an error once a project has more than 100 builds — exactly
		// the busy projects whose latest build matters most.
		list, err := firstPage(func() (*codebuild.ListBuildsForProjectOutput, error) {
			return p.Clients.CodeBuild.ListBuildsForProject(ctx, &codebuild.ListBuildsForProjectInput{
				ProjectName: aws.String(r.ID),
			})
		})
		if err != nil {
			return "", err
		}
		// no finding: a project with no build yet has no newest build to
		// judge, and nothing failed.
		if len(list.Ids) == 0 {
			return "", nil
		}
		return list.Ids[0], nil
	})
}

var cbSignals = []signal{ //nolint:gochecknoglobals // static declaration, read by the catalog literal
	// A project's newest build id is one list call per project; the builds
	// are then described a batch at a time.
	&Signal[string]{
		Name:    "ListBuildsForProject",
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.ID != "" },
		Read:    cbNewestBuildID,
		Judge:   func(*IssueEnricherResult, resource.Resource, string) error { return nil },
	},
	&Signal[cbBuild]{
		Name:    "BatchGetBuilds",
		Codes:   []domain.FindingCode{cbCodeLatestBuildFailed},
		Fields:  []string{"last_build"},
		Applies: func(_ SignalPass, r resource.Resource) bool { return r.ID != "" },
		// BatchGetBuilds names up to 100 builds per call.
		Batch:     100,
		AfterRows: true,
		Account: func(ctx context.Context, p SignalPass) (map[string]cbBuild, error) {
			if p.Clients.CodeBuild == nil {
				return nil, nil
			}
			answers := make(map[string]cbBuild, len(p.Rows))
			projectOf := map[string]string{}
			var ids []string
			for _, r := range p.Rows {
				id, err := cbNewestBuildID(ctx, p, r)
				switch {
				case err != nil:
					answers[r.ID] = cbBuild{err: err}
				case id == "":
					answers[r.ID] = cbBuild{}
				default:
					projectOf[id] = r.ID
					ids = append(ids, id)
				}
			}
			if len(ids) == 0 {
				return answers, nil
			}
			builds, err := p.Clients.CodeBuild.BatchGetBuilds(ctx, &codebuild.BatchGetBuildsInput{Ids: ids})
			if err != nil {
				return answers, err
			}
			// A build the answer left out (BuildsNotFound) was deleted after
			// the list call: not inspected, and nothing failed.
			for _, project := range projectOf {
				answers[project] = cbBuild{gone: true}
			}
			for _, b := range builds.Builds {
				if project, ok := projectOf[aws.ToString(b.Id)]; ok {
					answers[project] = cbBuild{build: &b}
				}
			}
			return answers, nil
		},
		Judge: func(out *IssueEnricherResult, r resource.Resource, a cbBuild) error {
			if a.err != nil {
				return a.err
			}
			if a.gone {
				return notInspected("BatchGetBuilds")
			}
			if a.build == nil {
				return nil
			}
			b := *a.build
			setLatestItem(out, r.ID, "last_build", "cb_builds", string(b.BuildStatus), cbCodeLatestBuildFailed, func(phrase string) []domain.DetailRow {
				rows := []domain.DetailRow{
					{Label: "Status", Value: phrase, Tier: "!"},
				}
				if b.EndTime != nil {
					rows = append(rows, domain.DetailRow{Label: "Ended", Value: b.EndTime.UTC().Format(domain.TimeLayout)})
				}
				if !b.BuildComplete {
					if b.CurrentPhase != nil && *b.CurrentPhase != "" {
						rows = append(rows, domain.DetailRow{Label: "Current Phase", Value: cbPhaseWords(*b.CurrentPhase), Tier: "~"})
					}
					return rows
				}
				for i := len(b.Phases) - 1; i >= 0; i-- {
					ph := b.Phases[i]
					// A phase reports the build's StatusType, so the phase
					// that ended a failed build is the newest one that failed.
					if _, phaseFailed := latestItemState("cb_builds", string(ph.PhaseStatus)); phaseFailed {
						rows = append(rows, domain.DetailRow{Label: "Phase", Value: cbPhaseWords(string(ph.PhaseType)), Tier: "!"})
						break
					}
				}
				return rows
			})
			return nil
		},
	},
}

// cbPhaseWords words a CodeBuild phase name for a detail row.
// HumanizeStatusPhrase splits the underscored names ("DOWNLOAD_SOURCE") but
// returns a single all-caps word ("COMPLETED") untouched, so lowercase what
// it hands back.
func cbPhaseWords(phase string) string {
	return strings.ToLower(domain.HumanizeStatusPhrase(phase))
}
