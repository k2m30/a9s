// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
)

// latestItem is a parent's findings about its newest child item, named by
// their common code prefix ("cb.latest-build"): one per lifecycle class of
// the item that is not normal. setLatestItem raises them.
type latestItem string

func (l latestItem) failed() domain.FindingCode   { return domain.FindingCode(l + "-failed") }
func (l latestItem) inFlight() domain.FindingCode { return domain.FindingCode(l + "-in-flight") }
func (l latestItem) ended() domain.FindingCode    { return domain.FindingCode(l + "-ended") }

func (l latestItem) codes() []domain.FindingCode {
	return []domain.FindingCode{l.failed(), l.inFlight(), l.ended()}
}

// defs are the parent's declarations of the item's classes besides failed,
// which each parent words itself. A grey finding carries no detail sentence,
// since no surface that shows one renders grey. The phrase is the item's own Status phrase
// and the severity the one its class carries in the item kind's table, so
// the parent reads and colours like its newest item: in flight or
// unrecognised in yellow, ended by hand in grey. noun names the item.
func (l latestItem) defs(noun string) []catalog.FindingDef {
	return []catalog.FindingDef{
		{Code: l.inFlight(), Phrase: "<status>", Severity: domain.SevWarn, Source: "wave2", Detail: "The newest " + noun + " is still running, or reports a status a9s does not recognise, so its outcome is not known and whatever it will produce does not exist yet. Wait for it to finish, or open it in the AWS console, before relying on its output."},
		{Code: l.ended(), Phrase: "<stopped status>", Severity: domain.SevDim, Source: "wave2"},
	}
}
