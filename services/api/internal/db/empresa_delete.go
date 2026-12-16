package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrEmpresaDefault indica que se intentó borrar el proyecto por defecto.
	ErrEmpresaDefault = errors.New("el proyecto por defecto no se puede eliminar")
	// ErrEmpresaHasResults indica que el proyecto tiene procesamientos guardados.
	ErrEmpresaHasResults = errors.New("el proyecto tiene procesamientos")
)

// DeleteEmpresa borra un proyecto sin procesamientos, junto con sus membresías y
// modelos. Devuelve false si no existe.
func (s *Store) DeleteEmpresa(ctx context.Context, id int) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)

	// El bloqueo impide que entren tareas nuevas mientras se comprueba.
	var isDefault bool
	err = tx.QueryRow(ctx, `SELECT is_default FROM empresa WHERE id = $1 FOR UPDATE`, id).Scan(&isDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if isDefault {
		return false, ErrEmpresaDefault
	}
	var used bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM result WHERE empresa_id = $1)`, id).Scan(&used); err != nil {
		return false, err
	}
	if used {
		return false, ErrEmpresaHasResults
	}
	// empresa_modelo se borra en cascada.
	if _, err := tx.Exec(ctx, `DELETE FROM empresa_usuario WHERE empresa_id = $1`, id); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM empresa WHERE id = $1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *SQLServerStore) DeleteEmpresa(ctx context.Context, id int) (bool, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var isDefault bool
	err = tx.QueryRowContext(ctx, `SELECT is_default FROM dbo.empresa WITH (UPDLOCK, HOLDLOCK) WHERE id = @p1`, id).Scan(&isDefault)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if isDefault {
		return false, ErrEmpresaDefault
	}
	var used bool
	if err := tx.QueryRowContext(ctx, `
		SELECT CONVERT(bit, CASE WHEN EXISTS (SELECT 1 FROM dbo.result WHERE empresa_id = @p1) THEN 1 ELSE 0 END)
	`, id).Scan(&used); err != nil {
		return false, err
	}
	if used {
		return false, ErrEmpresaHasResults
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.empresa_usuario WHERE empresa_id = @p1`, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.empresa WHERE id = @p1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
