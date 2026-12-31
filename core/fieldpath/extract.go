// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fieldpath

import (
	"fmt"
	"maps"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/k2m30/a9s/v3/core/jsonyaml"
)

// ExtractValue navigates a struct using a dot-separated path matched against JSON tags.
func ExtractValue(obj any, dotPath string) (reflect.Value, error) {
	segments := strings.Split(dotPath, ".")
	current := reflect.ValueOf(obj)

	for _, seg := range segments {
		for current.Kind() == reflect.Pointer {
			if current.IsNil() {
				return reflect.Value{}, fmt.Errorf("nil pointer at segment %q", seg)
			}
			current = current.Elem()
		}

		if current.Kind() != reflect.Struct {
			return reflect.Value{}, fmt.Errorf("expected struct at segment %q, got %v", seg, current.Kind())
		}

		next, ok := resolveField(current, seg)
		if !ok {
			return reflect.Value{}, fmt.Errorf("no field matching %q", seg)
		}
		current = next
	}

	return current, nil
}

// resolveField finds seg on a struct value: JSON tag first, then field name
// (case-insensitive; AWS SDK Go v2 structs have no JSON tags, so name
// matching is essential), then recursively inside exported anonymous
// embedded structs — Go/encoding-json promotion semantics, so enrichment
// wrappers stay transparent to path extraction. Direct fields always win
// over promoted ones.
func resolveField(current reflect.Value, seg string) (reflect.Value, bool) {
	t := current.Type()
	for i := 0; i < t.NumField(); i++ {
		if !t.Field(i).IsExported() {
			continue
		}
		tag := t.Field(i).Tag.Get("json")
		if tag != "" && strings.Split(tag, ",")[0] == seg {
			return current.Field(i), true
		}
	}
	for i := 0; i < t.NumField(); i++ {
		// Unexported fields never match: a case-insensitive segment hit on
		// one would hand back a read-only value that panics on Interface().
		if !t.Field(i).IsExported() {
			continue
		}
		if strings.EqualFold(t.Field(i).Name, seg) {
			return current.Field(i), true
		}
	}
	for i := 0; i < t.NumField(); i++ {
		// encoding/json promotes exported fields through anonymous embeds of
		// unexported struct types too, so no IsExported gate here.
		if !promotesInline(t.Field(i)) {
			continue
		}
		fv := current.Field(i)
		for fv.Kind() == reflect.Pointer {
			if fv.IsNil() {
				break
			}
			fv = fv.Elem()
		}
		if fv.Kind() != reflect.Struct {
			continue
		}
		if v, ok := resolveField(fv, seg); ok {
			return v, true
		}
	}
	return reflect.Value{}, false
}

// isScalar reports whether a reflect.Value holds a scalar type.
func isScalar(val reflect.Value) bool {
	if val.Type() == reflect.TypeFor[time.Time]() {
		return true
	}
	switch val.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return true
	}
	return false
}

// ExtractScalar extracts a scalar value as a formatted string.
// Returns "" for non-scalar types (slices, maps, structs), errors, or nil pointers.
func ExtractScalar(obj any, dotPath string) string {
	val, err := ExtractValue(obj, dotPath)
	if err != nil {
		return ""
	}

	for val.Kind() == reflect.Pointer {
		if val.IsNil() {
			return ""
		}
		val = val.Elem()
	}

	if !isScalar(val) {
		return ""
	}

	return FormatValue(val)
}

