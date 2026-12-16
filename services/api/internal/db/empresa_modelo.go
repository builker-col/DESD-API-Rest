package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// AllModels son los modelos que se pueden asignar a un proyecto. "dude" es la
// detección de duplicados.
var AllModels = []string{"cude", "rode", "legibility", "tilde", "blanco", "dude"}

// ModelNotAllowedError indica que el proyecto no tiene asignados esos modelos.
type ModelNotAllowedError struct{ Models []string }

func (e *ModelNotAllowedError) Error() string {
	return "modelos no asignados al proyecto: " + strings.Join(e.Models, ", ")
}

// checkModels falla si algún modelo de modelsCSV no está en allowed.
func checkModels(allowed []string, modelsCSV string) error {
	var missing []string
	for _, model := range strings.Split(modelsCSV, ",") {
		if model = strings.TrimSpace(model); model != "" && !slices.Contains(allowed, model) {
			missing = append(missing, model)
		}
	}
	if len(missing) > 0 {
		return &ModelNotAllowedError{Models: missing}
	}
	return nil
}

// attachModels completa Modelos en cada proyecto a partir de las filas (empresa_id, modelo).
func attachModels(empresas []Empresa, next func() bool, scan func(...any) error, rowsErr func() error) error {
	byID := map[int][]string{}
	for next() {
		var id int
		var model string
		if err := scan(&id, &model); err != nil {
			return err
		}
		byID[id] = append(byID[id], model)
	}
	for i := range empresas {
		empresas[i].Modelos = append([]string{}, byID[empresas[i].ID]...)
	}
	return rowsErr()
}

func scanModels(next func() bool, scan func(...any) error, rowsErr func() error) ([]string, error) {
	models := []string{}
	for next() {
		var model string
		if err := scan(&model); err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return models, rowsErr()
}

// --- PostgreSQL ---

const (
	pgModelos    = `SELECT modelo FROM empresa_modelo WHERE empresa_id = $1 ORDER BY modelo`
	pgAllModelos = `SELECT empresa_id, modelo FROM empresa_modelo ORDER BY empresa_id, modelo`
)

func (s *Store) withModels(ctx context.Context, empresas []Empresa) ([]Empresa, error) {
	rows, err := s.pool.Query(ctx, pgAllModelos)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return empresas, attachModels(empresas, rows.Next, rows.Scan, rows.Err)
}

func pgModelsIn(ctx context.Context, tx pgx.Tx, empresaID int) ([]string, error) {
	rows, err := tx.Query(ctx, pgModelos, empresaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanModels(rows.Next, rows.Scan, rows.Err)
}

// ListEmpresaModelos devuelve nil si el proyecto no existe.
func (s *Store) ListEmpresaModelos(ctx context.Context, empresaID int) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id int
	if err := tx.QueryRow(ctx, `SELECT id FROM empresa WHERE id = $1`, empresaID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return pgModelsIn(ctx, tx, id)
}

// SetEmpresaModelos reemplaza la lista; devuelve nil si el proyecto no existe.
func (s *Store) SetEmpresaModelos(ctx context.Context, empresaID int, models []string) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var id int
	// El bloqueo serializa dos asignaciones simultáneas al mismo proyecto.
	if err := tx.QueryRow(ctx, `SELECT id FROM empresa WHERE id = $1 FOR UPDATE`, empresaID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM empresa_modelo WHERE empresa_id = $1`, id); err != nil {
		return nil, err
	}
	for _, model := range models {
		if _, err := tx.Exec(ctx, `INSERT INTO empresa_modelo (empresa_id, modelo) VALUES ($1, $2)`, id, model); err != nil {
			return nil, err
		}
	}
	saved, err := pgModelsIn(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return saved, tx.Commit(ctx)
}

// ModelsForUpload resuelve el proyecto igual que CreateTask y devuelve sus modelos.
func (s *Store) ModelsForUpload(ctx context.Context, userID, empresaID int) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	id, err := s.resolveEmpresa(ctx, tx, userID, empresaID)
	if err != nil {
		return nil, err
	}
	return pgModelsIn(ctx, tx, id)
}

// --- SQL Server ---

const (
	sqlServerModelos    = `SELECT modelo FROM dbo.empresa_modelo WHERE empresa_id = @p1 ORDER BY modelo`
	sqlServerAllModelos = `SELECT empresa_id, modelo FROM dbo.empresa_modelo ORDER BY empresa_id, modelo`
)

func (s *SQLServerStore) withModels(ctx context.Context, empresas []Empresa) ([]Empresa, error) {
	rows, err := s.pool.QueryContext(ctx, sqlServerAllModelos)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return empresas, attachModels(empresas, rows.Next, rows.Scan, rows.Err)
}

func sqlServerModelsIn(ctx context.Context, tx *sql.Tx, empresaID int) ([]string, error) {
	rows, err := tx.QueryContext(ctx, sqlServerModelos, empresaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanModels(rows.Next, rows.Scan, rows.Err)
}

func (s *SQLServerStore) ListEmpresaModelos(ctx context.Context, empresaID int) ([]string, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id int
	if err := tx.QueryRowContext(ctx, `SELECT id FROM dbo.empresa WHERE id = @p1`, empresaID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return sqlServerModelsIn(ctx, tx, id)
}

func (s *SQLServerStore) SetEmpresaModelos(ctx context.Context, empresaID int, models []string) ([]string, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var id int
	if err := tx.QueryRowContext(ctx, `SELECT id FROM dbo.empresa WITH (UPDLOCK) WHERE id = @p1`, empresaID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.empresa_modelo WHERE empresa_id = @p1`, id); err != nil {
		return nil, err
	}
	for _, model := range models {
		if _, err := tx.ExecContext(ctx, `INSERT INTO dbo.empresa_modelo (empresa_id, modelo) VALUES (@p1, @p2)`, id, model); err != nil {
			return nil, err
		}
	}
	saved, err := sqlServerModelsIn(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	return saved, tx.Commit()
}

func (s *SQLServerStore) ModelsForUpload(ctx context.Context, userID, empresaID int) ([]string, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id, err := s.resolveEmpresa(ctx, tx, userID, empresaID)
	if err != nil {
		return nil, err
	}
	return sqlServerModelsIn(ctx, tx, id)
}
