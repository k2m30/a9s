// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/core/semantics/projection"
)

// MaterializeListFields returns a copy of r with Fields populated for every
// Path-based column in columns, extracting the scalar via
// projection.PathValue(r.RawStruct, col.Path), the value's machine form, and writing it under the key
// that column's cell is read from — its own Key, or its title key
// (config.TitleFieldKey, the spelling the extraction cascade reads first) when
// it has none. This is the generic render-sufficiency step: running it
// once, before a fetch result is cached or a screen's
// rows are stored, means a later cache replay with RawStruct stripped renders
// identical cells, without falling back to fieldpath on a nil RawStruct.
//
// A column carrying BOTH a Key and a Path (an operator's file) is
// materialized too, unless the type produces that key: its producer is then
// the key's one source, an empty value included.
//
// A column is only materialized when Fields does not already carry a
// non-empty value under the resolved key, so a prior explicit value (or an
// earlier materialization pass) is never overwritten.
//
// MaterializeListFields materializes a column set no type owns; a type's own
// set goes through materializeListFields, which writes no key the type
// produces (ResourceTypeDef.ReadsPath).
func MaterializeListFields(r resource.Resource, columns []ColumnDef) resource.Resource {
	return materializeListFields(r, columns, nil)
}

func materializeListFields(r resource.Resource, columns []ColumnDef, td *resource.ResourceTypeDef) resource.Resource {
	if r.RawStruct == nil {
		return r
	}
	out := r
	copied := false
	for _, col := range columns {
		key, ok := projection.StorageKey(td, col.Key, col.Title, col.Path)
		if !ok {
			continue
		}
		if v, ok := out.Fields[key]; ok && v != "" {
			continue
		}
		val, _ := projection.PathValue(out.RawStruct, col.Path)
		if val == "" {
			continue
		}
		if !copied {
			fresh := make(map[string]string, len(out.Fields)+1)
			maps.Copy(fresh, out.Fields)
			out.Fields = fresh
			copied = true
		}
		out.Fields[key] = val
	}
	return out
}

// resolveListColumnsForBuild resolves the column set for typeName via the
// shared resource.ResolveListColumnCascade, using the caller-supplied td
// (already resolved fallback-first) for the superset first-column-title
// check. This ensures that custom test typeDefs sharing a ShortName with a
// catalog type but having a different column layout (e.g. rlTestTypeDef
// starts with "Instance ID" not "Name") do not get silently switched to the
// built-in 9-column defaults.
//
// The identity election runs here and nowhere else, so it runs over the set
// that will actually be rendered and travels with it on ColumnDef.Identity —
// the cell extractor, the marker column and the sort comparator all read this
// one election instead of re-deriving it from a set they cannot see.
func resolveListColumnsForBuild(vc *config.ViewsConfig, typeName string, td *resource.ResourceTypeDef) []ColumnDef {
	lcs := resource.ResolveListColumnCascade(vc, typeName, td)
	if len(lcs) == 0 {
		return nil
	}
	// The type's own declaration, not the column's: see
	// ResourceTypeDef.HumanizeFields. A column reads it; it does not own it.
	humanized := map[string]bool(nil)
	if td != nil {
		humanized = td.HumanizedFields()
	}
	cols := make([]ColumnDef, len(lcs))
	for i, lc := range lcs {
		cols[i] = ColumnDef{
			Key: lc.Key, Title: lc.Title, Width: lc.Width, Path: lc.Path,
			Humanize: catalog.Humanizes(humanized, lc.Key, lc.Path) && !td.Verbatim(lc.Key, lc.Path),
			Kind:     td.ColumnKind(lc.Key, lc.Path),
		}
	}
	cols[IdentityColumnIndex(cols, td)].Identity = true
	return cols
}

// extractListCells builds the cell value slice for one row: ExtractCellValue
// plus CellDecorators. DATA only — no Lipgloss styling.
// td must already be resolved (fallback-first) by the caller so that CellDecorators
// from the model's typeDef are applied (e.g. EC2 state impaired/initializing prefix).
func extractListCells(columns []ColumnDef, r resource.Resource, td *resource.ResourceTypeDef) []string {
	cells := make([]string, len(columns))
	for i, col := range columns {
		v := ExtractCellValue(col, td, r)
		if td != nil && len(td.CellDecorators) > 0 {
			if dec := lookupListDecorator(td.CellDecorators, col, td.StatusKey()); dec != nil {
				v = dec(r, v)
			}
		}
		cells[i] = v
	}
	return cells
}

