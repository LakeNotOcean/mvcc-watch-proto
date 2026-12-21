package pass

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// L0Result: сигналы без чтения таблицы.
type L0Result struct {
	Ins     int64         `json:"n_tup_ins"`
	Upd     int64         `json:"n_tup_upd"`
	Del     int64         `json:"n_tup_del"`
	Dead    int64         `json:"n_dead_tup"`
	Size    int64         `json:"relation_size"`
	XidSpan int64         `json:"xid_span"`
	Took    time.Duration `json:"took_ns"`
}

const l0Query = `
SELECT s.n_tup_ins, s.n_tup_upd, s.n_tup_del, s.n_dead_tup,
       pg_relation_size(s.relid),
       pg_snapshot_xmax(snap.s)::text::bigint - pg_snapshot_xmin(snap.s)::text::bigint
FROM pg_stat_user_tables s
CROSS JOIN (SELECT pg_current_snapshot() AS s) snap
WHERE s.relname = $1`

// L0: один запрос к статистике, таблица не читается.
func L0(ctx context.Context, conn *pgx.Conn, table string) (L0Result, error) {
	start := time.Now()
	var r L0Result
	err := conn.QueryRow(ctx, l0Query, table).
		Scan(&r.Ins, &r.Upd, &r.Del, &r.Dead, &r.Size, &r.XidSpan)
	if errors.Is(err, pgx.ErrNoRows) {
		return L0Result{}, fmt.Errorf("no pg_stat entry for table %q", table)
	}
	if err != nil {
		return L0Result{}, fmt.Errorf("l0 query: %w", err)
	}
	r.Took = time.Since(start)
	return r, nil
}