// ExtractFirstListScalar walks dotPath and returns the first scalar found,
// transparently indexing into slices (picking element 0 at each list
// segment). Returns "" on nil pointers, empty slices, or missing fields.
//
// Intended for operators of scalar-on-list navigable field paths like
// "VpcSecurityGroups.VpcSecurityGroupId" where the slice always has ≥ 1
// element carrying the target ID.
//
// CONTRACT: This function returns only the FIRST element of any slice
// encountered. It must not be used where all list elements are needed.
func ExtractFirstListScalar(obj any, dotPath string) string {
	segments := strings.Split(dotPath, ".")
	current := reflect.ValueOf(obj)

	for _, seg := range segments {
		for current.Kind() == reflect.Pointer {
			if current.IsNil() {
				return ""
			}
			current = current.Elem()
		}
		for current.Kind() == reflect.Slice || current.Kind() == reflect.Array {
			if current.Len() == 0 {
				return ""
			}
			current = current.Index(0)
			for current.Kind() == reflect.Pointer {
				if current.IsNil() {
					return ""
				}
				current = current.Elem()
			}
		}
		if current.Kind() != reflect.Struct {
			return ""
		}

		next, ok := resolveField(current, seg)
		if !ok {
			return ""
		}
		current = next
	}

	// Final: dereference any remaining pointers, index any remaining slices,
	// then format as scalar.
	for current.Kind() == reflect.Pointer {
		if current.IsNil() {
			return ""
		}
		current = current.Elem()
	}
	for current.Kind() == reflect.Slice || current.Kind() == reflect.Array {
		if current.Len() == 0 {
			return ""
		}
		current = current.Index(0)
		for current.Kind() == reflect.Pointer {
			if current.IsNil() {
				return ""
			}
			current = current.Elem()
		}
	}
	if !isScalar(current) {
		return ""
	}
	// A scalar is one cell: a value of several lines reads as one.
	return strings.ReplaceAll(strings.TrimRight(FormatValue(current), "\n"), "\n", " ")
}

// ExtractSubtree extracts a value and returns it as a formatted string (scalar)
// or YAML (struct/slice/map).
func ExtractSubtree(obj any, dotPath string) string {
	val, err := ExtractValue(obj, dotPath)
	if err != nil {
		// Fallback for paths that traverse slices without explicit indexes,
		// e.g. "SecurityGroups.GroupId" on []GroupIdentifier.
		if vals := extractMultiScalars(reflect.ValueOf(obj), strings.Split(dotPath, ".")); len(vals) > 0 {
			return strings.Join(vals, "\n")
		}
		return ""
	}

	// Dereference pointer and interface wrappers (e.g., fields of type `any`
	// containing a map[string]any from JSON unmarshal).
	viaInterface := false
	for val.Kind() == reflect.Pointer || val.Kind() == reflect.Interface {
		if val.IsNil() {
			return ""
		}
		viaInterface = viaInterface || val.Kind() == reflect.Interface
		val = val.Elem()
	}

	// Scalar types: format directly (but try JSON parsing for strings first)
	if isScalar(val) {
		if val.Kind() == reflect.String {
			if parsed := tryParseJSON(val.String()); parsed != nil {
				out, err := yaml.Marshal(detailDoc(parsed))
				if err == nil {
					return strings.TrimRight(string(out), "\n")
				}
			}
		}
		return FormatValue(val)
	}

	// Struct, slice, map: convert to exported-fields-only map before YAML marshal.
	// AWS SDK structs contain unexported fields that cause yaml.Marshal to panic.
	switch val.Kind() {
	case reflect.Struct, reflect.Slice, reflect.Map:
		var safe any
		if viaInterface && val.Kind() != reflect.Struct {
			safe = detailDoc(val.Interface())
		} else {
			safe = detailValue(toSafeValue(val, true))
		}
		if safe == nil {
			return ""
		}
		out, err := yaml.Marshal(safe)
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(out), "\n")
	}

	return FormatValue(val)
}

// jsonDoc marks, in the tree the detail builds, a JSON document: one carried
// in a string, or one an enricher stored in a field typed any. A document is
// shown as written, so no SDK "not set" rule reaches inside it.
type jsonDoc struct{ v any }

