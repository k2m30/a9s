// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package catalog

import (
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/k2m30/a9s/v3/core/domain"
)

// CellPath reports whether a list cell can read path from a row of this
// type: on at least one RowTypes struct, every segment names a field the way
// fieldpath.ExtractValue resolves one, no segment crosses a slice or a map,
// and the leaf is a scalar. Any other path renders blank on every row.
func (d ResourceTypeDef) CellPath(path string) bool {
	for _, rt := range d.RowTypes {
		if _, ok := scalarLeaf(rt, path); ok {
			return true
		}
	}
	return false
}

// PathKind is the kind of the value path reads, stated by the SDK leaf type on
// the first RowTypes struct that resolves it: a time.Time is a time, a bool a
// bool, an integer a count, and a named string type with a Values method an
// enum. Anything else, and a path no RowTypes struct resolves, is text.
func (d ResourceTypeDef) PathKind(path string) domain.Kind {
	for _, rt := range d.RowTypes {
		if leaf, ok := scalarLeaf(rt, path); ok {
			return KindOfType(leaf)
		}
	}
	return domain.KindText
}

// ColumnKind is the kind of the value a column keyed key with path shows: the
// Kind the type's column of that key declares, else, for a column that reads
// its path, the kind of the SDK leaf. An enum on VerbatimPaths is text. A nil
// d is a column set no type owns, whose kind is text.
func (d *ResourceTypeDef) ColumnKind(key, path string) domain.Kind {
	if d == nil {
		return domain.KindText
	}
	if key != "" {
		for _, c := range d.Columns {
			if c.Key == key && c.Kind != domain.KindText {
				return c.Kind
			}
		}
	}
	if !d.ReadsPath(key, path) {
		return domain.KindText
	}
	return d.VerbatimKind(path, d.PathKind(path))
}

// VerbatimKind is k for a value read at path, except that an enum
// VerbatimPaths names is text.
func (d *ResourceTypeDef) VerbatimKind(path string, k domain.Kind) domain.Kind {
	if _, verbatim := VerbatimPaths[d.ShortName+"/"+path]; verbatim && k == domain.KindEnum {
		return domain.KindText
	}
	return k
}

// KindOfType is the kind of a value of the SDK type t, pointers removed.
func KindOfType(t reflect.Type) domain.Kind {
	if t == reflect.TypeFor[time.Time]() {
		return domain.KindTime
	}
	switch t.Kind() {
	case reflect.Bool:
		return domain.KindBool
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return domain.KindCount
	case reflect.String:
		if _, ok := t.MethodByName("Values"); ok && t.PkgPath() != "" {
			return domain.KindEnum
		}
	}
	return domain.KindText
}

// Produces reports whether key is a Fields key the type's fetcher, its
// Wave 2 enricher or a field alias writes. A column that reads such a key is
// answered by Fields, an empty value included, and reads no path.
func (d ResourceTypeDef) Produces(key string) bool {
	if key == "" {
		return false
	}
	if slices.Contains(d.FieldKeys, key) || slices.Contains(d.IssueEnricherFieldKeys, key) {
		return true
	}
	for _, alias := range d.FieldAliases {
		if alias == key {
			return true
		}
	}
	return false
}

// ReadsPath reports whether a column keyed key reads path from the row's
// struct: it names a path, and its key is none the type produces. The cell,
// the render-time materialization and the save lane all ask it, so a
// produced key is never written from a struct member its producer left
// empty. A nil d is a column set no type owns.
func (d *ResourceTypeDef) ReadsPath(key, path string) bool {
	return path != "" && (d == nil || !d.Produces(key))
}

func scalarLeaf(rt reflect.Type, path string) (reflect.Type, bool) {
	cur := rt
	for seg := range strings.SplitSeq(path, ".") {
		cur = derefType(cur)
		if cur.Kind() != reflect.Struct {
			return nil, false
		}
		next, ok := fieldOfType(cur, seg)
		if !ok {
			return nil, false
		}
		cur = next
	}
	cur = derefType(cur)
	if cur == reflect.TypeFor[time.Time]() {
		return cur, true
	}
	switch cur.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return cur, true
	}
	return nil, false
}

func derefType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// fieldOfType is fieldpath's resolveField on a type: a JSON tag, then the
// exported name under case folding, then a field promoted through an
// anonymous struct embed. active holds the embeds already being searched: a
// type that embeds itself, directly or through another, adds no field the
// outer search has not looked at.
func fieldOfType(st reflect.Type, seg string, active ...reflect.Type) (reflect.Type, bool) {
	for f := range st.Fields() {
		if tag := f.Tag.Get("json"); f.IsExported() && tag != "" && strings.Split(tag, ",")[0] == seg {
			return f.Type, true
		}
	}
	for f := range st.Fields() {
		if f.IsExported() && strings.EqualFold(f.Name, seg) {
			return f.Type, true
		}
	}
	for f := range st.Fields() {
		if !f.Anonymous || strings.Split(f.Tag.Get("json"), ",")[0] != "" {
			continue
		}
		if et := derefType(f.Type); et.Kind() == reflect.Struct && et != st && !slices.Contains(active, et) {
			if ft, ok := fieldOfType(et, seg, slices.Concat(active, []reflect.Type{st})...); ok {
				return ft, true
			}
		}
	}
	return nil, false
}
