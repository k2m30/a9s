// SPDX-License-Identifier: GPL-3.0-or-later

package tui

// app_flash.go — flash-message lifecycle and API-error surface. These handlers
// are thin adapters: they pre-bump the tui-side flashState.gen counter (which the
// Core echoes back via FlashTickPayload.Gen), translate the messages.* into the
// runtime.*Event, call the Core method, apply the returned intents, and translate
// the returned tasks into tea.Cmds.

import (
	tea "charm.land/bubbletea/v2"

	"github.com/k2m30/a9s/v3/core/runtime"
	"github.com/k2m30/a9s/v3/core/runtime/messages"
)

// handleFlash bumps the flash gen, then defers to runtime.Core.HandleFlash
// for the state computation. Auto-clear tick is dispatched via the
// returned FlashTickPayload.
func (m Model) handleFlash(msg messages.Flash) (tea.Model, tea.Cmd) {
	m.flash.gen++
	intents, tasks := m.core.HandleFlash(runtime.FlashEvent{
		Text: msg.Text, IsError: msg.IsError, NewGen: m.flash.gen,
	})
	cmd := m.dispatchHandlerResult(intents, tasks)
	return m, cmd
}

// handleClearFlash defers to runtime.Core.HandleClearFlash, which honours
// the gen guard and emits the SetErrorHintIntent when the cleared flash
// was an error flash.
func (m Model) handleClearFlash(msg messages.ClearFlash) (tea.Model, tea.Cmd) {
	intents, tasks := m.core.HandleClearFlash(runtime.ClearFlashEvent{
		Gen: msg.Gen, CurrentGen: m.flash.gen, IsError: m.flash.isError,
	})
	cmd := m.dispatchHandlerResult(intents, tasks)
	return m, cmd
}

// handleAPIError bumps the flash gen and defers to runtime.Core.HandleAPIError
// for the classification + flash text computation. The list screen that
// issued the failed request has its loading spinner cleared via
// ClearActiveListLoadingIntent — the screen instance, the sequence, the
// canonical type and the lane are forwarded so that intent routes to the
// screen that issued the failed request and retires only the flag that
// request raised, rather than whatever screen happens to be topmost.
func (m Model) handleAPIError(msg messages.APIError) (tea.Model, tea.Cmd) {
	m.flash.gen++
	// The same seam the paired success goes through: the failure's type is
	// canonicalised and its supersession answered once, in the runtime.
	msg = m.core.StampListFailure(msg)
	intents, tasks := m.core.HandleAPIError(runtime.APIErrorEvent{
		Err: msg.Err, NewGen: m.flash.gen, Append: msg.Append, LoadingMore: msg.LoadingMore,
		ResourceType: msg.ResourceType, Provenance: msg.Provenance,
		ScreenID: msg.ScreenID, ListSeq: msg.ListSeq, Superseded: msg.Superseded,
	})
	cmd := m.dispatchHandlerResult(intents, tasks)
	return m, cmd
}

// setFlash shows a progress message with no timer of its own: the read or
// sweep it announces ends it. The generation moves on, so the timer of an
// earlier message cannot end it, or the message after it.
func (m *Model) setFlash(text string) {
	m.flash = flashState{text: text, active: true, gen: m.flash.gen + 1}
}
