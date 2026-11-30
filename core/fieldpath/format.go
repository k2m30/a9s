// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package fieldpath

import (
	"fmt"
	"reflect"
	"strconv"
	"time"

	"github.com/k2m30/a9s/v3/core/domain"
)

// FormatValue auto-formats a reflect.Value based on its Go type. A time and a
// bool read the way domain.FormatValue renders them, so a value read off a
// struct and the same value read out of Fields read alike.
func FormatValue(val reflect.Value) string {
	if !val.IsValid() {
		return ""
	}

	if val.Kind() == reflect.Pointer {
		if val.IsNil() {
			return ""
		}
		return FormatValue(val.Elem())
	}

	// time.Time is checked BEFORE Kind-based dispatch, since time.Time is a struct.
	if val.Type() == reflect.TypeFor[time.Time]() {
		t := val.Interface().(time.Time)
		if t.IsZero() {
			return ""
		}
		return domain.FormatTime(t)
	}

	if val.Kind() == reflect.Bool {
		return domain.FormatValue(domain.KindBool, strconv.FormatBool(val.Bool()), time.Time{})
	}

	if val.Kind() == reflect.String {
		return val.String()
	}

	switch val.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return fmt.Sprintf("%d", val.Int())
	}

	switch val.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprintf("%d", val.Uint())
	}

	switch val.Kind() {
	case reflect.Float32:
		return strconv.FormatFloat(val.Float(), 'f', -1, 32)
	case reflect.Float64:
		return strconv.FormatFloat(val.Float(), 'f', -1, 64)
	}

	return fmt.Sprintf("%v", val.Interface())
}
