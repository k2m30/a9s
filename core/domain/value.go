// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package domain

import (
	"cmp"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Kind is what a column's value is. Fields holds a value of a kind in its
// machine form, the form the cache stores, the sort compares and a colour rule
// or a finding reads; FormatValue turns it into text.
//
//	kind      machine form in Fields          shown as
//	text      the text                        the text, as is
//	time      RFC 3339, UTC                   TimeLayout, in UTC
//	age       RFC 3339, UTC                   5m ago, 3h ago, 2d ago, at the moment it is drawn
//	bytes     decimal integer of bytes        900 B, 1 KB, 1.5 GB, 2 TB (1024 scale)
//	duration  decimal integer of milliseconds 250ms, 9s, 2m 5s, 1h 4m, 3d 2h
//	count     decimal integer                 the integer
//	bool      true / false                    Yes / No
//	enum      the AWS constant                the constant in words
//
// A time, an age, a size, a duration, a count or a bool that is not there
// reads NotApplicable; text and an enum that are not there read blank. A
// count may hold a lower bound, "150+" (resource.FormatTruncated).
type Kind string

const (
	KindText     Kind = ""
	KindTime     Kind = "time"
	KindAge      Kind = "age"
	KindBytes    Kind = "bytes"
	KindDuration Kind = "duration"
	KindCount    Kind = "count"
	KindBool     Kind = "bool"
	KindEnum     Kind = "enum"
)

// TimeLayout is the one shape an instant takes on screen.
const TimeLayout = "2006-01-02 15:04"

// TimeValue is the machine form of an instant.
func TimeValue(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// FormatTime renders an instant in the one layout.
func FormatTime(t time.Time) string {
	return t.UTC().Format(TimeLayout)
}

// DurationValue is the machine form of a duration.
func DurationValue(d time.Duration) string {
	return strconv.FormatInt(d.Milliseconds(), 10)
}

// BytesValue is the machine form of a byte count.
func BytesValue(n int64) string {
	return strconv.FormatInt(n, 10)
}

// FormatValue renders the machine form of a value of kind k. A value that is
// not in the kind's machine form is shown as it is: the kind says how a
// value reads, never what a value of another shape must have meant.
func FormatValue(k Kind, v string, now time.Time) string {
	if v == "" {
		switch k {
		case KindText, KindEnum:
			return ""
		}
		return NotApplicable
	}
	switch k {
	case KindTime:
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return FormatTime(t)
		}
	case KindAge:
		if t, err := time.Parse(time.RFC3339, v); err == nil {
			return formatAge(now.Sub(t))
		}
	case KindBytes:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return formatBytes(n)
		}
	case KindDuration:
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return formatDuration(time.Duration(n) * time.Millisecond)
		}
	case KindBool:
		switch v {
		case "true":
			return "Yes"
		case "false":
			return "No"
		}
	case KindEnum:
		return HumanizeStatusPhrase(v)
	}
	return v
}

// CompareValues orders two machine-form values of kind k: an instant by time,
// an age youngest first, a size, a duration or a count by number, a lower
// bound "N+" just above N, and text as text. A value that does not read as
// its kind (an empty one, "—") sorts before every value that does, and two
// such values compare as text, so the order is a strict weak order on any mix
// of values.
func CompareValues(k Kind, a, b string) int {
	var na, nb float64
	var oka, okb bool
	switch k {
	case KindTime, KindAge:
		ta, ea := time.Parse(time.RFC3339, a)
		tb, eb := time.Parse(time.RFC3339, b)
		na, nb, oka, okb = float64(ta.UnixNano()), float64(tb.UnixNano()), ea == nil, eb == nil
		if k == KindAge {
			na, nb = -na, -nb
		}
	case KindBytes, KindDuration, KindCount:
		na, oka = numberOf(a)
		nb, okb = numberOf(b)
	default:
		return cmp.Compare(a, b)
	}
	switch {
	case oka && okb:
		return cmp.Compare(na, nb)
	case oka:
		return 1
	case okb:
		return -1
	}
	return cmp.Compare(a, b)
}

// numberOf reads a decimal number, a lower bound "N+" as just above N.
func numberOf(s string) (float64, bool) {
	if n, ok := strings.CutSuffix(s, "+"); ok {
		f, err := strconv.ParseFloat(n, 64)
		return f + 0.5, err == nil
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// formatBytes renders a byte count on the 1024 scale.
func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	for _, suffix := range []string{"KB", "MB", "GB", "TB"} {
		v /= unit
		// The unit is chosen on the value as it is printed, so 1023.96 KB
		// reads 1 MB rather than 1024.0 KB.
		if shown := math.Round(v*10) / 10; shown < unit || suffix == "TB" {
			if shown == math.Trunc(shown) {
				return fmt.Sprintf("%d %s", int64(shown), suffix)
			}
			return fmt.Sprintf("%.1f %s", shown, suffix)
		}
	}
	return ""
}

// formatDuration renders a duration in its two largest units; a negative one,
// a clock skew between this host and AWS, reads as zero.
func formatDuration(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

// formatAge renders how long ago an instant was.
func formatAge(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", max(0, int(d.Minutes())))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
