package pass

import (
	"math/rand"
	"path/filepath"
	"testing"

	"mvccwatch/internal/merkle"
)

func hashOf(b byte) merkle.RowHash {
	var rh merkle.RowHash
	rh[0] = b
	return rh
}

func writeRows(t *testing.T, ids []int64) *RowFile {
	t.Helper()
	p := filepath.Join(t.TempDir(), "rows.bin")
	w, err := CreateRowFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		if err := w.Write(id, hashOf(byte(id))); err != nil {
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
	t.Cleanup(func() { _ = rf.Close() })
	return rf
}

func TestRowCursorBasic(t *testing.T) {
	rf := writeRows(t, []int64{2, 4, 6, 8})
	c := rf.Cursor()

	if ok, err := c.SeekID(4); err != nil || !ok {
		t.Fatalf("Seek(4) = %v, %v, want hit", ok, err)
	}
	// повторный Seek того же id допустим
	if ok, err := c.SeekID(4); err != nil || !ok {
		t.Fatalf("re-Seek(4) = %v, %v, want hit", ok, err)
	}
	// промах между строками
	if ok, err := c.SeekID(5); err != nil || ok {
		t.Fatalf("Seek(5) = %v, %v, want miss", ok, err)
	}
	if ok, err := c.SeekID(8); err != nil || !ok {
		t.Fatalf("Seek(8) = %v, %v, want hit", ok, err)
	}
	// за концом файла
	if ok, err := c.SeekID(9); err != nil || ok {
		t.Fatalf("Seek(9) = %v, %v, want miss", ok, err)
	}
	if ok, err := c.SeekID(100); err != nil || ok {
		t.Fatalf("Seek(100) = %v, %v, want miss", ok, err)
	}
	// движение назад запрещено
	if _, err := c.SeekID(3); err == nil {
		t.Fatal("backward Seek(3): want error")
	}
}

func TestRowCursorEmpty(t *testing.T) {
	rf := writeRows(t, nil)
	c := rf.Cursor()
	if ok, err := c.SeekID(1); err != nil || ok {
		t.Fatalf("empty Seek = %v, %v, want miss", ok, err)
	}
}

func TestRowCursorAcrossChunks(t *testing.T) {
	const total = int64(10000)
	ids := make([]int64, 0, total)
	for i := int64(1); i <= total; i++ {
		ids = append(ids, i)
	}
	rf := writeRows(t, ids)
	c := rf.Cursor()
	// границы чанков курсора и окрестности
	for _, id := range []int64{1, cursorChunkRows, cursorChunkRows + 1, 2*cursorChunkRows - 1, 2 * cursorChunkRows, 2*cursorChunkRows + 1, total} {
		if ok, err := c.SeekID(id); err != nil || !ok {
			t.Fatalf("Seek(%d) = %v, %v, want hit", id, ok, err)
		}
	}
	// промах ровно за последней строкой
	if ok, err := c.SeekID(total + 1); err != nil || ok {
		t.Fatalf("Seek(%d) = %v, %v, want miss", total+1, ok, err)
	}
}

func TestRowCursorSparseJump(t *testing.T) {
	// 300k строк = ~74 чанка; разреженные запродажи длиннее cursorMaxSeqFill
	// чанков активируют прыжок lowerBound — результат обязан совпадать с Lookup.
	const total = int64(300000)
	ids := make([]int64, 0, total)
	for i := int64(0); i < total; i++ {
		ids = append(ids, 3*i+1) // 1, 4, 7, ...
	}
	rf := writeRows(t, ids)
	c := rf.Cursor()
	// gap 1→840001: индексное расстояние 280000 строк = 68 чанков > 64 —
	// гарантированный прыжок lowerBound
	for _, id := range []int64{1, 3*280000 + 1, 3*299999 + 1} {
		okC, err := c.SeekID(id)
		if err != nil {
			t.Fatalf("Seek(%d): %v", id, err)
		}
		_, okL, err := rf.Lookup(id)
		if err != nil {
			t.Fatal(err)
		}
		if okC != okL || !okC {
			t.Fatalf("Seek(%d) = %v, Lookup = %v, want both hit", id, okC, okL)
		}
	}
	// промах в разреженной зоне (id нет в файле)
	if ok, err := c.SeekID(3*299999 + 2); err != nil || ok {
		t.Fatalf("sparse miss = %v, %v, want miss", ok, err)
	}
}

func TestClassifyModesEquivalent(t *testing.T) {
	// файл T1: нечётные id 1..9999
	const n = 5000
	ids := make([]int64, 0, n)
	for i := int64(0); i < n; i++ {
		ids = append(ids, 2*i+1)
	}
	rf := writeRows(t, ids)

	for seed := int64(1); seed <= 5; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		var sus []suspect
		m := rnd.Intn(2000) + 1
		for i := 0; i < m; i++ {
			id := int64(rnd.Intn(12000)) + 1 // часть есть в T1 (нечётные <=9999), часть нет
			var f l1flags
			switch rnd.Intn(4) {
			case 0:
				f = flagNew
			case 1:
				f = flagDead
			case 2:
				f = flagNew | flagDead
			case 3:
				f = 0
			}
			sus = append(sus, suspect{id: id, f: f})
			if rnd.Intn(10) == 0 { // дубликаты id с другими флагами
				sus = append(sus, suspect{id: id, f: flagNew})
			}
		}
		// копии: оба режима мутируют/сортируют вход по-своему
		susA := make([]suspect, len(sus))
		copy(susA, sus)
		susB := make([]suspect, len(sus))
		copy(susB, sus)

		cb, err := classifyBinary(susA, rf)
		if err != nil {
			t.Fatalf("seed %d binary: %v", seed, err)
		}
		cs, err := classifySortMerge(susB, rf)
		if err != nil {
			t.Fatalf("seed %d sort: %v", seed, err)
		}
		if cb != cs {
			t.Fatalf("seed %d: binary=%+v sort=%+v", seed, cb, cs)
		}
		if cb.unique == 0 {
			t.Fatalf("seed %d: unique=0, тест degenerates", seed)
		}
	}
}

