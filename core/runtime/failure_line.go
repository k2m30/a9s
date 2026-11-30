// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package runtime

// failure_line.go — one voice for a failed call. Every sentence a failure is
// announced with is built here, so a partial result, a region gap and a
// connect failure cannot read as three different kinds of event.

import (
	"strings"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
)

// The subjects a failure line names a9s's own work by, in the words the
// release notes use for it.
const (
	subjectBackgroundCheck = "background check of"
	subjectRelatedPanel    = "related panel"
)

// failureLine is the sentence a failed call gets: what it was about, then the
// cause read from the error's class and fields, with the region named when the
// class is about the region.
func failureLine(subject string, err error, region string) string {
	// An enricher that runs two passes joins their aggregates, and errors.Join
	// writes a newline between them. This is one line — a flash, a status bar,
	// a log entry — so the passes are separated the way causes are.
	cause := strings.ReplaceAll(awsclient.CauseInRegion(err, region), "\n", "; ")
	// Three callers build the subject as a prefix plus a resource type, a
	// detail enrichment the resource id after it, and the type can be empty:
	// an unregistered fetch, a detail enrichment whose event carries none, a
	// related result with no target. Joining the words drops the space an
	// empty part leaves.
	if subject = strings.Join(strings.Fields(subject), " "); subject == "" {
		return cause
	}
	// A partial-batch cause is labelled with the resource type by the fetcher
	// that built it, and the subject the handler passes names that same type
	// after its own words: "availability ec2: ec2: DescribeInstances failed
	// for ...". The type is said once, by the subject.
	for _, word := range strings.Fields(subject)[1:] {
		if after, found := strings.CutPrefix(cause, word+":"); found {
			return subject + ": " + strings.TrimSpace(after)
		}
	}
	if strings.HasPrefix(cause, subject+":") {
		return cause
	}
	return subject + ": " + cause
}

// softFailure reports whether a failed per-type call belongs in the `!` error
// log rather than in a blocking banner: rows already on screen say what the
// list is honestly showing, and a region gap is a fact about the account the
// operator cannot act on here.
func softFailure(err error, hasRows bool) bool {
	return hasRows || awsclient.ErrClass(err) == awsclient.ClassRegionUnavailable
}