// lookupListDecorator resolves a ColumnDef's decorator. Tries key, path, path last segment
// (lowercased), and lowercased title — in that order.
//
// A status-qualifying column (same predicate as ExtractCellValue's isStatusCol)
// additionally tries lifecycleKey (the type's LifecycleKey, "" meaning "state" per
// ExtractCellValue's own default) and the literal "state" as decorator keys,
// after the explicit key/path/title matches above. Config-driven status columns
// (e.g. ec2's default-view {Title:"Status", Path:"State.Name"}, no Key) carry none
// of the keys a CellDecorators map is normally registered under (e.g. ec2's
// CellDecorators["state"]), so without this fallback a decorator registered under
// the type's state/lifecycle key is unreachable.
func lookupListDecorator(decs map[string]func(resource.Resource, string) string, col ColumnDef, lifecycleKey string) func(resource.Resource, string) string {
	if len(decs) == 0 {
		return nil
	}
	if col.Key != "" {
		if d, ok := decs[col.Key]; ok {
			return d
		}
	}
	if col.Path != "" {
		if d, ok := decs[col.Path]; ok {
			return d
		}
		if i := strings.LastIndex(col.Path, "."); i >= 0 {
			if d, ok := decs[strings.ToLower(col.Path[i+1:])]; ok {
				return d
			}
		} else if d, ok := decs[strings.ToLower(col.Path)]; ok {
			return d
		}
	}
	if col.Title != "" {
		if d, ok := decs[strings.ToLower(col.Title)]; ok {
			return d
		}
	}
	if config.IsStatusColumn(col.Key, lifecycleKey) {
		if d, ok := decs[lifecycleKey]; ok {
			return d
		}
		if d, ok := decs["state"]; ok {
			return d
		}
	}
	return nil
}

// ExtractCellValue resolves the text one column shows for one row. It is the
// single cascade the list body, the filter and every render path share, and
// it works from ColumnDef (Key+Title+Path) so that path-only columns (e.g.
// EC2 Name/State/Type with key="") resolve correctly.
//
// It is the one exit of a cell: the value cellValue answers is a machine form
// (domain.Kind), and domain.FormatValue is the one formatter that turns it
// into text. A text value is shown as it is, however it looks.
func ExtractCellValue(col ColumnDef, td *resource.ResourceTypeDef, r resource.Resource) string {
	// Status/lifecycle column — OWNER CONTRACT: the type DECLARES its status
	// column by giving it the type's lifecycle key (config.IsStatusColumn),
	// and this reads that key and no other: a cascade over the lifecycle key,
	// "status" and the column's own key would show a type that declares its
	// status under its own name — tg's health_summary, cb's last_build —
	// whichever other spelling is in Fields.
	//
	// A finding still outranks every stored value: the phrase is what the
	// operator is being told about this row. Below it, the stored value in
	// words: every qualifying column routes through the same
	// domain.StatusPhrase + HumanizeStatusPhrase chokepoint, so a raw AWS enum
	// ("FAILED", "STALE") never reaches the screen.
	if config.IsStatusColumn(col.Key, statusKeyOf(td)) {
		if phrase := domain.StatusPhrase(r.Findings); phrase != "" {
			return phrase
		}
		// A type with a state table raises a finding for every value that is
		// not normal, so the value under the phrase is a normal one and a
		// healthy row reads blank (docs/attention-signals.md).
		if td != nil && len(td.StateEnum) > 0 {
			return ""
		}
		return domain.HumanizeStatusPhrase(statusValue(col, td, r))
	}
	v, kind := cellValue(col, td, r)
	return formatCell(col, td, v, kind)
}

// formatCell renders one machine-form value of a column. col.Humanize is the
// TYPE's declaration as it was resolved onto this column
// (ResourceTypeDef.HumanizeFields): the field carries an AWS constant an
// operator should not have to read. The column carries the answer; it does
// not own the question, which is why the detail row for the same field reads
// the same words.
//
// An empty value that only the type's enricher writes is one it has not
// written: blank says "not known", where the placeholder of an empty time,
// size or count says the row has no such fact.
func formatCell(col ColumnDef, td *resource.ResourceTypeDef, v string, kind domain.Kind) string {
	if v == "" && td != nil && enricherOnlyKey(td, col.Key) {
		return ""
	}
	if col.Humanize && kind == domain.KindText {
		return domain.HumanizeStatusPhrase(v)
	}
	return domain.FormatValue(kind, v, Now())
}

func enricherOnlyKey(td *resource.ResourceTypeDef, key string) bool {
	return key != "" && slices.Contains(td.IssueEnricherFieldKeys, key) && !slices.Contains(td.FieldKeys, key)
}

// statusValue is the stored lifecycle value a status column reads: its one
// key, then its path, and no other spelling.
func statusValue(col ColumnDef, td *resource.ResourceTypeDef, r resource.Resource) string {
	if v := r.Fields[col.Key]; v != "" {
		return v
	}
	if r.RawStruct != nil && td.ReadsPath(col.Key, col.Path) {
		v, _ := projection.PathValue(r.RawStruct, col.Path)
		return v
	}
	return ""
}

