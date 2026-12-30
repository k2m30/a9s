package unit_test

import (
	"reflect"
	"slices"
	"testing"

	awsclient "github.com/k2m30/a9s/v3/core/aws"
)

type t7aSignalDecl struct {
	name   string
	codes  []string
	fields []string
	needs  []string
}

func t7aStrings(t *testing.T, owner string, v reflect.Value) []string {
	t.Helper()
	if v.Kind() != reflect.Slice {
		t.Fatalf("%s is a %s, want a slice", owner, v.Kind())
	}
	out := make([]string, 0, v.Len())
	for i := range v.Len() {
		e := v.Index(i)
		if e.Kind() != reflect.String {
			t.Fatalf("%s holds %s values, want strings", owner, e.Kind())
		}
		out = append(out, e.String())
	}
	return out
}

// Reflection reads a generic Signal[T] behind an interface the same way as a
// plain struct.
func t7aSignalsOf(t *testing.T, short string) []t7aSignalDecl {
	t.Helper()
	e, ok := awsclient.Wave2EnricherFor(short)
	if !ok {
		t.Fatalf("%s has no Wave 2 enricher", short)
	}
	list := reflect.ValueOf(e).FieldByName("Signals")
	if !list.IsValid() {
		t.Fatalf("%s: awsclient.IssueEnricher has no Signals field; a converted type declares its Wave 2 reads there", short)
	}
	if list.Kind() != reflect.Slice || list.Len() == 0 {
		t.Fatalf("%s declares no signals", short)
	}
	var out []t7aSignalDecl
	for i := range list.Len() {
		s := list.Index(i)
		for s.Kind() == reflect.Interface || s.Kind() == reflect.Pointer {
			s = s.Elem()
		}
		if s.Kind() != reflect.Struct {
			t.Fatalf("%s signal %d is a %s, want a struct with Name, Codes and Fields", short, i, s.Kind())
		}
		name, codes, fields := s.FieldByName("Name"), s.FieldByName("Codes"), s.FieldByName("Fields")
		if !name.IsValid() || !codes.IsValid() || !fields.IsValid() {
			t.Fatalf("%s signal %d (%s) lacks one of Name, Codes, Fields", short, i, s.Type())
		}
		d := t7aSignalDecl{name: name.String()}
		d.codes = t7aStrings(t, short+"."+d.name+".Codes", codes)
		d.fields = t7aStrings(t, short+"."+d.name+".Fields", fields)
		d.needs = t7aStrings(t, short+"."+d.name+".Needs", s.FieldByName("Needs"))
		out = append(out, d)
	}
	return out
}

func t7aSorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

var t7aSkeletonHelpers = []string{
	"capAtEnrichmentCap", "fieldOnlyCap", "ForEachRow", "ForEachParallel",
	"MarkSkipped", "MarkUnusable", "markUninspected", "markUnreached",
	"mergeRowResult", "newRowResult", "walkAccountPages", "AggregateFailures",
}
