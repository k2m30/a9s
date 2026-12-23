// SPDX-License-Identifier: GPL-3.0-or-later

// probe_adapter.go — Bubble Tea adapter over runtime.Core probe methods. Each
// method captures ctx and clients, delegates to the corresponding Core method,
// and converts the result to TUI message types.
package tui

import tea "charm.land/bubbletea/v2"

// loadAvailabilityCache returns a tea.Cmd that reads the per-type disk cache of
// the session's pair (Core.LoadAvailability, the read the headless/web
// executor path uses).
func (m *Model) loadAvailabilityCache() tea.Cmd {
	return func() tea.Msg { return m.core.LoadAvailability() }
}
