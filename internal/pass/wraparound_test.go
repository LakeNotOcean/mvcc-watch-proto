package pass

import "testing"

// TestWraparoundLinearVsModular фиксирует ограничение эпохи 0 в L1-предикате
// (skill mvcc-correctness, класс 2 — wraparound).
//
// Предикат «xmin::text::bigint >= W1» — линейное сравнение; он корректен,
// пока xid не совершили оборот вокруг 2³². В модульной семантике PG «b новее a»
// означает (b-a) mod 2³² < 2³¹. Тест pin'ит расхождение: после wraparound
// линейный предикат даёт неверный ответ (строки свежих транзакций с малыми
// xid не попадают в suspects → недетектированные изменения).
// Фикс (модульное сравнение / age()) — этап движка, не прототип №1.
func TestWraparoundLinearVsModular(t *testing.T) {
	const two32 = int64(1) << 32
	const half = int64(1) << 31

	// modularNewer: b новее a в 32-bit xid-семантике PG (эпохи учтены).
	modularNewer := func(a, b int64) bool {
		d := (b - a) % two32
		if d < 0 {
			d += two32
		}
		return d != 0 && d < half
	}
	// linearNewer: аналог предиката L1 (text::bigint, эпоха 0).
	linearNewer := func(w1, xmin int64) bool { return xmin >= w1 }

	cases := []struct {
		name     string
		w1, xmin int64
		want     bool // xmin новее w1 в модульной семантике
	}{
		{"wrap: xmin=5 fresher than w1 near 2^32", 4294967290, 5, true},
		{"same epoch: w1+1", 4294967290, 4294967291, true},
		{"linear normal: older xmin", 100, 50, false},
		{"linear normal: newer xmin", 100, 150, true},
		{"wrap: w1=5 after wrap, xmin near 2^32 is OLDER", 5, 4294967290, false},
	}
	for _, c := range cases {
		if got := modularNewer(c.w1, c.xmin); got != c.want {
			t.Errorf("%s: modularNewer(%d,%d) = %v, want %v", c.name, c.w1, c.xmin, got, c.want)
		}
	}

	// ограничение зафиксировано: линейный и модульный предикаты расходятся
	// на wrap-кейсах — именно эти кейсы L1 эпохи 0 пропускает
	if linearNewer(4294967290, 5) == modularNewer(4294967290, 5) {
		t.Error("expected divergence: linear predicate must fail the wrap case")
	}
	if linearNewer(5, 4294967290) == modularNewer(5, 4294967290) {
		t.Error("expected divergence: linear predicate must fail the reverse wrap case")
	}
}
