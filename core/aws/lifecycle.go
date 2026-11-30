// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import (
	"cmp"
	"context"
	"slices"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

func enumValues[T interface {
	~string
	Values() []T
}]() []string {
	var zero T
	vs := zero.Values()
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = string(v)
	}
	return out
}

// stateValues spells SDK enum constants as the strings a state table
// declares.
func stateValues[T ~string](vs ...T) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = string(v)
	}
	return out
}

// LifecycleClassOf answers Normal for a type that declares no state table, so
// a caller holding a child kind or an untabled type needs no special case.
func LifecycleClassOf(shortName, status string) catalog.LifecycleClass {
	class, _ := catalog.LifecycleOf(shortName, status)
	return class
}

// rowLive reports whether r, a row of shortName, is in a live lifecycle
// class: a resource leaving or gone has no configuration left to read.
func rowLive(shortName string, r resource.Resource) bool {
	td, ok := catalog.StateTable(shortName)
	return !ok || catalog.RowLifecycle(td, r).Live()
}

// liveSource is check for a source row of shortName that is live; a row
// leaving or gone relates to no target through its configuration, so it
// answers none found without asking AWS.
func liveSource(shortName, target string, check resource.RelatedChecker) resource.RelatedChecker {
	return func(ctx context.Context, clients any, res resource.Resource, cache resource.ResourceCache) resource.RelatedCheckResult {
		if !rowLive(shortName, res) {
			return foundNone(target, "source not live")
		}
		return check(ctx, clients, res, cache)
	}
}

// StateFinding is the one Wave-1 emitter of a state finding. An empty slot
// takes the code's declared SlotDefault; with none declared, or no slots
// passed, the slot is AWS's word for raw. A value the table does not know is
// always shown as AWS reported it, whatever the caller passed.
func StateFinding(shortName, raw string, slots ...string) (domain.Finding, bool) {
	td, _ := catalog.StateTable(shortName)
	_, code := catalog.Lifecycle(td, raw)
	if code == "" {
		return domain.Finding{}, false
	}
	word := cmp.Or(domain.HumanizeStatusPhrase(raw), "no status")
	if len(slots) == 0 || code == td.UnknownState {
		slots = []string{word}
	}
	filled := make([]string, len(slots))
	for i, s := range slots {
		filled[i] = cmp.Or(s, catalog.SlotDefault(code), word)
	}
	return wave1Finding(code, filled...), true
}

// latestItemState is a parent's newest child item as the item kind's own
// table words it: the phrase the item's Status cell shows, "" for a normal
// value, and whether the item failed.
func latestItemState(childShort, raw string) (phrase string, failed bool) {
	f, _ := StateFinding(childShort, raw)
	return f.Phrase, LifecycleClassOf(childShort, raw) == catalog.LifecycleFailedLive
}

// setLatestItem writes a parent's newest-item cell with the item's own Status
// phrase, "" for an item in a normal state, and raises on the parent the
// finding of the item's class: failed (detailed by failedRows, called with
// the phrase), in flight (a status the table does not know included, which
// it classes transitional), or ended by hand. The parent's
// Status cell is then the item's phrase through the one finding rule.
func setLatestItem(result *IssueEnricherResult, key, field, childShort, raw string, item latestItem, failedRows func(phrase string) []domain.DetailRow) {
	phrase, _ := latestItemState(childShort, raw)
	result.FieldUpdates[key] = map[string]string{field: phrase}
	switch LifecycleClassOf(childShort, raw) {
	case catalog.LifecycleNormal:
	case catalog.LifecycleFailedLive:
		setWave2Finding(result, key, item.failed(), failedRows(phrase), phrase)
	case catalog.LifecycleTransitional:
		setWave2Finding(result, key, item.inFlight(), nil, phrase)
	default:
		setWave2Finding(result, key, item.ended(), nil, phrase)
	}
}

// appliesAny is catalog.Applies for a pass that reads one object for several
// codes, in the lifecycle the read itself reported: the read is worth making
// when any of them can stand. The types it serves declare no kind.
func appliesAny(shortName, raw string, codes ...domain.FindingCode) bool {
	class := LifecycleClassOf(shortName, raw)
	return slices.ContainsFunc(codes, func(c domain.FindingCode) bool { return catalog.Applies(shortName, c, class, raw, "") })
}

// rowAppliesAny is catalog.AppliesToRow for a per-row read that answers
// several codes: the read is made, and the row marked when it fails, only
// when one of them can stand on the row's lifecycle and kind.
func rowAppliesAny(shortName string, r resource.Resource, codes ...domain.FindingCode) bool {
	return slices.ContainsFunc(codes, func(c domain.FindingCode) bool { return catalog.AppliesToRow(shortName, c, r) })
}

// withState composes a row's state finding with its posture findings, for
// the emit door to keep the ones the row's lifecycle and kind allow. A
// posture finding of the state finding's own code is the state already
// stated.
func withState(shortName, raw string, posture []domain.Finding, slots ...string) []domain.Finding {
	state, ok := StateFinding(shortName, raw, slots...)
	if !ok {
		return posture
	}
	out := []domain.Finding{state}
	for _, f := range posture {
		if f.Code != state.Code {
			out = append(out, f)
		}
	}
	return out
}
