package unit_test

import (
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
	"github.com/k2m30/a9s/v3/core/session"
)

// A row check answered GetPublicAccessBlock on two buckets; one of them is
// gone from the row store when a sweep dispatched before the check lands
// with both buckets at the cap and no answered codes. The held bucket keeps
// the check's answer, and the gone one gets nothing back.
func TestCxr_StaleSweepKeepsSignalAnswersForHeldRowsOnly(t *testing.T) {
	const held, gone, signal = "acme-held-bucket", "acme-gone-bucket", "GetPublicAccessBlock"
	s := session.New()
	s.Profile, s.Region = cxrProfile, cxrRegion
	core := runtime.New(s, nil)
	core.ObserveRows("s3", rvRows("s3", held), &resource.PaginationMeta{}, session.OriginFetch, false)
	s.EnrichmentSignalAnswered["s3"] = map[string]session.SignalAnswer{
		held: {Signals: []string{signal}},
		gone: {Signals: []string{signal}},
	}
	capped := map[string][]string{signal: {awsclient.CheckCap}}

	var intents []runtime.UIIntent
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("a stale sweep with marks and no answered codes panicked: %v", r)
			}
		}()
		intents, _ = core.HandleEvent(messages.EnrichmentChecked{
			ResourceType: "s3",
			Marks:        map[string]map[string][]string{held: capped, gone: capped},
			TruncatedIDs: map[string]string{held: awsclient.CheckCap, gone: awsclient.CheckCap},
			Gen:          s.EnrichmentGen,
			TypeGen:      core.EnrichmentTypeGen("s3"),
		})
	}()

	if _, still := core.EnrichmentTruncatedIDs("s3")[held]; still {
		t.Errorf("%s is marked again; the row check answered it", held)
	}
	for _, in := range intents {
		pl, ok := in.(runtime.PatchResourceList)
		if !ok || pl.Enrichment == nil {
			continue
		}
		if fs, carried := pl.Enrichment.Findings[gone]; carried {
			t.Errorf("%s, which the row store no longer holds, comes back with %v", gone, fs)
		}
		if codes, carried := pl.Enrichment.Answered[gone]; carried {
			t.Errorf("%s, which the row store no longer holds, comes back answered for %v", gone, codes)
		}
	}
}
