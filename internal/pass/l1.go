package pass

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Режимы классификации suspects против файла T1.
const (
	ClassifyBinary = "binary" // бинарный поиск на id (исторический, ~21 pread/lookup)
	ClassifySort   = "sort"   // sort-merge курсором (последовательные чтения)
)

// L1Result: итог xmin-прохода.
type L1Result struct {
	W1             string        `json:"w1"`
	Xmin           string        `json:"xmin"`
	Xmax           string        `json:"xmax"`
	ClassifyMode   string        `json:"classify_mode"`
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
// Классификация added/changed использует файл построчных хэшей T1
// (режим binary или sort — см. ClassifyBinary/ClassifySort).
func L1(ctx context.Context, conn *pgx.Conn, table, w1 string, t1rows *RowFile, classifyMode string) (L1Result, error) {
	var res L1Result
	res.W1 = w1
	res.ClassifyMode = classifyMode
	switch classifyMode {
	case ClassifyBinary, ClassifySort:
	default:
		return res, fmt.Errorf("unknown classify mode %q, want %q or %q", classifyMode, ClassifyBinary, ClassifySort)
	}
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
	var sus []suspect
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
		sus = append(sus, suspect{id: id, f: f})
	}
	if err := rows.Err(); err != nil {
		return res, fmt.Errorf("l1 stream: %w", err)
	}
	res.Stream = time.Since(start)

	cls := time.Now()
	var cnt l1counts
	switch classifyMode {
	case ClassifyBinary:
		cnt, err = classifyBinary(sus, t1rows)
	case ClassifySort:
		cnt, err = classifySortMerge(sus, t1rows)
	default:
		return res, fmt.Errorf("unknown classify mode %q, want %q or %q", classifyMode, ClassifyBinary, ClassifySort)
	}
	if err != nil {
		return res, err
	}
	res.Classify = time.Since(cls)
	res.SuspectIDs = cnt.unique
	res.Added = cnt.added
	res.Changed = cnt.changed
	res.DeletedCand = cnt.deleted
	res.CreatedDeleted = cnt.invisible
	return res, nil
}

// suspect: одна строка из xmin/xmax-выборки (id может повторяться).
type suspect struct {
	id int64
	f  l1flags
}

// l1counts: агрегаты классификации unique-набора suspects.
type l1counts struct {
	unique    int64
	added     int64
	changed   int64
	deleted   int64
	invisible int64
}

func (c *l1counts) add(cls l1Class) {
	switch cls {
	case l1Added:
		c.added++
	case l1Changed:
		c.changed++
	case l1Deleted:
		c.deleted++
	case l1Invisible:
		c.invisible++
	}
}

// classifyBinary: исторический путь — map(id→flags) + Lookup бинарным поиском.
func classifyBinary(sus []suspect, t1rows *RowFile) (l1counts, error) {
	flags := make(map[int64]l1flags, len(sus))
	for _, s := range sus {
		flags[s.id] |= s.f
	}
	var cnt l1counts
	cnt.unique = int64(len(flags))
	for id, f := range flags {
		_, inT1, err := t1rows.Lookup(id)
		if err != nil {
			return cnt, err
		}
		cnt.add(classifyL1(f, inT1))
	}
	return cnt, nil
}

// classifySortMerge: сортировка suspects по id, склейка дублей,
// один прямой проход курсором по файлу T1.
func classifySortMerge(sus []suspect, t1rows *RowFile) (l1counts, error) {
	sort.Slice(sus, func(i, j int) bool { return sus[i].id < sus[j].id })
	var cnt l1counts
	cur := t1rows.Cursor()
	for i := 0; i < len(sus); {
		f := sus[i].f
		j := i + 1
		for j < len(sus) && sus[j].id == sus[i].id {
			f |= sus[j].f
			j++
		}
		cnt.unique++
		inT1, err := cur.SeekID(sus[i].id)
		if err != nil {
			return cnt, err
		}
		cnt.add(classifyL1(f, inT1))
		i = j
	}
	return cnt, nil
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
