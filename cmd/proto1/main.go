// Command proto
// замерщик прототипа №1: сравнение стоимости
// L0 (сигналы pg_stat), L1 (xmin-фильтр), L2 (полный хэш-скан + Merkle).
//
// Подкоманды:
//
// proto1 gen [flags], server-side генерация таблицы bench
// proto1 l0 [flags], дешёвые сигналы pg_stat без чтения таблицы
// proto1 snap [flags], снимок T1: дерево Merkle (json) и файл построчных хэшей
// proto1 diff [flags], проход T2 относительно снимка T1, -mode l1|l2
// proto1 mutate [flags], контролируемые изменения между T1 и T2
//
// подключение: через флаг dsn или через переменные окружения PG* (PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE)
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/jackc/pgx/v5"

	"mvccwatch/internal/gen"
	"mvccwatch/internal/merkle"
	"mvccwatch/internal/pass"
)

const (
	dsnHelp          = "DSN без пароля"
	defaultLeafWidth = 65536
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var err error
	switch os.Args[1] {
	case "gen":
		err = runGen(ctx, os.Args[2:])
	case "l0":
		err = runL0(ctx, os.Args[2:])
	case "snap":
		err = runSnap(ctx, os.Args[2:])
	case "diff":
		err = runDiff(ctx, os.Args[2:])
	case "mutate":
		err = runMutate(ctx, os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ошибка:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "использование: proto1 <gen|l0|snap|diff|mutate> [флаги]")
}

func connect(ctx context.Context, dsn string) (*pgx.Conn, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	return conn, nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("encode result: %w", err)
	}
	return nil
}

