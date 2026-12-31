// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package app

import (
	"strconv"

	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
)

// ViewState is the renderer-agnostic snapshot that both the TUI and web
// renderers consume and that integration tests assert on. It carries no
// Lipgloss, Bubble Tea, or AWS SDK types — only scalars, slices, and
// structs with JSON tags so it round-trips through encoding/json cleanly.
//
// Snapshot() builds the full per-screen Body (menu/list/detail/text/
// selector/help/identity) from live controller state.
type ViewState struct {
	Header      Header    `json:"header"`
	FrameTitle  string    `json:"frame_title"`
	Footer      []KeyHint `json:"footer,omitempty"`
	HelpContext string    `json:"help_context,omitempty"`
	Body        Body      `json:"body"`
	// CopyText/CopyLabel are the (content, label) pair CopyContent() resolves
	// for the current screen, so a renderer (the web copy key handler) can
	// read the resolution straight off the snapshot instead of calling
	// CopyContent() a second time.
	CopyText  string `json:"copy_text,omitempty"`
	CopyLabel string `json:"copy_label,omitempty"`
	// ConsoleURL is the AWS console link for the current screen's target
	// resource (the list's selected row, or the detail screen's resource) —
	// "" when the type has no console page or the screen carries no target.
	// The TUI resolves its own richer version (including the related-panel-
	// focused case) via internal/tui/console_open.go; this field only backs
	// the web client's o/O keys.
	ConsoleURL string `json:"console_url,omitempty"`
	// IsDemo mirrors core.IsDemo() so the web client can disable the "o" open
	// action in demo mode while still allowing "O" to copy the URL.
	IsDemo bool `json:"is_demo,omitempty"`
}

// Header mirrors the top bar rendered by internal/tui/layout.
type Header struct {
	Version          string `json:"version"`
	Profile          string `json:"profile"`
	Region           string `json:"region"`
	Mode             string `json:"mode,omitempty"` // "" | "demo" | "web"
	RightSide        string `json:"right_side,omitempty"`
	Flash            Flash  `json:"flash,omitzero"`
	ErrorHintVisible bool   `json:"error_hint_visible,omitempty"`
}

// Flash is the transient status-bar notification.
type Flash struct {
	Text    string `json:"text,omitempty"`
	IsError bool   `json:"is_error,omitempty"`
}

// KeyHint is one entry in the footer key-binding bar.
type KeyHint struct {
	Key  string `json:"key"`
	Help string `json:"help"`
}

// MenuFooterHintsFor is the SINGLE source of the main-menu footer key hints,
// consumed by both the web renderer (ViewState.Footer in snapshot) and the TUI
// (MainMenuModel.BottomHints). Defining it once is what keeps the two renderers
// from drifting — do not re-list these hints anywhere else.
//
// mode is the ViewState Header.Mode value ("" = TUI, "web", "demo"). The hint
// choice keys on web-vs-not-web, NOT on demo — a demo-TUI session
// (Header.Mode=="demo") is still a terminal renderer and gets the TUI hint
// set. Only mode=="web" swaps ctrl+r for R, since browsers intercept ctrl+r
// for page reload and cannot bind it in-page.
func MenuFooterHintsFor(mode string) []KeyHint {
	refresh := KeyHint{Key: "ctrl+r", Help: "Refresh"}
	if mode == "web" {
		refresh = KeyHint{Key: "R", Help: "Refresh"}
	}
	return []KeyHint{
		{Key: "ctrl+z", Help: "Issues only"},
		refresh,
	}
}

// CostsFooterHintsFor is the SINGLE source of the Cost Explorer screen's
// footer key hints, consumed by both renderers via ViewState.Footer — mirrors
// MenuFooterHintsFor's mode-keying contract (web swaps ctrl+r for R).
func CostsFooterHintsFor(mode string) []KeyHint {
	refresh := KeyHint{Key: "ctrl+r", Help: "Refresh"}
	if mode == "web" {
		refresh = KeyHint{Key: "R", Help: "Refresh"}
	}
	return []KeyHint{
		{Key: "b", Help: "Metric"},
		{Key: "+/-", Help: "Zoom"},
		{Key: "0-9", Help: "Pivot"},
		{Key: "Enter", Help: "Drill"},
		{Key: "Esc", Help: "Back"},
		refresh,
	}
}

// BodyKind is the discriminator that identifies which Body pointer field
// is populated. It matches the screen kind, not the ScreenID, so renderers
// can switch on it without knowing every registered ScreenID.
type BodyKind string

