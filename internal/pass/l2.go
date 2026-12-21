package pass

import (
	"context"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"mvccwatch/internal/merkle"
)

// SnapshotResult: итог полного хэш-скана, снимок T1 или T2.
type SnapshotResult struct {
	W1     string        `json:"w1"`
	Xmin   string        `json:"xmin"`
	Xmax   string        `json:"xmax"`
	Rows   int64         `json:"rows"`
	Leaves int           `json:"leaves"`
	Root   string        `json:"root"`
	Scan   time.Duration `json:"scan_ns"`
	Tree   *merkle.Tree  `json:"tree"`
}

const snapQueryFmt = `SELECT id, md5(payload) FROM %s ORDER BY id`

// Snapshot: полный хэш-скан в REPEATABLE READ: дерево Merkle,
// при rowsOut != nil также запись (id, hash) в файл снимка.
// W1: xmax снимка, граница для xmin-прохода L1.
func Snapshot(ctx context.Context, conn *pgx.Conn, table string, leafWidth int64, rowsOut *RowFileWriter) (SnapshotResult, error) {
	var res SnapshotResult
	tx, err := beginReadTx(ctx, conn)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if res.Xmin, res.Xmax, err = snapshotBounds(ctx, tx); err != nil {
		return res, err
	}
	res.W1 = res.Xmax

	builder, err := merkle.NewBuilder(leafWidth)
	if err != nil {
		return res, err
	}
	q := fmt.Sprintf(snapQueryFmt, pgx.Identifier{table}.Sanitize())
	start := time.Now()
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return res, fmt.Errorf("snapshot query: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id   int64
			hexh string
		)
		if err := rows.Scan(&id, &hexh); err != nil {
			return res, fmt.Errorf("scan row: %w", err)
		}
		h, err := decodeHash(hexh)
		if err != nil {
			return res, err
		}
		if err := builder.AddRow(id, h); err != nil {
			return res, err
		}
		if rowsOut != nil {
			if err := rowsOut.Write(id, h); err != nil {
				return res, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return res, fmt.Errorf("snapshot stream: %w", err)
	}
	res.Scan = time.Since(start)

	res.Tree = builder.Build()
	res.Rows = res.Tree.Rows
	res.Leaves = len(res.Tree.Leaves)
	root := res.Tree.Root()
	res.Root = hex.EncodeToString(root[:])
	return res, nil
}

// L2DiffResult: итог полного прохода T2 со сравнением деревьев.
type L2DiffResult struct {
	Xmin      string        `json:"xmin"`
	Xmax      string        `json:"xmax"`
	Rows      int64         `json:"rows_scanned"`
	Leaves    int           `json:"leaves"`
	Divergent int           `json:"divergent_leaves"`
	Added     int64         `json:"added"`
	Deleted   int64         `json:"deleted"`
	Changed   int64         `json:"changed"`
	Scan      time.Duration `json:"scan_ns"`
	TreeDiff  time.Duration `json:"tree_diff_ns"`
	Drilldown time.Duration `json:"drilldown_ns"`
}

// L2Diff: скан T2, дерево в памяти, сравнение с t1 и добор
// расходящихся листьев в той же транзакции.
func L2Diff(ctx context.Context, conn *pgx.Conn, table string, t1 *merkle.Tree, t1rows *RowFile) (L2DiffResult, error) {
	var res L2DiffResult
	tx, err := beginReadTx(ctx, conn)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if res.Xmin, res.Xmax, err = snapshotBounds(ctx, tx); err != nil {
		return res, err
	}

	builder, err := merkle.NewBuilder(t1.LeafWidth)
	if err != nil {
		return res, err
	}
	tbl := pgx.Identifier{table}.Sanitize()
	q := fmt.Sprintf(snapQueryFmt, tbl)
	start := time.Now()
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return res, fmt.Errorf("scan query: %w", err)
	}
	for rows.Next() {
		var (
			id   int64
			hexh string
		)
		if err := rows.Scan(&id, &hexh); err != nil {
			rows.Close()
			return res, fmt.Errorf("scan row: %w", err)
		}
		h, err := decodeHash(hexh)
		if err != nil {
			rows.Close()
			return res, err
		}
		if err := builder.AddRow(id, h); err != nil {
			rows.Close()
			return res, err
		}
	}
	scanErr := rows.Err()
	rows.Close()
	if scanErr != nil {
		return res, fmt.Errorf("scan stream: %w", scanErr)
	}
	res.Scan = time.Since(start)

	t2 := builder.Build()
	res.Rows = t2.Rows
	res.Leaves = len(t2.Leaves)

	td := time.Now()
	div, err := merkle.Diff(t1, t2)
	if err != nil {
		return res, err
	}
	res.TreeDiff = time.Since(td)
	res.Divergent = len(div)

	dr := time.Now()
	dq := fmt.Sprintf(`SELECT id, md5(payload) FROM %s WHERE id >= $1 AND id <= $2 ORDER BY id`, tbl)
	for _, li := range div {
		lo, hi := t1.RangeFor(li)
		cur, err := drillRows(ctx, tx, dq, lo, hi)
		if err != nil {
			return res, err
		}
		old, err := t1rows.Range(lo, hi)
		if err != nil {
			return res, err
		}
		a, d, c := mergeRows(old, cur)
		res.Added += a
		res.Deleted += d
		res.Changed += c
	}
	res.Drilldown = time.Since(dr)
	return res, nil
}

func drillRows(ctx context.Context, tx pgx.Tx, q string, lo, hi int64) ([]Row, error) {
	rows, err := tx.Query(ctx, q, lo, hi)
	if err != nil {
		return nil, fmt.Errorf("drilldown query [%d..%d]: %w", lo, hi, err)
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var (
			id   int64
			hexh string
		)
		if err := rows.Scan(&id, &hexh); err != nil {
			return nil, fmt.Errorf("drilldown scan: %w", err)
		}
		h, err := decodeHash(hexh)
		if err != nil {
			return nil, err
		}
		out = append(out, Row{ID: id, Hash: h})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("drilldown stream: %w", err)
	}
	return out, nil
}

// mergeRows сравнивает два среза, упорядоченных по id: a это T1, b это T2.
func mergeRows(a, b []Row) (added, deleted, changed int64) {
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i].ID < b[j].ID:
			deleted++
			i++
		case a[i].ID > b[j].ID:
			added++
			j++
		default:
			if a[i].Hash != b[j].Hash {
				changed++
			}
			i++
			j++
		}
	}
	deleted += int64(len(a) - i)
	added += int64(len(b) - j)
	return added, deleted, changed
}
