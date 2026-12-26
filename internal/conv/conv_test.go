package conv

import (
	"math"
	"slices"
	"testing"
)

func TestConversions(t *testing.T) {
	if AsString(float64(42)) != "42" || AsString(3.25) != "3.25" || AsString(nil) != "" {
		t.Fatalf("unexpected AsString results")
	}
	if AsInt(" 19 ") != 19 || AsInt(float64(7)) != 7 {
		t.Fatalf("unexpected AsInt results")
	}
	if _, ok := AsIntOK(math.NaN()); ok {
		t.Fatalf("NaN should not parse as int")
	}
	if _, ok := AsFloatOK(math.Inf(1)); ok {
		t.Fatalf("Inf should not parse as float")
	}
	if AsFloat("2.5") != 2.5 {
		t.Fatalf("unexpected AsFloat result")
	}
	if !AsBool("Yes") || !AsBool(1.0) || AsBool("false") || AsBool(math.NaN()) {
		t.Fatalf("unexpected AsBool result")
	}
	gotSlice := AsStringSlice([]any{" a ", "", 12, nil, "b"})
	if !slices.Equal(gotSlice, []string{"a", "12", "b"}) {
		t.Fatalf("AsStringSlice=%v", gotSlice)
	}
	uniq := UniqueNonEmpty([]string{" a ", "b", ""}, []string{"b", "c", "a"})
	if !slices.Equal(uniq, []string{"a", "b", "c"}) {
		t.Fatalf("UniqueNonEmpty=%v", uniq)
	}
	if RoundTo(3.14159, 2) != 3.14 {
		t.Fatalf("RoundTo mismatch")
	}
	p := Ptr(10.5)
	c := CopyPtr(p)
	*p = 1.0
	if *c != 10.5 || CopyPtr[float64](nil) != nil {
		t.Fatalf("CopyPtr mismatch")
	}
}
