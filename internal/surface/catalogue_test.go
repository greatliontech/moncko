package surface

import (
	"fmt"
	"slices"
	"testing"
)

// FamilyCatalogue and Registry are both the non-generic metadata view.
var (
	_ Catalogue = FamilyCatalogue{}
	_ Catalogue = Registry[string]{}
)

func errUnknown(name string) error { return errString("unknown:" + name) }
func errUnimpl(name string) error  { return errString("unimpl:" + name) }

func mustPanic(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s did not panic", what)
		}
	}()
	fn()
}

// stageGuarantee is a representative fail-loud row for an unbound atom.
func stageGuarantee(name string) Guarantee {
	return Guarantee{
		Atom:        Atom{Family: FamilyStage, Name: name},
		Region:      "recognized stage",
		Expectation: ExpectationFailLoud,
		Compare:     CompareOracleOKMonckoUnsupported,
		Oracle:      OracleStandaloneOK,
		Placement:   PlacementParseTime,
		Evidence:    Evidence{Runner: EvidenceFailLoud},
	}
}

func TestBindThreeWayDispatch(t *testing.T) {
	cat := NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{
		{Atom: Atom{Name: "$a"}},
		{Atom: Atom{Name: "$b"}, Guarantees: []Guarantee{stageGuarantee("$b")}},
	})
	reg := Bind(cat, map[string]string{"$a": "execA"})

	// bound -> exec
	if exec, err := reg.Dispatch("$a"); err != nil || exec != "execA" {
		t.Fatalf("Dispatch($a) = %q, %v; want execA, nil", exec, err)
	}
	// declared-but-unbound -> loud unimplemented, NOT the unknown-name error
	if exec, err := reg.Dispatch("$b"); exec != "" || err == nil || err.Error() != "unimpl:$b" {
		t.Fatalf("Dispatch($b) = %q, %v; want \"\", unimpl:$b", exec, err)
	}
	// undeclared -> unknown-name error
	if exec, err := reg.Dispatch("$z"); exec != "" || err == nil || err.Error() != "unknown:$z" {
		t.Fatalf("Dispatch($z) = %q, %v; want \"\", unknown:$z", exec, err)
	}
}

func TestBindPanicsOnUndeclaredExec(t *testing.T) {
	cat := NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{{Atom: Atom{Name: "$a"}}})
	mustPanic(t, "Bind with undeclared exec", func() {
		_ = Bind(cat, map[string]string{"$z": "x"})
	})
}

func TestBindBoundAndUnbound(t *testing.T) {
	cat := NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{
		{Atom: Atom{Name: "$a"}},
		{Atom: Atom{Name: "$b"}},
		{Atom: Atom{Name: "$c"}},
	})
	reg := Bind(cat, map[string]string{"$a": "execA"})

	if !reg.Bound("$a") {
		t.Fatal("Bound($a) = false; want true")
	}
	if reg.Bound("$b") {
		t.Fatal("Bound($b) = true; want false")
	}
	if reg.Has("$b") != true || reg.Has("$z") != false {
		t.Fatalf("Has: $b=%v $z=%v; want true,false", reg.Has("$b"), reg.Has("$z"))
	}
	if got := reg.Unbound(); len(got) != 2 || got[0] != "$b" || got[1] != "$c" {
		t.Fatalf("Unbound() = %v; want [$b $c]", got)
	}
	// Names returns the full declared surface (bound + unbound), deterministically.
	if got := reg.Names(); len(got) != 3 || got[0] != "$a" || got[1] != "$b" || got[2] != "$c" {
		t.Fatalf("Names() = %v; want [$a $b $c]", got)
	}
}

func TestBindGuaranteesIncludeUnboundAtoms(t *testing.T) {
	cat := NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{
		{Atom: Atom{Name: "$a"}},
		{Atom: Atom{Name: "$b"}, Guarantees: []Guarantee{stageGuarantee("$b")}},
	})
	reg := Bind(cat, map[string]string{"$a": "execA"})

	rows := reg.Guarantees()
	if len(rows) != 1 {
		t.Fatalf("Guarantees() len = %d; want 1", len(rows))
	}
	// The unbound atom's row must still surface so evidence can attach to it.
	if rows[0].Atom.Family != FamilyStage || rows[0].Atom.Name != "$b" || rows[0].Region != "recognized stage" {
		t.Fatalf("Guarantees()[0] = %#v; want $b recognized stage", rows[0])
	}
}

func TestRegistryNamesSorted(t *testing.T) {
	// Names()/Unbound() return deterministic (sorted) order regardless of declaration or map-iteration
	// order. Twenty atoms declared in reverse make a dropped sort detectable — a random map order is
	// essentially never ascending — unlike a 2–3 element fixture, whose tiny-map order is near-stable.
	var decls []AtomDecl
	for i := 19; i >= 0; i-- {
		decls = append(decls, AtomDecl{Atom: Atom{Name: fmt.Sprintf("$a%02d", i)}})
	}
	reg := Bind(NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, decls), map[string]string{})
	if got := reg.Names(); !slices.IsSorted(got) || len(got) != 20 {
		t.Fatalf("Names() not sorted (len %d): %v", len(got), got)
	}
	if got := reg.Unbound(); !slices.IsSorted(got) || len(got) != 20 {
		t.Fatalf("Unbound() not sorted (len %d): %v", len(got), got)
	}
}

func TestNewFamilyCatalogueValidation(t *testing.T) {
	ok := []AtomDecl{{Atom: Atom{Name: "$a"}}}
	mustPanic(t, "empty family", func() { NewFamilyCatalogue("", errUnknown, errUnimpl, ok) })
	mustPanic(t, "nil unknown", func() { NewFamilyCatalogue(FamilyStage, nil, errUnimpl, ok) })
	mustPanic(t, "nil unimplemented", func() { NewFamilyCatalogue(FamilyStage, errUnknown, nil, ok) })
	mustPanic(t, "empty atom name", func() {
		NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{{Atom: Atom{Name: ""}}})
	})
	mustPanic(t, "duplicate atom name", func() {
		NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{
			{Atom: Atom{Name: "$a"}}, {Atom: Atom{Name: "$a"}},
		})
	})
	mustPanic(t, "atom family mismatch", func() {
		NewFamilyCatalogue(FamilyStage, errUnknown, errUnimpl, []AtomDecl{{Atom: Atom{Family: FamilyExpr, Name: "$a"}}})
	})
}
