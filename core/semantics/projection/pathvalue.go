// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package projection

import (
	"reflect"
	"strconv"
	"time"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/fieldpath"
)

// PathValue reads the scalar at path in obj in its machine form, with the
// kind its SDK type states (catalog.KindOfType). A path that resolves to no
// scalar reads "" with the kind of whatever it resolved to.
func PathValue(obj any, path string) (string, domain.Kind) {
	v, err := fieldpath.ExtractValue(obj, path)
	if err != nil {
		return "", domain.KindText
	}
	t := v.Type()
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	kind := catalog.KindOfType(t)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "", kind
		}
		v = v.Elem()
	}
	switch kind {
	case domain.KindTime:
		if at := v.Interface().(time.Time); !at.IsZero() {
			return domain.TimeValue(at), kind
		}
		return "", kind
	case domain.KindBool:
		return strconv.FormatBool(v.Bool()), kind
	}
	return fieldpath.ExtractScalar(obj, path), kind
}
