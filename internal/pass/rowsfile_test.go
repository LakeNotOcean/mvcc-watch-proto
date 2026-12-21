package pass

import (
	"os"
	"path/filepath"
	"testing"

	"mvccwatch/internal/merkle"
)

func TestRowFileLookupRange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rows.bin")
	w, err := CreateRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	hashOf := func(b byte) merkle.RowHash {
		var rh merkle.RowHash
		rh[0] = b
		return rh
	}
	for _, id := range []int64{2, 4, 6, 8} {
		if err := w.Write(id, hashOf(byte(id))); err != nil {
			t.Fatal(err)
		}
	}
	if w.Rows() != 4 {
		t.Fatalf("rows = %d, want 4", w.Rows())
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	rf, err := OpenRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rf.Close() }()

	got, ok, err := rf.Lookup(4)
	if err != nil || !ok || got[0] != 4 {
		t.Fatalf("Lookup(4) = %v, %v, %v, want hash[0]=4", got, ok, err)
	}
	for _, id := range []int64{1, 5, 9} {
		if _, ok, err := rf.Lookup(id); err != nil || ok {
			t.Fatalf("Lookup(%d): ok = %v, err = %v, want miss", id, ok, err)
		}
	}
	rng, err := rf.Range(3, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(rng) != 2 || rng[0].ID != 4 || rng[1].ID != 6 {
		t.Fatalf("Range(3,7) = %v, want ids 4 and 6", rng)
	}
	all, err := rf.Range(0, 100)
	if err != nil || len(all) != 4 {
		t.Fatalf("Range(0,100) len = %d, err = %v, want 4", len(all), err)
	}
	none, err := rf.Range(9, 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("Range(9,10) = %v, %v, want empty", none, err)
	}
}

func TestOpenRowFileBadSize(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.bin")
	if err := os.WriteFile(p, make([]byte, 10), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenRowFile(p); err == nil {
		t.Fatal("want error for size not multiple of 24")
	}
}

func TestRowFileEmpty(t *testing.T) {
	p := filepath.Join(t.TempDir(), "empty.bin")
	w, err := CreateRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rf, err := OpenRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rf.Close() }()
	if _, ok, err := rf.Lookup(1); err != nil || ok {
		t.Fatalf("empty Lookup = %v, %v, want miss", ok, err)
	}
	rng, err := rf.Range(0, 100)
	if err != nil || len(rng) != 0 {
		t.Fatalf("empty Range = %v, %v, want empty", rng, err)
	}
}

func TestRowFileRangeAcrossChunks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.bin")
	w, err := CreateRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	const total = int64(2500)
	var want merkle.RowHash
	for i := int64(1); i <= total; i++ {
		var h merkle.RowHash
		h[0] = byte(i)
		if i == 2000 {
			want = h
		}
		if err := w.Write(i, h); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rf, err := OpenRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rf.Close() }()

	// диапазон начинается в середине чанка и пересекает границу чанков
	rng, err := rf.Range(500, 2200)
	if err != nil {
		t.Fatal(err)
	}
	if len(rng) != 1701 {
		t.Fatalf("len = %d, want 1701", len(rng))
	}
	if rng[0].ID != 500 || rng[1700].ID != 2200 {
		t.Fatalf("bounds = %d..%d, want 500..2200", rng[0].ID, rng[1700].ID)
	}
	got, ok, err := rf.Lookup(2000)
	if err != nil || !ok || got != want {
		t.Fatalf("Lookup(2000) = %v, %v, %v, want hit %v", got, ok, err, want)
	}
	if _, ok, err := rf.Lookup(total + 1); err != nil || ok {
		t.Fatalf("Lookup(%d) = %v, %v, want miss", total+1, ok, err)
	}
}