// detailValue is v as a nested detail row shows it, built as a new tree so
// the struct behind the row is never changed. A bool and a time.Time take the
// form a top-level row gives them (FormatValue: Yes/No, the minute), written
// as a plain scalar, so a nested line is formatted once. A zero Quantity beside
// an empty Items list is left out, with a map that leaves empty: AWS wraps a
// list as {Quantity, Items} and the SDK fills in Quantity: 0 when the list is
// unset. The rule is for SDK values: a jsonDoc keeps every key and every empty
// container (detailDoc). The YAML view, built from ToSafeValue alone, keeps
// that Quantity.
func detailValue(v any) any {
	switch x := v.(type) {
	case jsonDoc:
		return detailDoc(x.v)
	case bool, time.Time:
		return &yaml.Node{Kind: yaml.ScalarNode, Value: FormatValue(reflect.ValueOf(x))}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, sub := range x {
			kept := detailValue(sub)
			if sub != nil && kept == nil {
				continue
			}
			out[k] = kept
		}
		if q, ok := out["Quantity"]; ok && q == int64(0) && out["Items"] == nil {
			delete(out, "Quantity")
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		var out []any
		for _, el := range x {
			if kept := detailValue(el); kept != nil {
				out = append(out, kept)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return v
}

func detailDoc(v any) any {
	switch x := v.(type) {
	case jsonDoc:
		return detailDoc(x.v)
	case bool, time.Time:
		return detailValue(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, sub := range x {
			out[k] = detailDoc(sub)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, el := range x {
			out[i] = detailDoc(el)
		}
		return out
	}
	return v
}

// extractMultiScalars walks a dot path and supports traversing slices/arrays
// without explicit indices. It returns all scalar leaf values found.
func extractMultiScalars(v reflect.Value, segments []string) []string {
	for v.IsValid() && v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if !v.IsValid() {
		return nil
	}

	if len(segments) == 0 {
		if isScalar(v) {
			return []string{FormatValue(v)}
		}
		if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
			var out []string
			for i := 0; i < v.Len(); i++ {
				out = append(out, extractMultiScalars(v.Index(i), segments)...)
			}
			return out
		}
		return nil
	}

	seg := segments[0]
	switch v.Kind() {
	case reflect.Struct:
		if fv, ok := resolveField(v, seg); ok {
			return extractMultiScalars(fv, segments[1:])
		}
		return nil
	case reflect.Slice, reflect.Array:
		var out []string
		for i := 0; i < v.Len(); i++ {
			out = append(out, extractMultiScalars(v.Index(i), segments)...)
		}
		return out
	default:
		return nil
	}
}

// promotesInline reports whether a struct field merges into its parent's
// map the way encoding/json promotes it: anonymous, a struct (or pointer to
// one — an anonymous named map type stays a named field, like encoding/json
// treats it), and neither renamed nor excluded by an explicit json tag.
func promotesInline(f reflect.StructField) bool {
	if !f.Anonymous {
		return false
	}
	ft := f.Type
	for ft.Kind() == reflect.Pointer {
		ft = ft.Elem()
	}
	if ft.Kind() != reflect.Struct {
		return false
	}
	tag := f.Tag.Get("json")
	if tag == "" {
		return true
	}
	if tag == "-" {
		return false
	}
	return strings.Split(tag, ",")[0] == ""
}

// ToSafeValue recursively converts a reflect.Value into a representation
// that only contains exported fields, safe for yaml.Marshal. It is the one
// value conversion of the YAML view and of nested detail rows, and types each
// scalar by its Go kind: a number stays a number (an integral float as an
// integer, any other float in plain decimal, never exponent form), a bool a
// bool, a time.Time an RFC 3339 instant at the precision it holds.
//
// What is left out: a nil pointer or interface, an empty string, slice or map,
// a zero time.Time, and a struct left with no fields. Every false or 0 is
// kept: the SDK gives a non-pointer field its zero value both when AWS states
// it and when the response omits it, the two cannot be told apart here, and
// the JSON view of the same struct shows it.
func ToSafeValue(val reflect.Value) any {
	return toSafeValue(val, false)
}

func toSafeValue(val reflect.Value, docs bool) any {
	for val.Kind() == reflect.Pointer {
		if val.IsNil() {
			return nil
		}
		val = val.Elem()
	}

	switch val.Kind() {
	case reflect.Struct:
		if val.Type() == reflect.TypeFor[time.Time]() && val.CanInterface() {
			if ts := val.Interface().(time.Time); !ts.IsZero() {
				return ts
			}
			return nil
		}
		if isScalar(val) {
			return FormatValue(val)
		}
		m := make(map[string]any)
		t := val.Type()
		// Two passes: anonymous embedded structs promote into the parent map
		// first (mirroring encoding/json, which the JSON view marshals with),
		// so the outer struct's named fields win any key collision regardless
		// of declaration order. Without this the YAML and JSON views render
		// the same RawStruct in two different shapes.
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			// No IsExported gate on this pass: reflect reports an anonymous
			// field as unexported when the embedded TYPE's name is unexported,
			// yet encoding/json still promotes that type's own exported fields
			// — and resolveField resolves them. Gating here would render the
			// same RawStruct in two different shapes across the YAML and JSON
			// views, the divergence this two-pass promotion exists to prevent.
			if !promotesInline(field) {
				continue
			}
			fv := val.Field(i)
			if isNilOrEmpty(fv) {
				continue
			}
			switch sv := toSafeValue(fv, docs).(type) {
			case map[string]any:
				maps.Copy(m, sv)
			case nil:
			default:
				if sv != "" {
					m[field.Name] = sv
				}
			}
		}
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			if !field.IsExported() || promotesInline(field) {
				continue
			}
			fv := val.Field(i)
			if isNilOrEmpty(fv) {
				continue
			}
			name := field.Name
			if tag := field.Tag.Get("json"); tag != "" && tag != "-" {
				if n := strings.Split(tag, ",")[0]; n != "" {
					name = n
				}
			}
			if sv := toSafeValue(fv, docs); sv != nil && sv != "" {
				m[name] = sv
			}
		}
		if len(m) == 0 {
			return emptyChoice(val)
		}
		return m

	case reflect.Slice:
		if val.Len() == 0 {
			return nil
		}
		// A blob that is text reads as that text, not as one number per byte.
		if val.Type().Elem().Kind() == reflect.Uint8 && utf8.Valid(val.Bytes()) {
			return string(val.Bytes())
		}
		// Detect []{Key, Value} pattern (AWS tag slices) and flatten to a map.
		if flat := tryFlattenKeyValueSlice(val); flat != nil {
			return flat
		}
		var result []any
		for i := 0; i < val.Len(); i++ {
			sv := toSafeValue(val.Index(i), docs)
			if sv != nil {
				result = append(result, sv)
			}
		}
		if len(result) == 0 {
			return nil
		}
		return result

	case reflect.Map:
		if val.Len() == 0 {
			return nil
		}
		m := make(map[string]any)
		for _, key := range val.MapKeys() {
			m[fmt.Sprintf("%v", key.Interface())] = toSafeValue(val.MapIndex(key), docs)
		}
		return m

	default:
		switch val.Kind() {
		case reflect.Bool:
			return val.Bool()
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return val.Int()
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return val.Uint()
		case reflect.Float32, reflect.Float64:
			return safeFloat(val)
		}
		if isScalar(val) {
			if val.Kind() == reflect.String {
				if parsed := tryParseJSON(val.String()); parsed != nil {
					if docs {
						return jsonDoc{parsed}
					}
					return parsed
				}
			}
			return FormatValue(val)
		}
		if val.CanInterface() {
			if docs && val.Kind() == reflect.Interface {
				return jsonDoc{val.Interface()}
			}
			return val.Interface()
		}
		return fmt.Sprintf("%v", val)
	}
}

// emptyChoice is the name of the one member set on a struct that says nothing
// else: AWS states a choice by which member is there, and the chosen one may
// have nothing in it, as WAF's {"Block": {}} has. nil for any other struct.
func emptyChoice(val reflect.Value) any {
	var chosen []string
	for i := range val.NumField() {
		f := val.Field(i)
		if val.Type().Field(i).IsExported() && f.Kind() == reflect.Pointer && !f.IsNil() && f.Elem().Kind() == reflect.Struct {
			chosen = append(chosen, val.Type().Field(i).Name)
		}
	}
	if len(chosen) != 1 {
		return nil
	}
	return chosen[0]
}

// safeFloat is a float in the form yaml.Marshal writes as a plain number: an
// integral value as an int64, any other finite value as a float node in plain
// decimal, because yaml.Marshal itself switches to exponent form for large
// magnitudes.
func safeFloat(val reflect.Value) any {
	f := val.Float()
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return f
	}
	if f == math.Trunc(f) && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: strconv.FormatFloat(f, 'f', -1, val.Type().Bits())}
}

func isNilOrEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		return v.IsNil()
	case reflect.Slice, reflect.Map:
		return v.IsNil() || v.Len() == 0
	case reflect.String:
		return v.Len() == 0
	default:
		return false
	}
}

