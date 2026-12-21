package pass

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
)

// MutateResult: ground truth внесённых изменений.
type MutateResult struct {
	Profile  string        `json:"profile"`
	Pct      float64       `json:"pct"`
	Inserted int64         `json:"inserted"`
	Updated  int64         `json:"updated"`
	Deleted  int64         `json:"deleted"`
	Count    int64         `json:"count_after"`
	Took     time.Duration `json:"took_ns"`
	Analyze  time.Duration `json:"analyze_ns"`
}

// Mutate вносит контролируемые изменения: append, upd_random, delete
// или mixed (треть каждого). Выбор строк детерминирован: setseed и
// отключённый параллелизм в сессии.
func Mutate(ctx context.Context, conn *pgx.Conn, table, profile string, pct, seed float64) (MutateResult, error) {
	res := MutateResult{Profile: profile, Pct: pct}
	if pct <= 0 || pct > 100 {
		return res, fmt.Errorf("pct must be in (0, 100], got %v", pct)
	}
	if seed < 0 || seed > 1 {
		return res, fmt.Errorf("seed must be in [0, 1], got %v", seed)
	}
	switch profile {
	case "append", "upd_random", "delete", "mixed":
	default:
		return res, fmt.Errorf("unknown profile %q", profile)
	}
	tbl := pgx.Identifier{table}.Sanitize()
	// Параллельный план сделал бы выбор random() недетерминированным.
	if _, err := conn.Exec(ctx, "SET max_parallel_workers_per_gather = 0"); err != nil {
		return res, fmt.Errorf("disable parallel workers: %w", err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return res, fmt.Errorf("begin mutate tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT setseed($1)", seed); err != nil {
		return res, fmt.Errorf("setseed: %w", err)
	}
	var cnt, maxID int64
	err = tx.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), COALESCE(max(id), 0) FROM %s`, tbl)).
		Scan(&cnt, &maxID)
	if err != nil {
		return res, fmt.Errorf("count rows: %w", err)
	}
	n := int64(math.Round(float64(cnt) * pct / 100))

	start := time.Now()
	switch profile {
	case "append":
		res.Inserted, err = mutAppend(ctx, tx, tbl, maxID, n)
	case "upd_random":
		res.Updated, err = mutUpdRandom(ctx, tx, tbl, n)
	case "delete":
		res.Deleted, err = mutDelete(ctx, tx, tbl, n)
	case "mixed":
		n3 := n / 3
		res.Inserted, err = mutAppend(ctx, tx, tbl, maxID, n3)
		if err == nil {
			res.Updated, err = mutUpdRandom(ctx, tx, tbl, n3)
		}
		if err == nil {
			res.Deleted, err = mutDelete(ctx, tx, tbl, n3)
		}
	}
	if err != nil {
		return res, err
	}
	err = tx.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s`, tbl)).Scan(&res.Count)
	if err != nil {
		return res, fmt.Errorf("count after: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return res, fmt.Errorf("commit mutate: %w", err)
	}
	res.Took = time.Since(start)

	aStart := time.Now()
	if _, err := conn.Exec(ctx, "ANALYZE "+tbl); err != nil {
		return res, fmt.Errorf("analyze: %w", err)
	}
	res.Analyze = time.Since(aStart)
	return res, nil
}

func mutAppend(ctx context.Context, tx pgx.Tx, tbl string, maxID, n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(`
INSERT INTO %s (id, payload)
SELECT g, repeat(md5(random()::text), 6)
FROM generate_series($1::bigint, $2::bigint) AS g`, tbl), maxID+1, maxID+n)
	if err != nil {
		return 0, fmt.Errorf("append: %w", err)
	}
	return tag.RowsAffected(), nil
}

func mutUpdRandom(ctx context.Context, tx pgx.Tx, tbl string, n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(`
UPDATE %s SET payload = repeat(md5(random()::text), 6)
WHERE id IN (SELECT id FROM %s ORDER BY random() LIMIT $1)`, tbl, tbl), n)
	if err != nil {
		return 0, fmt.Errorf("upd_random: %w", err)
	}
	return tag.RowsAffected(), nil
}

func mutDelete(ctx context.Context, tx pgx.Tx, tbl string, n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(`
DELETE FROM %s
WHERE id IN (SELECT id FROM %s ORDER BY random() LIMIT $1)`, tbl, tbl), n)
	if err != nil {
		return 0, fmt.Errorf("delete: %w", err)
	}
	return tag.RowsAffected(), nil
}