// sortValue is the machine-form value a column sorts its rows by, and its
// kind: the stored lifecycle value for the status column, which shows a
// finding phrase over it, and the cell's own value for every other column.
func sortValue(col ColumnDef, td *resource.ResourceTypeDef, r resource.Resource) (string, domain.Kind) {
	if config.IsStatusColumn(col.Key, statusKeyOf(td)) {
		return statusValue(col, td, r), domain.KindText
	}
	return cellValue(col, td, r)
}

func statusKeyOf(td *resource.ResourceTypeDef) string {
	if td == nil {
		return "state"
	}
	return td.StatusKey()
}

// cellValue resolves which of the row's several representations answers for
// this column, in its machine form, and the kind of that value: the column's
// declared kind, else, for a value read off the struct, the kind of its SDK
// leaf. It says where the value came from; ExtractCellValue, the one exit,
// says how it reads, and the comparator orders by it.
func cellValue(col ColumnDef, td *resource.ResourceTypeDef, r resource.Resource) (string, domain.Kind) {
	if col.Key == "@id" {
		// A cell is painted: the identity column shows the displayed form,
		// while the copy surface and every AWS call keep r.ID as it is.
		return resource.DisplayID(r.ID), domain.KindText
	}

	// A key the type's producers write is the column's one source: Fields
	// answers, an empty value included, and the path is not read.
	readsPath := r.RawStruct != nil && td.ReadsPath(col.Key, col.Path)

	if col.Key != "" {
		if v, ok := r.Fields[col.Key]; ok && v != "" {
			return v, col.Kind
		}
	}

	if readsPath {
		// The kind was resolved once, onto the column. A column set no type
		// owns has no declaration to resolve it from, and reads its leaf's.
		val, kind := projection.PathValue(r.RawStruct, col.Path)
		if td != nil {
			kind = col.Kind
		}
		if val != "" {
			return val, kind
		}
	}

	// Second-pass: accept explicit empty-string values stored in Fields.
	if col.Key != "" {
		if v, ok := r.Fields[col.Key]; ok {
			return v, col.Kind
		}
	}

	// Title match, as an ordered preference (config.TitleFieldKeys states the
	// order and why). Accepting either spelling inside a single `range` over
	// Fields makes the cell depend on map order whenever both are present.
	//
	// Within ONE preference the smallest matching key wins, for the same
	// reason: a warm-cache row can hold two keys differing only by case
	// ("Time" beside "time"), both satisfy the fold, and a bare `range` would
	// show whichever one map order reached first — a different cell on two
	// consecutive starts.
	for _, want := range config.TitleFieldKeys(col.Title) {
		best, found := "", false
		for k := range r.Fields {
			if strings.EqualFold(k, want) && (!found || k < best) {
				best, found = k, true
			}
		}
		if found {
			return r.Fields[best], col.Kind
		}
	}

	// Name fallback: the row's name belongs in the one column that names the
	// row, and nowhere else. A struct-less row (a warm-cache replay, a
	// degraded fetch) leaves every other path-only column with nothing to
	// say, and blank is what it has to say.
	if r.Name != "" && col.Identity {
		return r.Name, domain.KindText
	}

	return "", col.Kind
}

// hasWave2Finding reports whether findings already contains a Wave-2 entry
// (Source prefixed "wave2:"). Used by buildListBody's status-cell override
// to detect when applyWave2ToRow has already mutated r.Findings directly
// (the demo path and the internal/tui fold-layer live path both do this) —
// in that case extractListCells has already derived the correct, possibly
// stacked ("<top> (+N)") status cell from r.Findings, and the single-Finding
// enrichment-store map must not override it.
func hasWave2Finding(findings []domain.Finding) bool {
	for _, f := range findings {
		if strings.HasPrefix(f.Source, "wave2:") {
			return true
		}
	}
	return false
}

// resolveListRowSeverity returns the row's issue-severity tag and its
// pre-resolved colour tag ("healthy", "warning", "broken", "dim", "") so
// RenderList can reproduce the exact lipgloss.Style that View() derives from
// td.ResolveColor(r).
func resolveListRowSeverity(td *resource.ResourceTypeDef, r resource.Resource) (string, string) {
	if td == nil {
		return "", ""
	}
	color := td.ResolveColor(r)
	colorTag := colorToTag(color)
	sev := ""
	if color.IsIssue() {
		sev = "issue"
	}
	return sev, colorTag
}

// colorToTag converts a domain.Color to the string tag carried by ListRow.Color.
func colorToTag(c domain.Color) string {
	switch c {
	case domain.ColorHealthy:
		return "healthy"
	case domain.ColorWarning:
		return "warning"
	case domain.ColorBroken:
		return "broken"
	case domain.ColorDim:
		return "dim"
	}
	return ""
}