// tryFlattenKeyValueSlice inspects a slice whose elements are all structs with
// exactly two fields named "Key" and "Value". When that shape matches AND the
// keys are unique, returns a map[string]any of Key→Value so YAML renders AWS
// tag slices as a flat map (`TagList: { Component: eu, Name: main }`) instead
// of the verbose struct-form (`TagList: [- Key: Component, Value: eu]`).
// Returns nil when the shape does not match OR the slice contains duplicate
// keys — callers fall back to the generic slice-of-any path.
//
// Duplicate-key rule: if two entries share a Key, the slice is left unflattened
// so downstream consumers (detail view's `flattenTagItems`, YAML struct-form
// output) preserve both values. A map cannot represent duplicate keys without
// silently dropping data — the "degrade honestly" rule in docs/architecture.md
// applies here. Duplicates are rare in AWS tag data but possible; when they
// occur the honest answer is to not flatten.
func tryFlattenKeyValueSlice(val reflect.Value) map[string]any {
	et := val.Type().Elem()
	for et.Kind() == reflect.Pointer {
		et = et.Elem()
	}
	if et.Kind() != reflect.Struct {
		return nil
	}
	// Count exported fields only — AWS SDK structs embed unexported noSmithyDocumentSerde.
	exportedCount := 0
	for _, f := range reflect.VisibleFields(et) {
		if f.IsExported() {
			exportedCount++
		}
	}
	if exportedCount != 2 {
		return nil
	}
	keyField, hasKey := et.FieldByName("Key")
	valField, hasVal := et.FieldByName("Value")
	if !hasKey || !hasVal {
		return nil
	}
	// Require pointer-to-string fields (*string), not plain string.
	// AWS SDK Go v2 tag types use *string consistently; plain string fields
	// belong to user-defined structs that should not be flattened.
	isPtrString := func(t reflect.Type) bool {
		return t.Kind() == reflect.Pointer && t.Elem().Kind() == reflect.String
	}
	if !isPtrString(keyField.Type) || !isPtrString(valField.Type) {
		return nil
	}

	out := make(map[string]any, val.Len())
	for i := 0; i < val.Len(); i++ {
		ev := val.Index(i)
		for ev.Kind() == reflect.Pointer {
			if ev.IsNil() {
				return nil
			}
			ev = ev.Elem()
		}
		k, ok := stringFieldValue(ev.FieldByName("Key"))
		if !ok {
			continue
		}
		if _, dup := out[k]; dup {
			// Duplicate key — preserve both entries by refusing to flatten.
			return nil
		}
		// Preserve nil Values as YAML null rather than silently coercing to
		// the empty string — "no value set" and "value is empty string" are
		// distinct.
		if v, vok := stringFieldValue(ev.FieldByName("Value")); vok {
			out[k] = v
		} else {
			out[k] = nil
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// stringFieldValue reads a string value from `string` or `*string` fields.
// Returns ("", false) if the value is an unset pointer.
func stringFieldValue(fv reflect.Value) (string, bool) {
	for fv.Kind() == reflect.Pointer {
		if fv.IsNil() {
			return "", false
		}
		fv = fv.Elem()
	}
	if fv.Kind() != reflect.String {
		return "", false
	}
	return fv.String(), true
}

// tryParseJSON attempts to parse s as JSON. Returns the parsed structure
// (map/slice/scalar) on success, or nil on failure.
// Only attempts parsing if s starts with '{' or '[' (quick rejection for non-JSON strings).
// Numbers decode as json.Number, not float64 — a plain Unmarshal into any
// silently rounds integers above 2^53 (9007199254740993 → ...992), corrupting
// policy documents and templates on render/copy.
func tryParseJSON(s string) any {
	s = strings.TrimSpace(s)
	if len(s) == 0 || (s[0] != '{' && s[0] != '[') {
		return nil
	}
	// Ordinary numbers go back to int64/float64 so rendering is unchanged;
	// only integers that fit no lossless native type stay json.Number.
	parsed, ok := jsonyaml.ParseStrict(s)
	if !ok {
		return nil
	}
	return parsed
}

// FieldItem is one rendered line from the structured detail extraction pipeline.
type FieldItem struct {
	Path        string // original path key (e.g., "VpcId", "SecurityGroups")
	Key         string // display key (typically = Path for top-level)
	Value       string // rendered value (empty for section headers)
	IsHeader    bool   // true when value is multi-line (section header line)
	IsSubField  bool   // true for lines indented under a section header
	IndentLevel int    // 0 = top-level, 1 = sub-field
	IsNavigable bool   // true when FieldPath matches a NavigableField
	TargetType  string // non-empty when IsNavigable (e.g., "vpc")
	IsSection   bool   // true for ct-events top-level section headers (ACTOR/ACTION/TARGET/CONTEXT/...)
	// Used only by the ct-events detail view branch; inert for all other resource types.
	ColorTier string // severity tier for value coloring ("ct-info"|"ct-attention"|"ct-danger")
	// Set only on the Event row in ACTION by ct-events. Empty string falls through to neutral DetailVal.
	NavID string // Navigation ID override — used by ct-events Principal rows where the display Value is the
	// full ARN but navigation needs the bare name. Inert when empty.
	IsSpacer bool // when true, render as a blank line; all other fields ignored.
	// Text is the whole value a row of a several-line text is a part of, which
	// copy hands over from any of its rows.
	Text string
}

// ToSnakeCase converts PascalCase to snake_case: "InstanceId" → "instance_id".
func ToSnakeCase(s string) string {
	var result strings.Builder
	for i, r := range s {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				result.WriteByte('_')
			}
			result.WriteRune(r + 32) // toLower
		} else {
			result.WriteRune(r)
		}
	}
	return result.String()
}

// ExtractFieldList builds a structured []FieldItem for the given field paths.
//
// For each path in paths:
//  1. When obj is non-nil, the value is ExtractSubtree(obj, path) and fields
//     is not read: a value only the fetcher computes is a key-form detail
//     field, which the caller reads from Fields itself.
//  2. When obj is nil (a cache-replayed or degraded row), the fields map is
//     read: case-insensitive, then snake_case; then the key pathKeys maps
//     the path to (the type's ReplayKeys, and the key the save wrote a list
//     column's struct value under, projection.StorageKey); then dotted
//     sub-keys. pathKeys holds only columns that read their path from the
//     struct, so a column whose key a fetcher fills with a different fact
//     (secrets' status column names the path Name) is not in it.
//  3. If still empty, set Value = "-"
//
// If the extracted value contains "\n" (multi-line — struct/slice/map from ExtractSubtree):
//   - Emit one header FieldItem{Path: path, Key: path, IsHeader: true, Value: ""}
//   - Then one sub-field FieldItem per line: {Path: path, Key: lineContent, IsSubField: true, IndentLevel: 1}
//
// A string value AWS holds on several lines is one FieldItem that keeps them;
// the detail splits it into rows.
//
// For scalar values:
//   - Emit one FieldItem{Path: path, Key: path, Value: value}
//
// Check navigable map for IsNavigable/TargetType annotation on top-level scalar items.
//
// Always returns a non-nil slice (empty []FieldItem{} for empty paths).
func ExtractFieldList(obj any, fields map[string]string, paths []string, navigable, pathKeys map[string]string) []FieldItem {
	if len(paths) == 0 {
		return []FieldItem{}
	}
	if v := reflect.ValueOf(obj); v.Kind() == reflect.Pointer && v.IsNil() {
		obj = nil
	}
	var items []FieldItem
	for _, path := range paths {
		val := ""
		nonScalarFromObj := false
		nonScalarFromFields := false
		asWritten := false
		if obj == nil && len(fields) > 0 {
			for k, v := range fields {
				if strings.EqualFold(k, path) {
					val = v
					break
				}
			}
			if val == "" {
				snakeKey := ToSnakeCase(path)
				if v, ok := fields[snakeKey]; ok {
					val = v
				}
			}
			if key, ok := pathKeys[path]; ok && val == "" {
				val = fields[key]
			}
			if nested := extractNestedFieldLines(fields, path); len(nested) > 0 {
				nonScalarFromFields = true
				val = strings.Join(nested, "\n")
			}
		}
		if obj != nil {
			val = ExtractSubtree(obj, path)
			if val != "" {
				if rv, err := ExtractValue(obj, path); err == nil {
					for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
						if rv.IsNil() {
							break
						}
						rv = rv.Elem()
					}
					nonScalarFromObj = !isScalar(rv)
					asWritten = rv.Kind() == reflect.String && rv.String() == val
				}
			}
		}
		if val == "" {
			val = "-"
		}

		// Check navigability for this path — only when a real value exists.
		// Absent values ("-") must not be navigable (dead affordance).
		targetType := ""
		isNavigable := false
		if navigable != nil && val != "-" && val != "" {
			if tt, ok := navigable[path]; ok {
				targetType = tt
				isNavigable = true
			}
		}

		// Multi-line (or non-scalar single-line YAML) → header + sub-fields.
		if (!asWritten && strings.Contains(val, "\n")) || (nonScalarFromObj && val != "-") || (nonScalarFromFields && val != "-") {
			items = append(items, FieldItem{
				Path:     path,
				Key:      path,
				Value:    "",
				IsHeader: true,
			})
			lines := strings.Split(val, "\n")
			if len(lines) == 1 {
				// Single-line YAML object, e.g. "Arn: arn:..."
				lines = []string{val}
			}
			for _, line := range lines {
				leading := len(line) - len(strings.TrimLeft(line, " "))
				level := leading/2 + 1 // 1 = first-level sub-field, 2 = nested, etc.
				items = append(items, FieldItem{
					Path:        path,
					Key:         line,
					Value:       line,
					IsSubField:  true,
					IndentLevel: level,
				})
			}
		} else {
			items = append(items, FieldItem{
				Path:        path,
				Key:         path,
				Value:       val,
				IsNavigable: isNavigable,
				TargetType:  targetType,
			})
		}
	}
	return items
}

