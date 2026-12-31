package aws

import (
	"context"
	"testing"

	"github.com/k2m30/a9s/v3/core/resource"
)

type t261ShapeA struct{ Name string }

type t261ShapeB struct{ ID string }

func t261ShapeSpec[E any](answer string) detailEnrichSpec[E] {
	return detailEnrichSpec[E]{
		id: func(_ E, r resource.Resource) (string, error) { return answer, nil },
	}
}

// A list that holds two SDK structs has one spec for each; a row is read by the
// spec of the struct it carries, and a row of neither is an error.
func TestT261_EnrichDetailPicksTheSpecOfTheRowsStruct(t *testing.T) {
	var asked []string
	spec := func(name string) func(string) {
		return func(id string) { asked = append(asked, name) }
	}
	a, b := t261ShapeSpec[t261ShapeA]("a"), t261ShapeSpec[t261ShapeB]("b")
	a.reads = []detailRead[t261ShapeA]{{op: "A", read: func(_ context.Context, _ *ServiceClients, id string, _ *t261ShapeA) error { spec("a")(id); return nil }}}
	b.reads = []detailRead[t261ShapeB]{{op: "B", read: func(_ context.Context, _ *ServiceClients, id string, _ *t261ShapeB) error { spec("b")(id); return nil }}}
	dctx := &DetailEnrichmentCtx{Clients: &ServiceClients{}}

	for _, row := range []any{t261ShapeB{ID: "x"}, t261ShapeA{Name: "y"}} {
		got, err := enrichDetail(t.Context(), dctx, resource.Resource{RawStruct: row}, a, b)
		if err != nil || got.RawStruct != row {
			t.Fatalf("%T: %v, %#v", row, err, got.RawStruct)
		}
	}
	if len(asked) != 2 || asked[0] != "b" || asked[1] != "a" {
		t.Errorf("reads asked = %v, want the spec of each row's struct", asked)
	}
	if _, err := enrichDetail(t.Context(), dctx, resource.Resource{RawStruct: 7}, a, b); err == nil {
		t.Error("a row of neither struct answered without an error")
	}
}