const (
	BodyKindList     BodyKind = "list"
	BodyKindDetail   BodyKind = "detail"
	BodyKindText     BodyKind = "text"
	BodyKindMenu     BodyKind = "menu"
	BodyKindSelector BodyKind = "selector"
	BodyKindHelp     BodyKind = "help"
	BodyKindIdentity BodyKind = "identity"
	BodyKindCosts    BodyKind = "costs"
	BodyKindUnknown  BodyKind = "unknown"
)

// Body is the tagged union for the screen-kind-specific body content.
// Exactly one of the pointer fields is non-nil; Kind is always set.
type Body struct {
	Kind     BodyKind      `json:"kind"`
	List     *ListBody     `json:"list,omitempty"`
	Detail   *DetailBody   `json:"detail,omitempty"`
	Text     *TextBody     `json:"text,omitempty"`
	Menu     *MenuBody     `json:"menu,omitempty"`
	Selector *SelectorBody `json:"selector,omitempty"`
	Help     *HelpBody     `json:"help,omitempty"`
	Identity *IdentityBody `json:"identity,omitempty"`
	Costs    *CostsBody    `json:"costs,omitempty"`
}

// ColumnDef describes one column in a list or child-list view.
type ColumnDef struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Width int    `json:"width"`
	Path  string `json:"path,omitempty"`
	// Humanize marks a non-status Path/RawStruct column whose extracted raw
	// AWS enum value must be routed through domain.HumanizeStatusPhrase
	// before rendering (e.g. acm's Type column: "AMAZON_ISSUED" -> "amazon
	// issued"). Consulted only in ExtractCellValue's non-status Path
	// fallback — the isStatusCol branch and identity-column RawStruct
	// precedence (e.g. EC2 InstanceType) are unaffected.
	Humanize bool `json:"humanize,omitempty"`
	// Kind is what the column's value is (domain.Kind): the column's own
	// declaration for a key the type computes, the SDK leaf type for a path.
	// The cell formats and the comparator orders the value by it. Not
	// serialized: renderers receive the cell text and rows already ordered.
	Kind domain.Kind `json:"-"`
	// Identity marks the one column that names the row, elected by
	// IdentityColumnIndex over the resolved (rendered) column set at the
	// moment that set is built. Carrying the election on the column means a
	// consumer holding a single ColumnDef — the cell extractor, the sort
	// comparator — never re-derives it from a column set it cannot see.
	// Not serialized: renderers get the election as an index on the body.
	Identity bool `json:"-"`
}

// ListRow is one row in a resource-list body. It carries no per-row marker:
// a row's colour is the worst finding over both waves, so a row with anything
// to say is already off-green and there is no green row for a glyph to
// annotate (docs/attention-signals.md).
type ListRow struct {
	Cells      []string `json:"cells"`
	Severity   string   `json:"severity,omitempty"`
	ResourceID string   `json:"resource_id,omitempty"`
	// Color is the pre-resolved row color tag: "healthy", "warning", "broken",
	// "dim", or "" (normal/no-color). Populated by buildListBody so RenderList
	// can reproduce the exact lipgloss.Style that View() derives from
	// td.ResolveColor(r) without needing a live resource.Resource or typeDef.
	Color string `json:"color,omitempty"`
}

// SortSpec describes the active sort in a list view.
type SortSpec struct {
	Col string `json:"col"`
	Dir string `json:"dir"` // "asc" | "desc"
}

