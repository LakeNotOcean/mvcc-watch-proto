package pass

import (
	"testing"

	"mvccwatch/internal/merkle"
)

func TestClassifyL1(t *testing.T) {
	cases := []struct {
		name string
		f    l1flags
		inT1 bool
		want l1Class
	}{
		{"новая версия известного id", flagNew, true, l1Changed},
		{"новая версия неизвестного id", flagNew, false, l1Added},
		{"новая и мёртвая версия известного id", flagNew | flagDead, true, l1Changed},
		{"новая и мёртвая версия неизвестного id", flagNew | flagDead, false, l1Added},
		{"мёртвая версия известного id", flagDead, true, l1Deleted},
		{"мёртвая версия неизвестного id", flagDead, false, l1Invisible},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classifyL1(c.f, c.inT1); got != c.want {
				t.Errorf("classifyL1(%d, %v) = %d, want %d", c.f, c.inT1, got, c.want)
			}
		})
	}
}

func TestMergeRows(t *testing.T) {
	row := func(id int64, b byte) Row {
		var rh merkle.RowHash
		rh[0] = b
		return Row{ID: id, Hash: rh}
	}
	t1 := []Row{row(1, 1), row(2, 2), row(3, 3), row(5, 5)}
	t2 := []Row{row(1, 1), row(2, 9), row(4, 4), row(5, 5)}

	a, d, c := mergeRows(t1, t2)
	if a != 1 || d != 1 || c != 1 {
		t.Fatalf("mergeRows = added %d, deleted %d, changed %d, want 1/1/1", a, d, c)
	}
	if a2, d2, c2 := mergeRows(t1, t1); a2+d2+c2 != 0 {
		t.Fatalf("identical sides = %d/%d/%d, want 0/0/0", a2, d2, c2)
	}
	if a3, d3, c3 := mergeRows(nil, t2); a3 != 4 || d3 != 0 || c3 != 0 {
		t.Fatalf("empty t1 = %d/%d/%d, want 4/0/0", a3, d3, c3)
	}
	if a4, d4, c4 := mergeRows(t1, nil); a4 != 0 || d4 != 4 || c4 != 0 {
		t.Fatalf("empty t2 = %d/%d/%d, want 0/4/0", a4, d4, c4)
	}
}
