// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package unit_test

import (
	"fmt"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/k2m30/a9s/v3/core/catalog"
	"github.com/k2m30/a9s/v3/core/config"
	"github.com/k2m30/a9s/v3/core/demo"
	"github.com/k2m30/a9s/v3/core/domain"
	"github.com/k2m30/a9s/v3/core/resource"
	"github.com/k2m30/a9s/v3/tests/unit"
)

// t10DevDemoFields is every Fields map the demo produces, by type: each top
// level row with its Wave 2 field updates folded in, and each first-level
// child row.
func t10DevDemoFields(t *testing.T) map[string][]map[string]string {
	t.Helper()
	clients := demo.NewServiceClients()
	_, cache := buildVisibilityTypeCache(t)
	out := map[string][]map[string]string{}
	rows := t9bDemoRows(t)
	byType := map[string][]resource.Resource{}
	for _, r := range rows {
		byType[r.typ] = append(byType[r.typ], r.res)
	}
	for short, rs := range byType {
		updates := map[string]map[string]string{}
		if td := resource.FindResourceType(short); td != nil && td.Wave2 != nil {
			updates = unit.ProbeWave2(t, short, clients, rs, cache).FieldUpdates
		}
		for _, r := range rs {
			f := maps.Clone(r.Fields)
			if f == nil {
				f = map[string]string{}
			}
			maps.Copy(f, updates[r.ID])
			out[short] = append(out[short], f)
		}
	}
	return out
}

var (
	t10DevInteger   = regexp.MustCompile(`^-?\d+\+?$`)
	t10DevAccountID = regexp.MustCompile(`^\d{12}$`)
)

// A key a fetcher or an enricher writes in a machine form other than text
// declares its kind on the type, so the list cell and the detail row of the
// key read it in words and units; an undeclared key would show the machine
// form.
func TestT10Dev_EveryMachineFormKeyDeclaresItsKind(t *testing.T) {
	for short, rows := range t10DevDemoFields(t) {
		td := catalog.FindAny(short)
		if td == nil {
			continue
		}
		keys := map[string][]string{}
		for _, f := range rows {
			for k, v := range f {
				if v != "" {
					keys[k] = append(keys[k], v)
				}
			}
		}
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			vals := keys[k]
			kind := td.ColumnKind(k, "")
			allBool := !slices.ContainsFunc(vals, func(v string) bool { return v != "true" && v != "false" })
			if allBool && kind != domain.KindBool {
				t.Errorf("%s: Fields[%q] holds %q, a bool, but the type declares kind %q", short, k, vals[0], kind)
			}
			if i := slices.IndexFunc(vals, func(v string) bool { _, err := time.Parse(time.RFC3339, v); return err == nil }); i >= 0 && kind != domain.KindTime && kind != domain.KindAge {
				t.Errorf("%s: Fields[%q] holds %q, an instant, but the type declares kind %q", short, k, vals[i], kind)
			}
		}
	}

	for _, w := range []struct {
		short, key string
		want       domain.Kind
	}{
		{"trail", "is_logging", domain.KindBool},
		{"lambda", "code_size", domain.KindBytes},
		{"lambda_invocations", "billed_duration_ms", domain.KindDuration},
		{"lambda_invocations", "init_duration_ms", domain.KindDuration},
		{"lambda_invocations", "restore_duration_ms", domain.KindDuration},
		{"log_events", "ingestion_time", domain.KindTime},
		{"cb_build_logs", "ingestion_time", domain.KindTime},
		{"ecs_svc_logs", "ingestion_time", domain.KindTime},
	} {
		if got := catalog.FindAny(w.short).ColumnKind(w.key, ""); got != w.want {
			t.Errorf("%s: Fields[%q] declares kind %q, want %q", w.short, w.key, got, w.want)
		}
	}
}

// A list column whose every demo value is a whole number is a count, a size
// or a duration, and says so; as text it would sort 10 before 9. An account
// ID is an identifier, not a number.
func TestT10Dev_EveryNumericColumnDeclaresItsKind(t *testing.T) {
	for short, rows := range t10DevDemoFields(t) {
		td := catalog.FindAny(short)
		if td == nil {
			continue
		}
		for _, col := range config.DefaultViewDef(short).List {
			if col.Key == "" || config.IsStatusColumn(col.Key, td.StatusKey()) {
				continue
			}
			seen, numeric := 0, true
			for _, f := range rows {
				if v := f[col.Key]; v != "" {
					seen++
					numeric = numeric && t10DevInteger.MatchString(v) && !t10DevAccountID.MatchString(v)
				}
			}
			switch kind := td.ColumnKind(col.Key, col.Path); {
			case seen > 0 && numeric && kind != domain.KindCount && kind != domain.KindBytes && kind != domain.KindDuration:
				t.Errorf("%s column %q (key %q) holds whole numbers but declares kind %q", short, col.Title, col.Key, kind)
			}
		}
	}
}

