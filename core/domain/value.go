// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package domain

import (
	"cmp"
	"fmt"
	"strconv"
	"time"
)

// Kind is what a column's value is. Fields holds a value of a kind in its
// machine form, the form the cache stores, the sort compares and a colour rule
// or a finding reads; FormatValue turns it into text at the exit of the cell
// and of the detail row, and nowhere else.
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
//	ref       the ARN or ID                   as is
//
// A time, an age, a size, a duration, a count or a bool that is not there
// reads NotApplicable; text, an enum and a ref that are not there read blank.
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
	KindRef      Kind = "ref"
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
		case KindText, KindEnum, KindRef:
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
// an age youngest first, a size, a duration or a count by number. A value that
// does not read as its kind (an empty one, a lower bound such as "150+") sorts
// before every value that does; two such values, and text, compare as numbers
// when both are numbers and as text otherwise.
func CompareValues(k Kind, a, b string) int {
	switch k {
	case KindTime, KindAge:
		ta, ea := time.Parse(time.RFC3339, a)
		tb, eb := time.Parse(time.RFC3339, b)
		if ea == nil && eb == nil {
			if k == KindAge {
				return tb.Compare(ta)
			}
			return ta.Compare(tb)
		}
		if c := compareParsed(ea == nil, eb == nil); c != 0 {
			return c
		}
	case KindBytes, KindDuration, KindCount:
		_, ea := strconv.ParseFloat(a, 64)
		_, eb := strconv.ParseFloat(b, 64)
		if c := compareParsed(ea == nil, eb == nil); c != 0 {
			return c
		}
	}
	if fa, err := strconv.ParseFloat(a, 64); err == nil {
		if fb, err := strconv.ParseFloat(b, 64); err == nil {
			return cmp.Compare(fa, fb)
		}
	}
	return cmp.Compare(a, b)
}

func compareParsed(aOK, bOK bool) int {
	switch {
	case aOK && !bOK:
		return 1
	case !aOK && bOK:
		return -1
	}
	return 0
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
		if v < unit || suffix == "TB" {
			if v == float64(int64(v)) {
				return fmt.Sprintf("%d %s", int64(v), suffix)
			}
			return fmt.Sprintf("%.1f %s", v, suffix)
		}
	}
	return ""
}

// formatDuration renders a duration in its two largest units.
func formatDuration(d time.Duration) string {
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
