package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5"
)

// SetDefaultEmpresa convierte el proyecto en el único por defecto y lo activa.
// Devuelve false si no existe.
func (s *Store) SetDefaultEmpresa(ctx context.Context, id int) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	var found int
	err = tx.QueryRow(ctx, `SELECT id FROM empresa WHERE id = $1 FOR UPDATE`, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Primero se desmarca el anterior: el índice único no admite dos a la vez.
	if _, err := tx.Exec(ctx, `UPDATE empresa SET is_default = false WHERE is_default AND id <> $1`, id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE empresa SET is_default = true, is_active = true WHERE id = $1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *SQLServerStore) SetDefaultEmpresa(ctx context.Context, id int) (bool, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var found int
	err = tx.QueryRowContext(ctx, `SELECT id FROM dbo.empresa WITH (UPDLOCK, HOLDLOCK) WHERE id = @p1`, id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dbo.empresa SET is_default = 0 WHERE is_default = 1 AND id <> @p1`, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE dbo.empresa SET is_default = 1, is_active = 1 WHERE id = @p1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
