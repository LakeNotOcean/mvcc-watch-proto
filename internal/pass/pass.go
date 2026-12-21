// Проходы L0/L1/L2 и снимки таблицы для прототипа №1.
package pass

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/jackc/pgx/v5"

	"mvccwatch/internal/merkle"
)

// decodeHash: server-side hex-md5 в 16 байт.
func decodeHash(s string) (merkle.RowHash, error) {
	var h merkle.RowHash
	b, err := hex.DecodeString(s)
	if err != nil {
		return h, fmt.Errorf("decode row hash: %w", err)
	}
	if len(b) != len(h) {
		return h, fmt.Errorf("row hash length %d, want %d", len(b), len(h))
	}
	copy(h[:], b)
	return h, nil
}

// beginReadTx: транзакция REPEATABLE READ READ ONLY для согласованного снимка.
func beginReadTx(ctx context.Context, conn *pgx.Conn) (pgx.Tx, error) {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin read tx: %w", err)
	}
	return tx, nil
}

// snapshotBounds: xmin и xmax текущего снимка, метрика xmin-горизонта.
func snapshotBounds(ctx context.Context, tx pgx.Tx) (xmin, xmax string, err error) {
	err = tx.QueryRow(ctx,
		`SELECT pg_snapshot_xmin(pg_current_snapshot())::text,
		        pg_snapshot_xmax(pg_current_snapshot())::text`).Scan(&xmin, &xmax)
	if err != nil {
		return "", "", fmt.Errorf("snapshot bounds: %w", err)
	}
	return xmin, xmax, nil
}
