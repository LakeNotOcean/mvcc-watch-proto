package pass

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// L1Result: итог xmin-прохода.
type L1Result struct {
	W1             string        `json:"w1"`
	Xmin           string        `json:"xmin"`
	Xmax           string        `json:"xmax"`
	SuspectRows    int64         `json:"suspect_rows"`
	SuspectIDs     int64         `json:"suspect_ids"`
	Added          int64         `json:"added"`
	Changed        int64         `json:"changed"`
	DeletedCand    int64         `json:"deleted_candidates"`
	CreatedDeleted int64         `json:"created_deleted"`
	Stream         time.Duration `json:"stream_ns"`
	Classify       time.Duration `json:"classify_ns"`
}

const l1QueryFmt = `
SELECT id, md5(payload),
       xmin::text::bigint >= $1,
       xmax::text::bigint >= $1 AND xmax::text::bigint <> 0
FROM %s
WHERE xmin::text::bigint >= $1
   OR (xmax::text::bigint >= $1 AND xmax::text::bigint <> 0)`

// L1: xmin-проход T2 относительно границы w1 (xmax снимка T1).
// Классификация added/changed использует файл построчных хэшей T1.
func L1(ctx context.Context, conn *pgx.Conn, table, w1 string, t1rows *RowFile) (L1Result, error) {
	var res L1Result
	res.W1 = w1
	wn, err := strconv.ParseInt(w1, 10, 64)
	if err != nil {
		return res, fmt.Errorf("w1 %q: %w", w1, err)
	}
	tx, err := beginReadTx(ctx, conn)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if res.Xmin, res.Xmax, err = snapshotBounds(ctx, tx); err != nil {
		return res, err
	}

	q := fmt.Sprintf(l1QueryFmt, pgx.Identifier{table}.Sanitize())
	start := time.Now()
	rows, err := tx.Query(ctx, q, wn)
	if err != nil {
		return res, fmt.Errorf("l1 query: %w", err)
	}
	defer rows.Close()
	flags := make(map[int64]l1flags)
	for rows.Next() {
		// hexh не участвует в классификации: важна стоимость передачи md5.
		var (
			id     int64
			hexh   string
			isNew  bool
			isDead bool
		)
		if err := rows.Scan(&id, &hexh, &isNew, &isDead); err != nil {
			return res, fmt.Errorf("l1 scan: %w", err)
		}
		res.SuspectRows++
		var f l1flags
		if isNew {
			f |= flagNew
		}
		if isDead {
			f |= flagDead
		}
		flags[id] |= f
	}
	if err := rows.Err(); err != nil {
		return res, fmt.Errorf("l1 stream: %w", err)
	}
	res.Stream = time.Since(start)
	res.SuspectIDs = int64(len(flags))

	cls := time.Now()
	for id, f := range flags {
		_, inT1, err := t1rows.Lookup(id)
		if err != nil {
			return res, err
		}
		switch classifyL1(f, inT1) {
		case l1Added:
			res.Added++
		case l1Changed:
			res.Changed++
		case l1Deleted:
			res.DeletedCand++
		case l1Invisible:
			res.CreatedDeleted++
		}
	}
	res.Classify = time.Since(cls)
	return res, nil
}

type l1flags uint8

const (
	flagNew l1flags = 1 << iota
	flagDead
)

type l1Class int

const (
	l1Added l1Class = iota
	l1Changed
	l1Deleted
	l1Invisible
)

// classifyL1: категория id по флагам версий и наличию в снимке T1.
func classifyL1(f l1flags, inT1 bool) l1Class {
	switch {
	case f&flagNew != 0 && inT1:
		return l1Changed
	case f&flagNew != 0:
		return l1Added
	case f&flagDead != 0 && inT1:
		return l1Deleted
	default:
		return l1Invisible
	}
}