// The comparator is a strict weak order on any mix of values a column can
// hold, so a sort never depends on the order the rows arrived in.
func TestT10Dev_TheComparatorIsAStrictWeakOrder(t *testing.T) {
	mixes := map[domain.Kind][]string{
		domain.KindCount:    {"20", "100", "150+", "150", "151", "3", "", "—", "0", "9+"},
		domain.KindBytes:    {"0", "1024", "", "x", "1099511627776", "900"},
		domain.KindDuration: {"125000", "9000", "600000", "", "-"},
		domain.KindTime:     {"2026-01-02T03:04:05Z", "", "2025-12-31T23:59:59Z", "garbage", "2026-01-02T03:04:05Z"},
		domain.KindAge:      {"2026-11-30T12:00:00Z", "2026-11-29T12:00:00Z", ""},
		domain.KindText:     {"2", "10", "1a", "b", "", "B"},
	}
	for kind, vals := range mixes {
		for _, a := range vals {
			if c := domain.CompareValues(kind, a, a); c != 0 {
				t.Errorf("%s: %q compared with itself is %d", kind, a, c)
			}
			for _, b := range vals {
				ab, ba := domain.CompareValues(kind, a, b), domain.CompareValues(kind, b, a)
				if ab != -ba {
					t.Errorf("%s: %q vs %q is %d, reversed %d", kind, a, b, ab, ba)
				}
				for _, c := range vals {
					if ab < 0 && domain.CompareValues(kind, b, c) < 0 && domain.CompareValues(kind, a, c) >= 0 {
						t.Errorf("%s: %q < %q < %q but not %q < %q", kind, a, b, c, a, c)
					}
				}
			}
		}
		first := slices.Clone(vals)
		sort.SliceStable(first, func(i, j int) bool { return domain.CompareValues(kind, first[i], first[j]) < 0 })
		for range 20 {
			shuffled := slices.Clone(vals)
			rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
			sort.SliceStable(shuffled, func(i, j int) bool { return domain.CompareValues(kind, shuffled[i], shuffled[j]) < 0 })
			for i := range shuffled {
				if domain.CompareValues(kind, shuffled[i], first[i]) != 0 {
					t.Fatalf("%s: sorting %v gave %v, and another input order gave %v", kind, vals, shuffled, first)
				}
			}
		}
	}
	if got := domain.CompareValues(domain.KindCount, "150+", "150"); got <= 0 {
		t.Errorf("count: 150+ sorts %d against 150, want just above it", got)
	}
	if got := domain.CompareValues(domain.KindCount, "150+", "151"); got >= 0 {
		t.Errorf("count: 150+ sorts %d against 151, want below it", got)
	}
}

// A value on the exception list is never reworded: no type declares it in
// words, and its kind is not an enum the formatter would put in words.
func TestT10Dev_NoVerbatimPathIsHumanized(t *testing.T) {
	for _, entry := range slices.Sorted(maps.Keys(catalog.VerbatimPaths)) {
		short, path, _ := strings.Cut(entry, "/")
		td := catalog.FindAny(short)
		if td == nil {
			t.Errorf("%s: no type %q", entry, short)
			continue
		}
		if catalog.Humanizes(td.HumanizedFields(), path) {
			t.Errorf("%s is on VerbatimPaths and in %s's HumanizeFields", entry, short)
		}
		if k := td.ColumnKind("", path); k == domain.KindEnum {
			t.Errorf("%s is on VerbatimPaths and resolves to an enum, which reads in words", entry)
		}
		if k := td.ColumnKind(path, ""); k == domain.KindEnum {
			t.Errorf("%s is on VerbatimPaths and its key declares an enum", entry)
		}
	}
}

var t10DevInlineLayout = regexp.MustCompile(`\.Format\((domain\.TimeLayout|time\.RFC3339)\)`)

// The machine form and the display layout of an instant are written in one
// place each (domain.TimeValue, domain.FormatTime); a site that spells either
// layout again is a copy a later change would miss.
func TestT10Dev_NoInstantIsFormattedOutsideDomain(t *testing.T) {
	root := filepath.Join("..", "..")
	var offenders []string
	for _, dir := range []string{"core", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "domain" && filepath.Base(filepath.Dir(p)) == "core" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(data), "\n") {
				if t10DevInlineLayout.MatchString(line) {
					offenders = append(offenders, fmt.Sprintf("%s:%d", p, i+1))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range offenders {
		t.Errorf("%s formats an instant itself; call domain.TimeValue or domain.FormatTime", o)
	}
}