// PaginationInfo describes whether additional pages are available.
type PaginationInfo struct {
	HasMore bool   `json:"has_more,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
}

// ListBody is the body of a resource-list screen.
type ListBody struct {
	Columns            []ColumnDef                 `json:"columns,omitempty"`
	Rows               []ListRow                   `json:"rows,omitempty"`
	Selected           int                         `json:"selected"`
	ScrollX            int                         `json:"scroll_x"`
	Filter             string                      `json:"filter,omitempty"`
	Sort               SortSpec                    `json:"sort,omitzero"`
	AttentionOnly      bool                        `json:"attention_only,omitempty"`
	Loading            bool                        `json:"loading,omitempty"`
	Truncated          bool                        `json:"truncated,omitempty"`
	Pagination         PaginationInfo              `json:"pagination,omitzero"`
	EnrichmentFindings map[string][]domain.Finding `json:"enrichment_findings,omitempty"`
	// IdentityCol is the full-column-list index (before hscroll) of the
	// identity column — the one column whose cell names the row, elected by
	// IdentityColumnIndex and pre-computed by buildListBody so no renderer
	// re-derives it from a key, a title or a path.
	// The widen pass reads the index.
	IdentityCol int `json:"identity_col"`
	// StatusCol is the full-column-list index (before hscroll) of the
	// status/lifecycle column, or -1 when the type has none. Sibling of
	// IdentityCol: pre-computed by buildListBody (via resolveListStatusCol) so
	// renderers consume the index verbatim instead of re-resolving it from
	// td.LifecycleKey/column titles.
	StatusCol int `json:"status_col"`
	// LoadingMore is true while an m-key load-more fetch is in flight.
	LoadingMore bool `json:"loading_more,omitempty"`
	// Refreshing mirrors ListState.Refreshing: true when Rows were seeded
	// from a cache-first source and a fresh fetch is still confirming them.
	Refreshing bool `json:"refreshing,omitempty"`
	// LastFetchError is the error marker text for the most recent failed
	// fetch over this list, or "" when no error is outstanding. Set by a
	// messages.APIError landing while cached content is on screen (the
	// content stays and the marker becomes an error marker) — Refreshing
	// is cleared in the same event so the two markers never show together.
	// Renderers (web list.html, TUI RenderList) consume this field verbatim.
	LastFetchError string `json:"last_fetch_error,omitempty"`
	// LookupRegion is the Region this list was read from when that is not the
	// session Region — a CloudTrail list of a global service's resource, or of
	// a trail, is answered by the Region that records those events. Empty for
	// every list read from the session Region, so a renderer showing it can
	// show it unconditionally. Renderers consume it verbatim.
	LookupRegion string `json:"lookup_region,omitempty"`
}

// FieldRow is one key-value pair in a detail view, extended with render-time
// metadata so RenderDetail can reproduce every style branch that
// renderFromFieldList applies without re-running the projector pipeline.
type FieldRow struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	// IsSection is true for section-header items (rendered with FindingSectionDefault
	// or tier-colored FindingSectionStopped/FindingSectionPending style).
	IsSection bool `json:"is_section,omitempty"`
	// IsHeader is true for sub-section header items (key: style, no value).
	IsHeader bool `json:"is_header,omitempty"`
	// IsSubField is true for indented sub-field items (indent via subFieldIndent).
	IsSubField bool `json:"is_sub_field,omitempty"`
	// Text is fieldpath.FieldItem.Text, which copy reads.
	Text string `json:"-"`
	// IsSpacer is true for blank separator lines — rendered as "".
	IsSpacer bool `json:"is_spacer,omitempty"`
	// IsNavigable is true for navigable (hyperlink-style) fields.
	IsNavigable bool `json:"is_navigable,omitempty"`
	// TargetType is the canonical short name of the resource type this field
	// links to (e.g. "vpc", "sg", "ami"). Non-empty only when IsNavigable is true.
	TargetType string `json:"target_type,omitempty"`
	// NavID is the navigation ID for this field when it differs from Value
	// (e.g. ct-events Principal rows where Value is the display label). When
	// empty, Value is used as the target ID — mirrors fieldpath.FieldItem.NavID.
	NavID string `json:"nav_id,omitempty"`
	// IndentLevel is the sub-field indent depth (1 = phrase, 3 = detail rows).
	IndentLevel int `json:"indent_level,omitempty"`
	// ColorTier is the TierColorStyle selector: "!", "~", "ok", "ct-danger", etc.
	ColorTier string `json:"color_tier,omitempty"`
	// Path is the field path; "Attention" identifies entries in the attention section.
	Path string `json:"path,omitempty"`
}

// FindingRow is one row of supporting evidence for an attention finding.
type FindingRow struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// AttentionBlock groups the finding header with its supporting rows.
type AttentionBlock struct {
	Code     string       `json:"code"`
	Message  string       `json:"message"`
	Severity string       `json:"severity"`
	Rows     []FindingRow `json:"rows,omitempty"`
	// Tier is the display tier for coloring: "!" = broken/red, "~" = warning/yellow.
	Tier string `json:"tier,omitempty"`
	// RowBucket is the row color bucket used to cap entry colors ("healthy",
	// "warning", "broken", "dim", ""). Set by buildDetailBody from td.ResolveColor.
	RowBucket string `json:"row_bucket,omitempty"`
}

// RelatedBlock is one related-resource panel entry.
type RelatedBlock struct {
	Name string `json:"name"`
	// State classifies how Count should be interpreted; see domain.RelatedRowState.
	State       domain.RelatedRowState `json:"state,omitempty"`
	Count       int                    `json:"count"`
	Items       []FieldRow             `json:"items,omitempty"`
	Loading     bool                   `json:"loading,omitempty"`
	Err         bool                   `json:"err,omitempty"`
	Truncated   bool                   `json:"truncated,omitempty"`
	FetchFilter map[string]string      `json:"fetch_filter,omitempty"`
	// TargetType is the canonical short name of the target resource type.
	TargetType string `json:"target_type,omitempty"`
	// Actionable is pre-computed by resource.IsRelatedActionable so the web
	// template can use .Actionable directly without re-deriving the predicate.
	Actionable bool `json:"actionable,omitempty"`
	// CountDisplay is the pre-computed count badge from resource.FormatRelatedCount
	// ("(N)"/"(N+)" for RelatedResolved, "" for every other state — the blank,
	// navigable rows), so the web template renders it directly instead of
	// re-deriving the format.
	CountDisplay string `json:"count_display,omitempty"`
}

// DetailBody is the body of a resource-detail screen.
type DetailBody struct {
	// Fields is the ordered list of all rendered field rows (sections + kv pairs
	// + attention sub-rows + spacers), matching the fieldList that
	// renderFromFieldList iterates. RenderDetail iterates this slice directly.
	Fields         []FieldRow       `json:"fields,omitempty"`
	Attention      []AttentionBlock `json:"attention,omitempty"`
	Related        []RelatedBlock   `json:"related,omitempty"`
	RelatedFocused bool             `json:"related_focused,omitempty"`
	// RelatedVisible is true when the related panel should be shown. It mirrors
	// DetailState.RelatedVisible and is also set when the renderer auto-shows
	// the panel (RelatedRows non-nil or defs exist). Used by RenderDetail to
	// gate the side-by-side layout independently of len(Related)>0 (the panel
	// must show even while rows are loading, i.e. Related contains loading rows).
	RelatedVisible bool `json:"related_visible,omitempty"`
	// RelatedCursor is the index in Related of the currently-highlighted row.
	RelatedCursor int `json:"related_cursor,omitempty"`
	// RelatedScroll is the scroll offset (first visible row index) in the
	// related panel. Together with RelatedCursor it lets renderDetailRelatedFromBody
	// reproduce the exact window that rightColumnModel.View() shows.
	RelatedScroll int `json:"related_scroll,omitempty"`
	// RelatedFilter is the active filter query in the related panel.
	RelatedFilter string `json:"related_filter,omitempty"`
	// RelatedFilterActive is true while the related panel filter input is open.
	RelatedFilterActive bool `json:"related_filter_active,omitempty"`
	// RelatedSourceType is the short name of the source resource type, used
	// for self-pivot-zero filtering in the related panel.
	RelatedSourceType string `json:"related_source_type,omitempty"`
	Search            string `json:"search,omitempty"`
	SearchCursor      int    `json:"search_cursor,omitempty"`
	Wrap              bool   `json:"wrap,omitempty"`
	// ScrollY is the viewport top-line offset (mirrors DetailState.ScrollY).
	ScrollY int `json:"scroll_y,omitempty"`
	// FieldCursor is the index of the highlighted field row (for cursor-selection
	// rendering in RenderDetail).
	FieldCursor int `json:"field_cursor,omitempty"`
	// FrameTitle is the title the frame border shows for this screen, decided
	// where the body is built so both lanes paint the same one. It is composed
	// through resource.DisplayID: an identifier is raw everywhere else, and a
	// title is painted.
	FrameTitle string `json:"frame_title,omitempty"`
	// KeyWidth is the column width reserved for the key column of every kv row,
	// decided at build time from the viewport the body was built for so both the
	// terminal and the web lane lay the rows out identically.
	KeyWidth int `json:"key_width,omitempty"`
}

// SearchMatch is one highlighted match in a text screen.
type SearchMatch struct {
	Line     int `json:"line"`
	ColStart int `json:"col_start"`
	ColEnd   int `json:"col_end"`
}

// TextBody is the body of a YAML/JSON text screen.
type TextBody struct {
	Lines []string `json:"lines,omitempty"`
	// Notice is what a YAML or JSON screen says when the resource has no data
	// to show; it is not part of the text and is never copied.
	Notice        string        `json:"notice,omitempty"`
	SearchMatches []SearchMatch `json:"search_matches,omitempty"`
	Wrap          bool          `json:"wrap,omitempty"`
	// ScrollY is the current viewport Y offset (line index of the top visible line).
	ScrollY int `json:"scroll_y,omitempty"`
	// Search is the active query string (empty when no search is active).
	Search string `json:"search,omitempty"`
	// SearchCursor is the index of the currently-highlighted match.
	SearchCursor int `json:"search_cursor,omitempty"`
}

// IssueBadge is the issue-count badge shown on a menu entry.
type IssueBadge struct {
	Count     int  `json:"count"`
	Truncated bool `json:"truncated,omitempty"`
	Hidden    bool `json:"hidden,omitempty"`
}

// Text is the issue count as every surface renders it — the menu badge on
// both hosts and the list title: "" for an exact zero or a hidden badge, "N",
// or "N+" for a lower bound, zero included, since a lower bound over no
// counted row is what puts a type in the issues-only menu.
func (b IssueBadge) Text() string {
	switch {
	case b.Hidden:
		return ""
	case b.Truncated:
		return resource.FormatTruncated(b.Count)
	case b.Count > 0:
		return strconv.Itoa(b.Count)
	}
	return ""
}

// CountText is the entry's row count as both hosts render it after the name:
// "" when no count is known, "(N)", or "(N+)" for a lower bound, through the
// formatter the issue badge uses.
func (e MenuEntry) CountText() string {
	switch {
	case !e.AvailKnown:
		return ""
	case e.AvailTruncated:
		return "(" + resource.FormatTruncated(e.Availability) + ")"
	}
	return "(" + strconv.Itoa(e.Availability) + ")"
}

// MenuEntry is one entry in the main-menu body.
type MenuEntry struct {
	ShortName    string     `json:"short_name"`
	Display      string     `json:"display"`
	Alias        string     `json:"alias,omitempty"`
	Category     string     `json:"category,omitempty"`
	IssueBadge   IssueBadge `json:"issue_badge,omitzero"`
	Availability int        `json:"availability"`
	// AvailKnown distinguishes a known count (rendered with a "(N)" suffix;
	// confirmed-empty dims) from an unknown one (no suffix, normal style).
	// AvailTruncated drives the "(N+)" lower-bound suffix.
	AvailKnown     bool `json:"avail_known,omitempty"`
	AvailTruncated bool `json:"avail_truncated,omitempty"`
	// Origin is "cache" (disk-cache-seeded, not yet re-verified this session)
	// or "verified" (confirmed by a live AvailabilityChecked probe this
	// session), or "" when no availability data has landed at all.
	// Drives the dimmed stale style; renderers read it, never compute it.
	Origin string `json:"origin,omitempty"`
	// Cause is the short reason this type's last availability probe failed
	// ("denied", "expired", "throttled", "error"), empty when the probe
	// succeeded or has not run. Rendered in the alias column so a refused
	// probe is distinguishable from one that has not run yet. Empty on every
	// row when the whole sweep failed for one cause — the frame title says it
	// once instead (menuSweepCause).
	Cause string `json:"cause,omitempty"`
	// ConfirmedEmpty is the one verdict "this type has nothing to open":
	// verified empty THIS session, not merely a zero read from disk.
	// Computed once, in buildMenuBody, and read verbatim by the cursor
	// skip, the Enter guard and both renderers' dim style — so a row can
	// never be dimmed shut by one rule and landed on by another.
	ConfirmedEmpty bool `json:"confirmed_empty,omitempty"`
}

// MenuBody is the body of the main-menu screen.
type MenuBody struct {
	Entries       []MenuEntry `json:"entries,omitempty"`
	Selected      int         `json:"selected"`
	Filter        string      `json:"filter,omitempty"`
	AttentionOnly bool        `json:"attention_only,omitempty"`
	Progress      string      `json:"progress,omitempty"`
	// Refreshing is true while the Wave-1 availability sweep is running, i.e.
	// while MenuState's AvailChecked/AvailTotal counters report outstanding
	// probes (menuSweepInFlight). False once the last probe result has landed,
	// and on a session where no sweep ever started.
	Refreshing bool `json:"refreshing,omitempty"`
}

// SelectorBody is the body of a profile/region/theme selector screen.
type SelectorBody struct {
	// Items is the filtered visible item slice (after applying Filter to AllItems).
	Items    []string `json:"items,omitempty"`
	Selected int      `json:"selected"`
	// AllItems is the unfiltered full list, used by FrameTitle to show "N/M" counts.
	AllItems   []string `json:"all_items,omitempty"`
	Filter     string   `json:"filter,omitempty"`
	ActiveItem string   `json:"active_item,omitempty"`
	Title      string   `json:"title,omitempty"`
}

// HelpSection is one titled column of key hints rendered in the help overlay.
// Mirrors the helpGroup structure in internal/tui/views/help.go.
type HelpSection struct {
	Title string    `json:"title"`
	Hints []KeyHint `json:"hints,omitempty"`
}

// HelpBody is the body of the help overlay screen.
// Context names the view that opened help (e.g. "main-menu", "resource-list",
// "detail", "yaml") so renderers can filter or label sections appropriately.
type HelpBody struct {
	Context  string        `json:"context"`
	Sections []HelpSection `json:"sections,omitempty"`
}

// IdentityBody is the body of the caller-identity screen.
// Fields mirror internal/tui/views/IdentityData plus the session context
// (Profile, Region) that the TUI IdentityModel carries separately.
type IdentityBody struct {
	// Account section
	AccountID    string `json:"account_id,omitempty"`
	AccountAlias string `json:"account_alias,omitempty"`

	// Caller section — ARN is always present; role vs user fields are mutually exclusive.
	ARN           string `json:"arn,omitempty"`
	IsAssumedRole bool   `json:"is_assumed_role,omitempty"`
	RoleName      string `json:"role_name,omitempty"`
	SessionName   string `json:"session_name,omitempty"`
	UserName      string `json:"user_name,omitempty"`

	// Session context
	Profile string `json:"profile,omitempty"`
	Region  string `json:"region,omitempty"`

	// Loading/error lifecycle — exactly one of Loading or ErrorMsg is set when
	// the identity fetch is in progress or has failed.
	Loading  bool   `json:"loading,omitempty"`
	ErrorMsg string `json:"error_msg,omitempty"`
}

// CostColumn is one time-period column header in the Cost Explorer grid.
// Open marks the current (partial) period — rendered with a "*" suffix
// (e.g. "Jul'26*").
type CostColumn struct {
	Label string `json:"label"`
	Open  bool   `json:"open,omitempty"`
}

// CostRow is one pivot-dimension row in the Cost Explorer grid, index-
// aligned with CostsBody.Columns.
type CostRow struct {
	Label string     `json:"label"`
	Cells []CostCell `json:"cells,omitempty"`
}

// CostCell is one pre-resolved (row x column) grid cell. Amount is already
// formatted ("1,204.1"); DeltaTag is the color-bucket name ("growth",
// "drop", "neutral", or "" with no baseline) — RenderCosts consumes both
// verbatim, never recomputing (same contract as ListRow.Color).
type CostCell struct {
	Amount    string `json:"amount"`
	DeltaTag  string `json:"delta_tag,omitempty"`
	Anomaly   bool   `json:"anomaly,omitempty"`
	Estimated bool   `json:"estimated,omitempty"`
	Negative  bool   `json:"negative,omitempty"`
	// Mixed is true only on a Totals cell whose contributing rows spanned
	// more than one currency this column — Amount carries no
	// meaningful numeric value; renderers must show it as suppressed
	// ("—") rather than a naive cross-currency sum.
	Mixed bool `json:"mixed,omitempty"`
}

// CostsBody is the body of the Cost Explorer screen (ScreenCosts).
type CostsBody struct {
	Pivot       string       `json:"pivot"`
	Metric      string       `json:"metric"`
	Granularity string       `json:"granularity"`
	Breadcrumb  []string     `json:"breadcrumb,omitempty"`
	Columns     []CostColumn `json:"columns,omitempty"`
	Rows        []CostRow    `json:"rows,omitempty"`
	Totals      []CostCell   `json:"totals,omitempty"`
	CursorRow   int          `json:"cursor_row"`
	CursorCol   int          `json:"cursor_col"`
	ScrollX     int          `json:"scroll_x"`
	Loading     bool         `json:"loading,omitempty"`
	// ErrorMsg is set on a classified fetch failure: the renderer
	// must show this explicit message instead of an empty grid.
	ErrorMsg string `json:"error_msg,omitempty"`
	// FooterNote is the cursor cell's anomaly root cause, or its
	// period-over-period delta when not flagged, or "" with no baseline.
	FooterNote  string `json:"footer_note,omitempty"`
	APICalls    int    `json:"api_calls"`
	APICostUSD  string `json:"api_cost_usd"`
	DataThrough string `json:"data_through,omitempty"`
	// Currency is Grid.Currency verbatim: the ISO code when every cell
	// shares one currency, "" when the grid mixes currencies (ambiguous —
	// never silently pick one).
	Currency string `json:"currency,omitempty"`
}
