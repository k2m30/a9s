// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package app

import (
	"github.com/k2m30/a9s/v3/core/costs"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/runtime"
)

// rotationRule is what a profile or region switch does to one screen kind.
type rotationRule int

const (
	// rotationKeep: the screen holds no data read under a pair.
	rotationKeep rotationRule = iota
	// rotationDrop: the screen shows one resource read under the old pair.
	rotationDrop
	// rotationReread: the screen is emptied now and read again under the new
	// pair once it connects (rereadTasksLocked).
	rotationReread
)

// rotationRules is the one table of what a pair rotation does to each screen
// kind. A ScreenID missing from it is dropped: a screen nobody classified is
// not trusted to hold no old-pair data.
var rotationRules = map[runtime.ScreenID]rotationRule{
	runtime.ScreenMenu:            rotationKeep,
	runtime.ScreenHelp:            rotationKeep,
	runtime.ScreenTheme:           rotationKeep,
	runtime.ScreenRegion:          rotationKeep,
	runtime.ScreenProfileSelector: rotationKeep,
	runtime.ScreenErrorLog:        rotationKeep,
	runtime.ScreenIdentity:        rotationKeep,
	runtime.ScreenDetail:          rotationDrop,
	runtime.ScreenYAML:            rotationDrop,
	runtime.ScreenJSON:            rotationDrop,
	runtime.ScreenChildList:       rotationDrop,
	runtime.ScreenReveal:          rotationDrop,
	runtime.ScreenResourceList:    rotationReread,
	runtime.ScreenCosts:           rotationReread,
}

// rotationRuleOf is s's rule. A resource list scoped to one resource of the
// old pair (a related drill, a by-ID lookup, a filtered or child-context
// list) names that resource in its scope, so it is dropped like a detail;
// only a type's top-level list is read again.
func rotationRuleOf(s Screen) rotationRule {
	rule, ok := rotationRules[s.ID]
	if !ok {
		return rotationDrop
	}
	if s.ID == runtime.ScreenResourceList && s.State.List != nil {
		ls := s.State.List
		if !isTopLevelCanonicalList(s.ID, ls) || len(ls.FetchFilter) > 0 || ls.RelatedIDSet != nil {
			return rotationDrop
		}
	}
	return rule
}

// ApplyPairRotation applies a PairRotatedIntent and reports, per stack index
// before it, whether that screen is still on the stack, so the TUI can drop
// the same renderer entries.
func (c *Controller) ApplyPairRotation() (kept []bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rotatePairLocked()
}

// resetWave2Locked forgets the previous scan's Wave-2 findings, of every type.
// Callers hold c.mu.
func (c *Controller) resetWave2Locked() {
	c.enrichmentStore = nil
	c.enrichmentDetails = nil
	c.enrichmentGen++
}

// rotatePairLocked is the controller's one step for a profile or region
// switch: it forgets the Wave-2 findings of the old pair and applies each
// screen's rotation rule across the whole stack. Callers hold c.mu.
func (c *Controller) rotatePairLocked() (kept []bool) {
	// A frame may never mix findings from two profile/region pairs: a stale
	// entry would resurrect its glyphs on a same-ID resource of the new pair.
	c.resetWave2Locked()

	kept = make([]bool, len(c.stack))
	out := c.stack[:0]
	for i, s := range c.stack {
		switch rotationRuleOf(s) {
		case rotationDrop:
			c.forgetListFetchSeqOf(s)
			continue
		case rotationReread:
			c.emptyForReread(&s)
		}
		kept[i] = true
		out = append(out, s)
	}
	clear(c.stack[len(out):])
	c.stack = out
	return kept
}

// emptyForReread drops what s read under the old pair, leaving it loading
// until rereadTasksLocked reads it again. Callers hold c.mu.
func (c *Controller) emptyForReread(s *Screen) {
	if s.State.List != nil {
		c.forgetListFetchSeqOf(*s)
		s.State.List = &ListState{Loading: true}
		c.initListState(s.State.List, s.Ctx)
	}
	if old := s.State.Costs; old != nil {
		// The new pair's store is opened when it connects: a failed switch
		// rolls the session back, and the store must be the profile's the
		// screen is read under then.
		cs := c.newCostsState(Now(), costs.NewMemoryStore(c.core.Profile()), old.ViewportCols)
		cs.Loading = true
		cs.storeOwed = true
		s.State.Costs = cs
	}
}

// connectFailedLocked shows text on every screen that waits for the connect
// that just failed, in place of a read in progress. Callers hold c.mu.
func (c *Controller) connectFailedLocked(text string) {
	for i := range c.stack {
		if ls := c.stack[i].State.List; ls != nil {
			ls.clearFetchInFlight(false, 0)
			ls.clearFetchInFlight(true, 0)
			ls.setFetchError(text)
		}
		if cs := c.stack[i].State.Costs; cs != nil {
			cs.Loading = false
			cs.AwaitedIdentity = ""
			cs.ErrorMsg = domain.Sanitize(text)
		}
	}
	c.identityLoading = false
	c.identityErrMsg = domain.Sanitize(text)
}

// rereadTasksLocked returns the fetches that read every screen on the stack
// that shows data of the pair again under the session's current pair: after a
// switch connects (or rolls back), and for a screen opened before the first
// connect. Callers hold c.mu.
func (c *Controller) rereadTasksLocked() []runtime.TaskRequest {
	var tasks []runtime.TaskRequest
	for i := range c.stack {
		s := &c.stack[i]
		tasks = append(tasks, c.listRefreshTasks(s, 0)...)
		// Without --no-cache the connect itself reads the identity, for the
		// header (Core.HandleClientsReady).
		if s.ID == runtime.ScreenIdentity && c.core.NoCache() {
			tasks = append(tasks, c.identityTaskLocked())
		}
		if cs := s.State.Costs; cs != nil {
			if cs.storeOwed {
				cs.Store = c.loadCostsStoreLocked()
				cs.storeOwed = false
			}
			// A pre-connect fetch failed with "no client configured"; the
			// shape may also be warm, so nothing re-dispatches to clear it.
			cs.ErrorMsg = ""
			tasks = append(tasks, costsTaskSlice(c.ensureCostsShapeFetched(cs))...)
		}
	}
	return tasks
}

// RereadTasks is rereadTasksLocked for the TUI, stamped for dispatch.
func (c *Controller) RereadTasks() []runtime.TaskRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stampDispatchSnapshotLocked(c.rereadTasksLocked())
}

// fillStackShapeLocked sets the stack-shape fields of a ClientsReadyEvent
// from the controller's stack. Callers hold c.mu.
func (c *Controller) fillStackShapeLocked(ev *runtime.ClientsReadyEvent) {
	ev.StackDepth = len(c.stack)
	ev.HasActiveRL, ev.HasIdentity = false, false
	for _, s := range c.stack {
		if s.State.List != nil {
			ev.HasActiveRL = true
		}
		if s.ID == runtime.ScreenIdentity {
			ev.HasIdentity = true
		}
	}
	ev.HasActiveCosts = c.costsStateBeneathOverlay() != nil
}

// FillStackShape is fillStackShapeLocked for the TUI's ClientsReady handler.
func (c *Controller) FillStackShape(ev *runtime.ClientsReadyEvent) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	c.fillStackShapeLocked(ev)
}
