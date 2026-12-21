package merkle

import "testing"

func rh(b byte) RowHash {
	var r RowHash
	r[0] = b
	return r
}

func idRange(lo, hi int64) []int64 {
	out := make([]int64, 0, hi-lo+1)
	for i := lo; i <= hi; i++ {
		out = append(out, i)
	}
	return out
}

func byID(id int64) RowHash { return rh(byte(id)) }

func build(t *testing.T, width int64, ids []int64, hf func(int64) RowHash) *Tree {
	t.Helper()
	b, err := NewBuilder(width)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := b.AddRow(id, hf(id)); err != nil {
			t.Fatal(err)
		}
	}
	return b.Build()
}

func TestEmptyTree(t *testing.T) {
	tr := build(t, 4, nil, byID)
	if tr.Rows != 0 || len(tr.Leaves) != 0 {
		t.Fatalf("rows = %d, leaves = %d, want 0/0", tr.Rows, len(tr.Leaves))
	}
	if tr.Root() != EmptyLeafHash {
		t.Fatal("root of empty tree must equal EmptyLeafHash")
	}
}

func TestDenseLeaves(t *testing.T) {
	tr := build(t, 4, idRange(1, 10), byID)
	if len(tr.Leaves) != 3 {
		t.Fatalf("leaves = %d, want 3", len(tr.Leaves))
	}
	if tr.Rows != 10 {
		t.Fatalf("rows = %d, want 10", tr.Rows)
	}
}

func TestIdempotent(t *testing.T) {
	a := build(t, 4, idRange(1, 10), byID)
	b := build(t, 4, idRange(1, 10), byID)
	if a.Root() != b.Root() {
		t.Fatal("same input must give same root")
	}
}

func TestOrderViolation(t *testing.T) {
	b, err := NewBuilder(4)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.AddRow(5, rh(1)); err != nil {
		t.Fatal(err)
	}
	if err := b.AddRow(4, rh(2)); err == nil {
		t.Fatal("want error on decreasing id")
	}
}

func TestGapLeaf(t *testing.T) {
	ids := append(idRange(1, 4), idRange(9, 12)...)
	tr := build(t, 4, ids, byID)
	if len(tr.Leaves) != 3 {
		t.Fatalf("leaves = %d, want 3", len(tr.Leaves))
	}
	if tr.Leaves[1] != EmptyLeafHash {
		t.Fatal("gap leaf must equal EmptyLeafHash")
	}
}

func TestLeadingGap(t *testing.T) {
	tr := build(t, 4, idRange(5, 8), byID)
	if len(tr.Leaves) != 2 {
		t.Fatalf("leaves = %d, want 2", len(tr.Leaves))
	}
	if tr.Leaves[0] != EmptyLeafHash {
		t.Fatal("leading leaf must be empty")
	}
}

func TestDiff(t *testing.T) {
	base := build(t, 4, idRange(1, 12), byID)
	same := build(t, 4, idRange(1, 12), byID)
	div, err := Diff(base, same)
	if err != nil || len(div) != 0 {
		t.Fatalf("identical trees: div = %v, err = %v", div, err)
	}

	modFn := func(id int64) RowHash {
		if id == 6 {
			return rh(99)
		}
		return byID(id)
	}
	mod := build(t, 4, idRange(1, 12), modFn)
	div, err = Diff(base, mod)
	if err != nil || len(div) != 1 || div[0] != 1 {
		t.Fatalf("modified row: div = %v, err = %v, want [1]", div, err)
	}

	app := build(t, 4, idRange(1, 14), byID)
	div, err = Diff(base, app)
	if err != nil || len(div) != 1 || div[0] != 3 {
		t.Fatalf("append: div = %v, err = %v, want [3]", div, err)
	}

	var delIDs []int64
	for _, id := range idRange(1, 12) {
		if id != 6 {
			delIDs = append(delIDs, id)
		}
	}
	del := build(t, 4, delIDs, byID)
	div, err = Diff(base, del)
	if err != nil || len(div) != 1 || div[0] != 1 {
		t.Fatalf("delete: div = %v, err = %v, want [1]", div, err)
	}
}

func TestDiffWidthMismatch(t *testing.T) {
	a := build(t, 4, idRange(1, 4), byID)
	b := build(t, 8, idRange(1, 4), byID)
	if _, err := Diff(a, b); err == nil {
		t.Fatal("want error on leaf width mismatch")
	}
}

func TestRootStable(t *testing.T) {
	a := build(t, 4, idRange(1, 10), byID)
	b := build(t, 4, idRange(1, 10), byID)
	if a.Root() != b.Root() {
		t.Fatal("root must be stable")
	}
	c := build(t, 4, idRange(1, 11), byID)
	if a.Root() == c.Root() {
		t.Fatal("different content must give different root")
	}
}

func TestNewBuilderBadWidth(t *testing.T) {
	if _, err := NewBuilder(0); err == nil {
		t.Fatal("want error for width 0")
	}
	if _, err := NewBuilder(-1); err == nil {
		t.Fatal("want error for negative width")
	}
}

func TestAddRowBadID(t *testing.T) {
	b, err := NewBuilder(4)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.AddRow(0, rh(1)); err == nil {
		t.Fatal("want error for id 0")
	}
}
