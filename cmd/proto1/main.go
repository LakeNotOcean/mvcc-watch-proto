// Command proto
// замерщик прототипа №1: сравнение стоимости
// L0 (сигналы pg_stat), L1 (xmin-фильтр), L2 (полный хэш-скан + Merkle).
//
// Подкоманды:
//
// proto1 gen [flags], server-side генерация таблицы bench
//
// пдключение: через флаг dsn или через переменные окружения PG* (PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE)
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/jackc/pgx/v5"

	"mvccwatch/internal/gen"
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
	fmt.Fprintln(os.Stderr, "использование: proto1 gen [флаги]")
}

// пересоздаёт таблицу bench и наполняет её данными
func runGen(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	var (
		dsn   = fs.String("dsn", "", "DSN без пароля (пароль — PGPASSWORD); пусто — env PG*")
		table = fs.String("table", gen.Default().Table, "имя таблицы")
		rows  = fs.Int64("rows", gen.Default().Rows, "число строк")
		batch = fs.Int64("batch", gen.Default().Batch, "строк в одном INSERT")
		seed  = fs.Float64("seed", gen.Default().Seed, "аргумент setseed, [0..1]")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	conn, err := pgx.Connect(ctx, *dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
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
	var (
		n    int64
		size string
	)
	stats := fmt.Sprintf(
		`SELECT count(*), pg_size_pretty(pg_total_relation_size(%s))`,
		pgx.Identifier{cfg.Table}.Sanitize())
	err = conn.QueryRow(ctx, stats).Scan(&n, &size)
	if err != nil {
		return fmt.Errorf("stats: %w", err)
	}
	fmt.Printf("table=%s rows=%d size=%s duration=%s rate=%.0f rows/s\n",
		cfg.Table, n, size, dur.Round(time.Millisecond),
		float64(cfg.Rows)/dur.Seconds())
	return nil
}