// пересоздаёт таблицу bench и наполняет её данными
func runGen(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	var (
		dsn   = fs.String("dsn", "", dsnHelp)
		table = fs.String("table", gen.Default().Table, "имя таблицы")
		rows  = fs.Int64("rows", gen.Default().Rows, "число строк")
		batch = fs.Int64("batch", gen.Default().Batch, "строк в одном INSERT")
		seed  = fs.Float64("seed", gen.Default().Seed, "аргумент setseed, [0..1]")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	conn, err := connect(ctx, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()

	cfg := gen.Config{
		Table:    *table,
		Rows:     *rows,
		Batch:    *batch,
		Seed:     *seed,
		Progress: os.Stderr,
	}
	if err := gen.Reset(ctx, conn, cfg.Table); err != nil {
		return err
	}
	dur, err := gen.Generate(ctx, conn, cfg)
	if err != nil {
		return err
	}
	// число строк проверено побатчево в Generate (RowsAffected)
	var size string
	stats := `SELECT pg_size_pretty(pg_total_relation_size($1::regclass))`
	err = conn.QueryRow(ctx, stats, pgx.Identifier{cfg.Table}.Sanitize()).Scan(&size)
	if err != nil {
		return fmt.Errorf("stats: %w", err)
	}
	fmt.Printf("table=%s rows=%d size=%s duration=%s rate=%.0f rows/s\n",
		cfg.Table, cfg.Rows, size, dur.Round(time.Millisecond),
		float64(cfg.Rows)/dur.Seconds())
	return nil
}

// печатает сигналы pg_stat без чтения таблицы
func runL0(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("l0", flag.ContinueOnError)
	var (
		dsn   = fs.String("dsn", "", dsnHelp)
		table = fs.String("table", gen.Default().Table, "имя таблицы")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	conn, err := connect(ctx, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	res, err := pass.L0(ctx, conn, *table)
	if err != nil {
		return err
	}
	return printJSON(res)
}

// строит снимок T1: дерево Merkle в json и бинарный файл построчных хэшей
func runSnap(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("snap", flag.ContinueOnError)
	var (
		dsn       = fs.String("dsn", "", dsnHelp)
		table     = fs.String("table", gen.Default().Table, "имя таблицы")
		out       = fs.String("out", "t1.json", "файл метаданных и дерева снимка")
		rowsPath  = fs.String("rows", "t1.rows.bin", "бинарный файл построчных (id, hash)")
		leafWidth = fs.Int64("leaf-width", defaultLeafWidth, "ширина листа Merkle в id")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	conn, err := connect(ctx, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()

	rw, err := pass.CreateRowFile(*rowsPath)
	if err != nil {
		return err
	}
	res, err := pass.Snapshot(ctx, conn, *table, *leafWidth, rw)
	if err != nil {
		_ = rw.Close()
		_ = os.Remove(*rowsPath)
		return err
	}
	rowsWritten := rw.Rows()
	if err := rw.Close(); err != nil {
		return err
	}
	doc := struct {
		Table       string `json:"table"`
		RowsWritten int64  `json:"rows_written"`
		pass.SnapshotResult
	}{Table: *table, RowsWritten: rowsWritten, SnapshotResult: res}
	b, err := json.MarshalIndent(doc, "", " ")
	if err != nil {
		return fmt.Errorf("marshal snapshot: %w", err)
	}
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		_ = os.Remove(*rowsPath)
		return fmt.Errorf("write %s: %w", *out, err)
	}
	return printJSON(map[string]any{
		"table":        *table,
		"rows":         res.Rows,
		"rows_written": rowsWritten,
		"leaves":       res.Leaves,
		"w1":           res.W1,
		"scan_ns":      res.Scan.Nanoseconds(),
		"out":          *out,
		"rows_file":    *rowsPath,
	})
}

// выполняет проход T2 (l1 или l2) относительно снимка T1
func runDiff(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	var (
		dsn      = fs.String("dsn", "", dsnHelp)
		table    = fs.String("table", gen.Default().Table, "имя таблицы")
		mode     = fs.String("mode", "l2", "режим: l1 или l2")
		classify = fs.String("classify", pass.ClassifySort, "классификация L1: sort (sort-merge) или binary (бинарный поиск, совместимость)")
		snapPath = fs.String("snap", "t1.json", "файл снимка T1")
		rowsPath = fs.String("rows", "t1.rows.bin", "файл построчных хэшей T1")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(*snapPath)
	if err != nil {
		return fmt.Errorf("read snapshot %s: %w", *snapPath, err)
	}
	var snap struct {
		W1   string       `json:"w1"`
		Tree *merkle.Tree `json:"tree"`
	}
	if err := json.Unmarshal(b, &snap); err != nil {
		return fmt.Errorf("parse snapshot %s: %w", *snapPath, err)
	}
	t1rows, err := pass.OpenRowFile(*rowsPath)
	if err != nil {
		return err
	}
	defer func() { _ = t1rows.Close() }()
	conn, err := connect(ctx, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()

	switch *mode {
	case "l1":
		if snap.W1 == "" {
			return fmt.Errorf("snapshot %s has no w1", *snapPath)
		}
		res, err := pass.L1(ctx, conn, *table, snap.W1, t1rows, *classify)
		if err != nil {
			return err
		}
		return printJSON(res)
	case "l2":
		if snap.Tree == nil {
			return fmt.Errorf("snapshot %s has no tree", *snapPath)
		}
		res, err := pass.L2Diff(ctx, conn, *table, snap.Tree, t1rows)
		if err != nil {
			return err
		}
		return printJSON(res)
	default:
		return fmt.Errorf("unknown mode %q, want l1 or l2", *mode)
	}
}

// вносит контролируемые изменения и печатает ground truth
func runMutate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("mutate", flag.ContinueOnError)
	var (
		dsn     = fs.String("dsn", "", dsnHelp)
		table   = fs.String("table", gen.Default().Table, "имя таблицы")
		profile = fs.String("profile", "", "append, upd_random, delete или mixed")
		pct     = fs.Float64("pct", 1, "доля изменений, %")
		seed    = fs.Float64("seed", gen.Default().Seed, "аргумент setseed, [0..1]")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	conn, err := connect(ctx, *dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	res, err := pass.Mutate(ctx, conn, *table, *profile, *pct, *seed)
	if err != nil {
		return err
	}
	return printJSON(res)
}