// IdentityColumnIndex returns the 0-based index in columns of the type's
// identity column — the one column that names the row. It is the only
// definition of "this is the name column"; nothing may re-derive it from a
// substring of a key, a title or a path.
func IdentityColumnIndex(columns []ColumnDef, td *resource.ResourceTypeDef) int {
	if td != nil && td.IdentityKey != "" {
		for i, c := range columns {
			if c.Key == td.IdentityKey {
				return i
			}
		}
	}
	for i, c := range columns {
		if c.Key == "name" {
			return i
		}
	}
	for i, c := range columns {
		if strings.EqualFold(c.Title, "Name") || (td != nil && strings.EqualFold(c.Title, td.Name)) {
			return i
		}
	}
	return 0
}

// resolveListStatusCol finds the type's declared status column — the one
// naming its lifecycle key, which config.IsStatusColumn is the one answer to.
// Returns -1 when no status column exists. buildListBody uses it to bake the
// issue-Finding Phrase into the status cell so the ViewState is
// render-ready — the TUI does this override at render time, but the web
// renders Cells verbatim, so it must live in the ViewState for both renderers
// (and the enrichment findings map, not the resource's embedded Wave-1
// Findings, is the authoritative source).
func resolveListStatusCol(columns []ColumnDef, td *resource.ResourceTypeDef) int {
	lifecycleKey := "state"
	if td != nil {
		lifecycleKey = td.StatusKey()
	}
	for i, c := range columns {
		if config.IsStatusColumn(c.Key, lifecycleKey) {
			return i
		}
	}
	return -1
}

// ResolveColumnsForType resolves the column set for typeName using this
// controller's viewConfig and fallbackTypeDefs, so that handleSortByCol and
// buildListBody always agree on the column set — and therefore on what key
// "N" maps to.
func (c *Controller) ResolveColumnsForType(typeName string) []ColumnDef {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.resolveColumnsLocked(typeName)
}

// resolveColumnsLocked is the lock-free core of ResolveColumnsForType, and the
// controller's single answer to "what are this type's list columns". Callers
// MUST already hold c.mu — SaveColumnsForType runs under the caller's write
// lock, and Go's RWMutex is not reentrant.
func (c *Controller) resolveColumnsLocked(typeName string) []ColumnDef {
	_, columns := c.listColumnsAndTypeLocked(typeName)
	return columns
}

// listColumnsAndTypeLocked resolves a screen's typeDef and its column set
// together, because they are one answer: the columns come FROM the typeDef.
// Resolving them apart would let a screen render one type's columns and
// filter with another's. Callers MUST already hold c.mu.
func (c *Controller) listColumnsAndTypeLocked(typeName string) (*resource.ResourceTypeDef, []ColumnDef) {
	td := c.typeDefForLocked(typeName)
	return td, resolveListColumnsForBuild(c.viewConfig, typeName, td)
}

// typeDefForLocked resolves the typeDef behind a short name: a registered
// fallback first (a test or a host may override a catalog type), then the
// catalog parent, then the registered child. The child rung is load-bearing —
// internal/tui's app_stack and views/resourcelist both reach the column
// resolver with a ShortName that may be a child's, and a child that resolves
// no typeDef resolves no columns, so the column a sort names is never found.
//
// It is the ONE resolution a screen gets. The columns it renders, the columns
// its filter compares, the classifier its issue count asks and the child key
// its footer offers all come from this typeDef, so a screen cannot render one
// type's columns and filter with another's. Callers MUST already hold c.mu.
func (c *Controller) typeDefForLocked(shortName string) *resource.ResourceTypeDef {
	if fv, ok := c.fallbackTypeDefs[shortName]; ok {
		return &fv
	}
	if td := resource.FindResourceType(shortName); td != nil {
		return td
	}
	return resource.GetChildType(shortName)
}

// SortColKey is the one identifier a sort names a column by. Both directions
// of the list-view cache round trip ask here — leaving a list translates the
// active sort's key into the column's index, re-entering translates the index
// back into a key — so a key saved on one side always finds the same column on
// the other. A second spelling anywhere means a sort the operator set is
// dropped without a word when they come back to the list.
//
// The key is the column's Key, or its Title when it has none. Path is not in
// the formula: two columns of one view legitimately read the same RawStruct
// path (sns shows a topic's ARN under both "Topic Name" and "Topic ARN"), so a
// path names a column ambiguously, while a title is a view file's YAML mapping
// key and is unique by construction.
func (c ColumnDef) SortColKey() string {
	if c.Key != "" {
		return c.Key
	}
	return c.Title
}

// SortColIndex returns the index in columns of the column SortColKey names, or
// -1 when no column answers to key.
func SortColIndex(columns []ColumnDef, key string) int {
	if key == "" {
		return -1
	}
	for i, c := range columns {
		if c.SortColKey() == key {
			return i
		}
	}
	return -1
}