func TestClassifySortMergeEmpty(t *testing.T) {
	rf := writeRows(t, []int64{1, 2, 3})
	cnt, err := classifySortMerge(nil, rf)
	if err != nil {
		t.Fatal(err)
	}
	if cnt != (l1counts{}) {
		t.Fatalf("empty classify = %+v, want zero", cnt)
	}
}

func TestRowCursorEdgeCases(t *testing.T) {
	rf := writeRows(t, []int64{10, 20, 30})
	c := rf.Cursor()
	// первый запрос ниже минимального id — miss, курсор остаётся в начале
	if ok, err := c.SeekID(5); err != nil || ok {
		t.Fatalf("SeekID(5) = %v, %v, want miss", ok, err)
	}
	// повтор того же id после miss — тот же результат
	if ok, err := c.SeekID(5); err != nil || ok {
		t.Fatalf("re-SeekID(5) = %v, %v, want miss", ok, err)
	}
	if ok, err := c.SeekID(10); err != nil || !ok {
		t.Fatalf("SeekID(10) = %v, %v, want hit", ok, err)
	}
}

func TestRowCursorBackwardAfterJump(t *testing.T) {
	const total = int64(300000)
	ids := make([]int64, 0, total)
	for i := int64(0); i < total; i++ {
		ids = append(ids, 3*i+1)
	}
	rf := writeRows(t, ids)
	c := rf.Cursor()
	if ok, err := c.SeekID(1); err != nil || !ok {
		t.Fatalf("SeekID(1) = %v, %v, want hit", ok, err)
	}
	// прыжок через lowerBound (68 чанков)
	far := int64(3*280000 + 1)
	if ok, err := c.SeekID(far); err != nil || !ok {
		t.Fatalf("SeekID(%d) = %v, %v, want hit", far, ok, err)
	}
	// backward после прыжка — явная ошибка, не silent miss
	if _, err := c.SeekID(4); err == nil {
		t.Fatal("backward after jump: want error")
	}
}

func TestClassifyModesEquivalentBigFile(t *testing.T) {
	// 300k строк (74 чанка): sort-merge комбинируется с прыжками lowerBound
	const total = int64(300000)
	ids := make([]int64, 0, total)
	for i := int64(0); i < total; i++ {
		ids = append(ids, 3*i+1)
	}
	rf := writeRows(t, ids)

	rnd := rand.New(rand.NewSource(42))
	var sus []suspect
	for i := 0; i < 3000; i++ {
		id := int64(rnd.Intn(1000000)) + 1 // ~1/3 попадает в файл
		f := l1flags(rnd.Intn(4)) & (flagNew | flagDead)
		sus = append(sus, suspect{id: id, f: f})
	}
	susA := make([]suspect, len(sus))
	copy(susA, sus)
	susB := make([]suspect, len(sus))
	copy(susB, sus)

	cb, err := classifyBinary(susA, rf)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := classifySortMerge(susB, rf)
	if err != nil {
		t.Fatal(err)
	}
	if cb != cs {
		t.Fatalf("big file: binary=%+v sort=%+v", cb, cs)
	}
	if cb.unique == 0 {
		t.Fatal("big file: unique=0, тест вырожден")
	}
}
