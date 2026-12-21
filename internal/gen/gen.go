// Server-side генерация данных таблицы bench для прототипа №1.
//
// Схема: bench(id bigint PRIMARY KEY, payload text NOT NULL);
// payload примерно 192 B с помощью команды repeat(md5(random()::text), 6).
// Детерминизм: последовательный план закреплён в сессии
// (max_parallel_workers_per_gather = 0), setseed(Seed) и фиксированный
// порядок батчей; побайтовая воспроизводимость payload гарантирована
// только в рамках одной версии PG (seed, extra_float_digits и версия
// фиксируются в params.yaml).
package gen

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
)

// Параметры генерации
type Config struct {
	Table    string    // имя таблицы (идентификатор)
	Rows     int64     // общее число строк, > 0
	Batch    int64     // строк в одном INSERT, > 0
	Seed     float64   // аргумент setseed, [0..1]
	Progress io.Writer // прогресс по батчам; nil — без вывода
}

// Default возвращает конфигурацию: 10⁶ строк, батчи 500k, seed 0.42.
func Default() Config {
	return Config{Table: "bench", Rows: 1_000_000, Batch: 500_000, Seed: 0.42}
}

// Reset удаляет и заново создаёт таблицу со схемой bench.
//
// Пример: Reset(ctx, conn, "bench") → пустая таблица bench(id, payload).
func Reset(ctx context.Context, conn *pgx.Conn, table string) error {
	tbl := pgx.Identifier{table}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP TABLE IF EXISTS "+tbl); err != nil {
		return fmt.Errorf("drop table %s: %w", table, err)
	}
	ddl := fmt.Sprintf(`CREATE TABLE %s (
	id      bigint PRIMARY KEY,
	payload text NOT NULL
)`, tbl)
	if _, err := conn.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("create table %s: %w", table, err)
	}
	return nil
}

// Generate наполняет таблицу строками id = 1..cfg.Rows батчами по cfg.Batch,
// отключив параллелизм в сессии и засев ГСЧ через setseed(cfg.Seed);
// в конце выполняется ANALYZE. Возвращает длительность вставок (без ANALYZE).
//
// Пример:
//
//	dur, err := Generate(ctx, conn, Config{Table: "bench", Rows: 1_000_000, Batch: 500_000, Seed: 0.42})
func Generate(ctx context.Context, conn *pgx.Conn, cfg Config) (time.Duration, error) {
	if cfg.Rows <= 0 {
		return 0, fmt.Errorf("rows must be > 0, got %d", cfg.Rows)
	}
	if cfg.Batch <= 0 {
		return 0, fmt.Errorf("batch must be > 0, got %d", cfg.Batch)
	}
	if cfg.Seed < 0 || cfg.Seed > 1 {
		return 0, fmt.Errorf("seed must be in [0,1], got %v", cfg.Seed)
	}
	tbl := pgx.Identifier{cfg.Table}.Sanitize()
	// Параллельный план перемешал бы соответствие вызовов random() и id.
	if _, err := conn.Exec(ctx, "SET max_parallel_workers_per_gather = 0"); err != nil {
		return 0, fmt.Errorf("disable parallel workers: %w", err)
	}
	if _, err := conn.Exec(ctx, "SELECT setseed($1)", cfg.Seed); err != nil {
		return 0, fmt.Errorf("setseed: %w", err)
	}
	insert := fmt.Sprintf(`INSERT INTO %s (id, payload)
SELECT g, repeat(md5(random()::text), 6)
FROM generate_series($1::bigint, $2::bigint) AS g`, tbl)

	start := time.Now()
	for lo := int64(1); lo <= cfg.Rows; lo += cfg.Batch {
		hi := min(lo+cfg.Batch-1, cfg.Rows)
		tag, err := conn.Exec(ctx, insert, lo, hi)
		if err != nil {
			return 0, fmt.Errorf("insert batch [%d..%d]: %w", lo, hi, err)
		}
		if got := tag.RowsAffected(); got != hi-lo+1 {
			return 0, fmt.Errorf("batch [%d..%d]: inserted %d rows, want %d", lo, hi, got, hi-lo+1)
		}
		if cfg.Progress != nil {
			fmt.Fprintf(cfg.Progress, "сгенерировано %d / %d строк\n", hi, cfg.Rows)
		}
	}
	dur := time.Since(start)
	if _, err := conn.Exec(ctx, "ANALYZE "+tbl); err != nil {
		return 0, fmt.Errorf("analyze: %w", err)
	}
	return dur, nil
}
