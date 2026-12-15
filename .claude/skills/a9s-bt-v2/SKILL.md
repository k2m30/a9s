---
name: a9s-bt-v2
description: Use when editing `internal/tui/` - Bubble Tea v2 / Lipgloss v2 / Bubbles v2 API patterns
---

## Bubble Tea v2 (`charm.land/bubbletea/v2`)

- `Init() tea.Cmd`, not `(tea.Model, tea.Cmd)` (that was BT v1)
- Root `View() tea.View` via `tea.NewView(string)`; child views return `string`
- Root `Update() (tea.Model, tea.Cmd)`; child `Update() (ConcreteType, tea.Cmd)`
- Do I/O in a `tea.Cmd` or in `core/runtime` tasks. `Update()` does not block: a blocked Update freezes the screen.
- `tea.Tick(duration, func(time.Time) tea.Msg) tea.Cmd` for timers
- `tea.KeyMsg` is an interface (`KeyPressMsg`, `KeyReleaseMsg`). Build a test key as `tea.KeyPressMsg{Code: tea.KeyEnter}` or `{Code: -1, Text: "j"}`, never `tea.KeyMsg("j")`.

## Lipgloss v2 (`charm.land/lipgloss/v2`)

- Measure display width with `lipgloss.Width(s)`; `len(s)` counts bytes, including ANSI codes and multi-byte runes.
- `lipgloss.NewStyle().Foreground(color).Bold(true).Render(text)`
- Frames are built by hand per docs/design/design.md; `lipgloss.Place` only centres a single line.

## Bubbles v2 (`charm.land/bubbles/v2`)

- `viewport.New(viewport.WithWidth(w), viewport.WithHeight(h))`, not `viewport.New(w, h)`
- `vp.SetWidth(w)`, `vp.SetHeight(h)`, `vp.SetContent(s)`, not field assignment
- `key.NewBinding(key.WithKeys(...), key.WithHelp(...))` + `key.Matches(msg, binding)`

## Library source

Read the source at `go list -m -f '{{.Dir}}' charm.land/bubbletea/v2` (same for `charm.land/lipgloss/v2` and `charm.land/bubbles/v2`), or use `go doc`.