type nestedFieldLine struct {
	index int
	key   string
	value string
}

// extractNestedFieldLines expands dotted map keys under a section path.
//
// For array-indexed keys (e.g., SecurityGroups.GroupId.0), produces YAML
// list-of-objects format with "- " markers and 2-space nesting per item:
//
//   - GroupId: sg-xxx
//     GroupName: my-group
//   - GroupId: sg-yyy
//     GroupName: another-group
//
// For non-indexed keys (e.g., IamInstanceProfile.Arn), produces flat lines:
//
//	Arn: arn:...
//	Id: AIPA...
func extractNestedFieldLines(fields map[string]string, path string) []string {
	prefix := path + "."
	var lines []nestedFieldLine
	hasNumericIndex := false
	for k, v := range fields {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		rest := strings.TrimPrefix(k, prefix)
		if rest == "" {
			continue
		}
		parts := strings.Split(rest, ".")
		key := parts[0]
		if key == "" {
			continue
		}
		idx := 0
		for _, p := range parts[1:] {
			if n, err := strconv.Atoi(p); err == nil {
				idx = n
				hasNumericIndex = true
				break
			}
		}
		lines = append(lines, nestedFieldLine{index: idx, key: key, value: v})
	}
	if len(lines) == 0 {
		return nil
	}
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].index != lines[j].index {
			return lines[i].index < lines[j].index
		}
		return lines[i].key < lines[j].key
	})
	if !hasNumericIndex {
		// Single object: flat key-value lines (no list markers).
		out := make([]string, 0, len(lines))
		for _, l := range lines {
			out = append(out, l.key+": "+l.value)
		}
		return out
	}
	// Array of objects: group by index, emit YAML list format.
	out := make([]string, 0, len(lines))
	currentIdx := -1
	firstInGroup := true
	for _, l := range lines {
		if l.index != currentIdx {
			currentIdx = l.index
			firstInGroup = true
		}
		if firstInGroup {
			out = append(out, "- "+l.key+": "+l.value)
			firstInGroup = false
		} else {
			out = append(out, "  "+l.key+": "+l.value)
		}
	}
	return out
}
