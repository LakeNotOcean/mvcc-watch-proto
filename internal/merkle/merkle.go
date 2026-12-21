// Дерево Меркла по фиксированным диапазонам id, сравнение двух деревьев.
package merkle

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"hash"
)

// RowHash: сырой хэш строки, 16 байт (md5).
type RowHash [16]byte

// EmptyLeafHash: хэш листа без строк.
var EmptyLeafHash = sha256.Sum256(nil)

// Tree: снимок диапазонов id, листья шириной LeafWidth.
type Tree struct {
	LeafWidth int64      `json:"leaf_width"`
	Rows      int64      `json:"rows"`
	Leaves    [][32]byte `json:"leaves"`
}

// Builder: потоковое построение дерева, id строго возрастают.
type Builder struct {
	width  int64
	h      hash.Hash
	leaves [][32]byte
	idx    int64
	open   bool
	rows   int64
	last   int64
}

// NewBuilder: leafWidth это число id в одном листе, > 0.
func NewBuilder(leafWidth int64) (*Builder, error) {
	if leafWidth <= 0 {
		return nil, fmt.Errorf("leaf width must be > 0, got %d", leafWidth)
	}
	return &Builder{width: leafWidth, h: sha256.New()}, nil
}

// AddRow добавляет строку; id >= 1 и строго возрастают.
func (b *Builder) AddRow(id int64, rh RowHash) error {
	if id < 1 {
		return fmt.Errorf("id must be >= 1, got %d", id)
	}
	if b.rows > 0 && id <= b.last {
		return fmt.Errorf("ids must increase: got %d after %d", id, b.last)
	}
	li := (id - 1) / b.width
	for b.idx < li {
		if b.open {
			b.closeLeaf()
		} else {
			b.leaves = append(b.leaves, EmptyLeafHash)
		}
		b.idx++
	}
	var idb [8]byte
	binary.BigEndian.PutUint64(idb[:], uint64(id))
	b.h.Write(idb[:])
	b.h.Write(rh[:])
	b.open = true
	b.rows++
	b.last = id
	return nil
}

func (b *Builder) closeLeaf() {
	var sum [32]byte
	b.h.Sum(sum[:0])
	b.leaves = append(b.leaves, sum)
	b.h.Reset()
	b.open = false
}

// Build завершает дерево.
func (b *Builder) Build() *Tree {
	if b.open {
		b.closeLeaf()
	}
	return &Tree{LeafWidth: b.width, Rows: b.rows, Leaves: b.leaves}
}

// RangeFor: границы диапазона id листа i: [lo, hi].
func (t *Tree) RangeFor(i int) (lo, hi int64) {
	lo = int64(i)*t.LeafWidth + 1
	hi = lo + t.LeafWidth - 1
	return lo, hi
}

// Root: корневой хэш; листья комбинируются попарно, нечётный дублируется.
func (t *Tree) Root() [32]byte {
	if len(t.Leaves) == 0 {
		return EmptyLeafHash
	}
	cur := t.Leaves
	h := sha256.New()
	var sum [32]byte
	for len(cur) > 1 {
		next := make([][32]byte, 0, (len(cur)+1)/2)
		for i := 0; i < len(cur); i += 2 {
			h.Reset()
			h.Write(cur[i][:])
			if i+1 < len(cur) {
				h.Write(cur[i+1][:])
			} else {
				h.Write(cur[i][:])
			}
			h.Sum(sum[:0])
			next = append(next, sum)
		}
		cur = next
	}
	return cur[0]
}

// Diff: индексы листьев, в которых деревья расходятся.
func Diff(a, b *Tree) ([]int, error) {
	if a.LeafWidth != b.LeafWidth {
		return nil, fmt.Errorf("leaf width mismatch: %d vs %d", a.LeafWidth, b.LeafWidth)
	}
	n := max(len(a.Leaves), len(b.Leaves))
	var out []int
	for i := 0; i < n; i++ {
		if leafAt(a, i) != leafAt(b, i) {
			out = append(out, i)
		}
	}
	return out, nil
}

func leafAt(t *Tree, i int) [32]byte {
	if i < len(t.Leaves) {
		return t.Leaves[i]
	}
	return EmptyLeafHash
}
