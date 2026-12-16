package db

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5"
)

// DefaultEmpresaCode es el código del proyecto por defecto inicial; el vigente
// se marca con is_default. Recibe los resultados sin
// proyecto explícito ni membresía única.
const DefaultEmpresaCode = "DEFAULT"

// ErrEmpresaNotAllowed indica que el proyecto pedido no existe, está inactivo o
// el usuario no es miembro activo de él.
var ErrEmpresaNotAllowed = errors.New("empresa no permitida para el usuario")

// Un administrador puede usar cualquier proyecto activo; el resto de usuarios,
// solo aquellos en los que tienen una membresía activa.
const pgEmpresaAllowed = `
	SELECT e.id FROM empresa e
	WHERE e.id = $1 AND e.is_active
	  AND (EXISTS (SELECT 1 FROM "user" u WHERE u.id = $2 AND (u.is_admin OR u.role = 'admin'))
	       OR EXISTS (SELECT 1 FROM empresa_usuario m
	                  WHERE m.empresa_id = e.id AND m.user_id = $2 AND m.is_active))`

// Sin proyecto explícito se usa la única membresía activa del usuario o, si no
// hay exactamente una, el proyecto por defecto.
const pgEmpresaImplicit = `
	SELECT COALESCE(
	    (SELECT MIN(m.empresa_id) FROM empresa_usuario m JOIN empresa e ON e.id = m.empresa_id
	     WHERE m.user_id = $1 AND m.is_active AND e.is_active HAVING COUNT(*) = 1),
	    (SELECT id FROM empresa WHERE is_default))`

const sqlServerEmpresaAllowed = `
	SELECT e.id FROM dbo.empresa e
	WHERE e.id = @p1 AND e.is_active = 1
	  AND (EXISTS (SELECT 1 FROM dbo.[user] u WHERE u.id = @p2 AND (u.is_admin = 1 OR u.role = 'admin'))
	       OR EXISTS (SELECT 1 FROM dbo.empresa_usuario m
	                  WHERE m.empresa_id = e.id AND m.user_id = @p2 AND m.is_active = 1))`

const sqlServerEmpresaImplicit = `
	SELECT COALESCE(
	    (SELECT MIN(m.empresa_id) FROM dbo.empresa_usuario m JOIN dbo.empresa e ON e.id = m.empresa_id
	     WHERE m.user_id = @p1 AND m.is_active = 1 AND e.is_active = 1 HAVING COUNT(*) = 1),
	    (SELECT id FROM dbo.empresa WHERE is_default = 1))`

// resolveEmpresa devuelve el proyecto de una tarea nueva. requested <= 0 pide
// la resolución implícita.
func (s *Store) resolveEmpresa(ctx context.Context, tx pgx.Tx, userID, requested int) (int, error) {
	if requested > 0 {
		var id int
		err := tx.QueryRow(ctx, pgEmpresaAllowed, requested, userID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrEmpresaNotAllowed
		}
		return id, err
	}
	var id *int
	if err := tx.QueryRow(ctx, pgEmpresaImplicit, userID).Scan(&id); err != nil {
		return 0, err
	}
	if id == nil {
		return 0, errors.New("no existe el proyecto por defecto")
	}
	return *id, nil
}

func (s *SQLServerStore) resolveEmpresa(ctx context.Context, tx *sql.Tx, userID, requested int) (int, error) {
	if requested > 0 {
		var id int
		err := tx.QueryRowContext(ctx, sqlServerEmpresaAllowed, requested, userID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrEmpresaNotAllowed
		}
		return id, err
	}
	var id sql.NullInt64
	if err := tx.QueryRowContext(ctx, sqlServerEmpresaImplicit, userID).Scan(&id); err != nil {
		return 0, err
	}
	if !id.Valid {
		return 0, errors.New("no existe el proyecto por defecto")
	}
	return int(id.Int64), nil
}

// Empresa es un proyecto al que pertenecen resultados y usuarios.
type Empresa struct {
	ID       int    `json:"id"`
	Codigo   string `json:"codigo_visible"`
	Nombre   string `json:"nombre"`
	IsActive bool   `json:"is_active"`
	// IsDefault marca el proyecto que recibe las cargas sin proyecto.
	IsDefault bool `json:"is_default"`
	// Modelos que el proyecto puede usar.
	Modelos []string `json:"modelos"`
}

// EmpresaMember es la membresía de un usuario en un proyecto.
type EmpresaMember struct {
	UserID   int    `json:"user_id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	IsActive bool   `json:"is_active"`
}

// DefaultEmpresaMemberRole es el rol de una membresía creada sin rol explícito.
const DefaultEmpresaMemberRole = "user"

func scanEmpresas(next func() bool, scan func(...any) error, rowsErr func() error) ([]Empresa, error) {
	empresas := []Empresa{}
	for next() {
		var e Empresa
		if err := scan(&e.ID, &e.Codigo, &e.Nombre, &e.IsActive, &e.IsDefault); err != nil {
			return nil, err
		}
		empresas = append(empresas, e)
	}
	return empresas, rowsErr()
}

func scanMembers(next func() bool, scan func(...any) error, rowsErr func() error) ([]EmpresaMember, error) {
	members := []EmpresaMember{}
	for next() {
		var m EmpresaMember
		if err := scan(&m.UserID, &m.Username, &m.Role, &m.IsActive); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, rowsErr()
}

// --- PostgreSQL ---

// ListUserEmpresas devuelve los proyectos activos que el usuario puede elegir al
// subir un lote: todos para un administrador, sus membresías activas para el resto.
func (s *Store) ListUserEmpresas(ctx context.Context, userID int) ([]Empresa, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.id, e.codigo_visible, e.nombre, e.is_active, e.is_default FROM empresa e
		WHERE e.is_active
		  AND (EXISTS (SELECT 1 FROM "user" u WHERE u.id = $1 AND (u.is_admin OR u.role = 'admin'))
		       OR EXISTS (SELECT 1 FROM empresa_usuario m
		                  WHERE m.empresa_id = e.id AND m.user_id = $1 AND m.is_active))
		ORDER BY e.nombre, e.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	empresas, err := scanEmpresas(rows.Next, rows.Scan, rows.Err)
	if err != nil {
		return nil, err
	}
	return s.withModels(ctx, empresas)
}

func (s *Store) ListEmpresas(ctx context.Context) ([]Empresa, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, codigo_visible, nombre, is_active, is_default FROM empresa ORDER BY nombre, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	empresas, err := scanEmpresas(rows.Next, rows.Scan, rows.Err)
	if err != nil {
		return nil, err
	}
	return s.withModels(ctx, empresas)
}

func (s *Store) CreateEmpresa(ctx context.Context, codigo, nombre string, isActive bool) (*Empresa, error) {
	var e Empresa
	err := s.pool.QueryRow(ctx, `
		INSERT INTO empresa (codigo_visible, nombre, is_active) VALUES ($1, $2, $3)
		RETURNING id, codigo_visible, nombre, is_active, is_default
	`, codigo, nombre, isActive).Scan(&e.ID, &e.Codigo, &e.Nombre, &e.IsActive, &e.IsDefault)
	e.Modelos = []string{}
	return &e, err
}

// UpdateEmpresa cambia los campos no nulos; devuelve nil si el proyecto no existe.
func (s *Store) UpdateEmpresa(ctx context.Context, id int, codigo, nombre *string, isActive *bool) (*Empresa, error) {
	var e Empresa
	err := s.pool.QueryRow(ctx, `
		UPDATE empresa SET codigo_visible = COALESCE($2, codigo_visible), nombre = COALESCE($3, nombre),
		                   is_active = COALESCE($4, is_active)
		WHERE id = $1
		RETURNING id, codigo_visible, nombre, is_active, is_default
	`, id, codigo, nombre, isActive).Scan(&e.ID, &e.Codigo, &e.Nombre, &e.IsActive, &e.IsDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.Modelos, err = s.ListEmpresaModelos(ctx, id)
	return &e, err
}

func (s *Store) ListEmpresaMembers(ctx context.Context, empresaID int) ([]EmpresaMember, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.user_id, u.username, m.role, m.is_active
		FROM empresa_usuario m JOIN "user" u ON u.id = m.user_id
		WHERE m.empresa_id = $1 ORDER BY u.username`, empresaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMembers(rows.Next, rows.Scan, rows.Err)
}

// SetEmpresaMember crea o actualiza la membresía. role vacío conserva el rol
// actual o usa DefaultEmpresaMemberRole; isActive nil conserva el estado o lo activa.
// Devuelve nil si el proyecto o el usuario no existen.
func (s *Store) SetEmpresaMember(ctx context.Context, empresaID, userID int, role string, isActive *bool) (*EmpresaMember, error) {
	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM empresa WHERE id = $1) AND EXISTS (SELECT 1 FROM "user" WHERE id = $2)
	`, empresaID, userID).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	var m EmpresaMember
	err := s.pool.QueryRow(ctx, `
		WITH saved AS (
		    INSERT INTO empresa_usuario (empresa_id, user_id, role, is_active)
		    VALUES ($1, $2, COALESCE(NULLIF($3, ''), $5), COALESCE($4, TRUE))
		    ON CONFLICT (empresa_id, user_id) DO UPDATE SET
		        role = COALESCE(NULLIF($3, ''), empresa_usuario.role),
		        is_active = COALESCE($4, empresa_usuario.is_active)
		    RETURNING user_id, role, is_active
		)
		SELECT saved.user_id, u.username, saved.role, saved.is_active FROM saved JOIN "user" u ON u.id = saved.user_id
	`, empresaID, userID, role, isActive, DefaultEmpresaMemberRole).Scan(&m.UserID, &m.Username, &m.Role, &m.IsActive)
	return &m, err
}

func (s *Store) RemoveEmpresaMember(ctx context.Context, empresaID, userID int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM empresa_usuario WHERE empresa_id = $1 AND user_id = $2`, empresaID, userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// --- SQL Server ---

func (s *SQLServerStore) ListUserEmpresas(ctx context.Context, userID int) ([]Empresa, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT e.id, e.codigo_visible, e.nombre, e.is_active, e.is_default FROM dbo.empresa e
		WHERE e.is_active = 1
		  AND (EXISTS (SELECT 1 FROM dbo.[user] u WHERE u.id = @p1 AND (u.is_admin = 1 OR u.role = 'admin'))
		       OR EXISTS (SELECT 1 FROM dbo.empresa_usuario m
		                  WHERE m.empresa_id = e.id AND m.user_id = @p1 AND m.is_active = 1))
		ORDER BY e.nombre, e.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	empresas, err := scanEmpresas(rows.Next, rows.Scan, rows.Err)
	if err != nil {
		return nil, err
	}
	return s.withModels(ctx, empresas)
}

func (s *SQLServerStore) ListEmpresas(ctx context.Context) ([]Empresa, error) {
	rows, err := s.pool.QueryContext(ctx, `SELECT id, codigo_visible, nombre, is_active, is_default FROM dbo.empresa ORDER BY nombre, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	empresas, err := scanEmpresas(rows.Next, rows.Scan, rows.Err)
	if err != nil {
		return nil, err
	}
	return s.withModels(ctx, empresas)
}

func (s *SQLServerStore) CreateEmpresa(ctx context.Context, codigo, nombre string, isActive bool) (*Empresa, error) {
	var e Empresa
	err := s.pool.QueryRowContext(ctx, `
		INSERT INTO dbo.empresa (codigo_visible, nombre, is_active)
		OUTPUT INSERTED.id, INSERTED.codigo_visible, INSERTED.nombre, INSERTED.is_active, INSERTED.is_default
		VALUES (@p1, @p2, @p3)
	`, codigo, nombre, isActive).Scan(&e.ID, &e.Codigo, &e.Nombre, &e.IsActive, &e.IsDefault)
	e.Modelos = []string{}
	return &e, err
}

func (s *SQLServerStore) UpdateEmpresa(ctx context.Context, id int, codigo, nombre *string, isActive *bool) (*Empresa, error) {
	var e Empresa
	err := s.pool.QueryRowContext(ctx, `
		UPDATE dbo.empresa SET codigo_visible = COALESCE(@p2, codigo_visible), nombre = COALESCE(@p3, nombre),
		                       is_active = COALESCE(@p4, is_active)
		OUTPUT INSERTED.id, INSERTED.codigo_visible, INSERTED.nombre, INSERTED.is_active, INSERTED.is_default
		WHERE id = @p1
	`, id, codigo, nombre, isActive).Scan(&e.ID, &e.Codigo, &e.Nombre, &e.IsActive, &e.IsDefault)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.Modelos, err = s.ListEmpresaModelos(ctx, id)
	return &e, err
}

func (s *SQLServerStore) ListEmpresaMembers(ctx context.Context, empresaID int) ([]EmpresaMember, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT m.user_id, u.username, m.role, m.is_active
		FROM dbo.empresa_usuario m JOIN dbo.[user] u ON u.id = m.user_id
		WHERE m.empresa_id = @p1 ORDER BY u.username`, empresaID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMembers(rows.Next, rows.Scan, rows.Err)
}

func (s *SQLServerStore) SetEmpresaMember(ctx context.Context, empresaID, userID int, role string, isActive *bool) (*EmpresaMember, error) {
	var exists bool
	if err := s.pool.QueryRowContext(ctx, `
		SELECT CONVERT(bit, CASE WHEN EXISTS (SELECT 1 FROM dbo.empresa WHERE id = @p1)
		                          AND EXISTS (SELECT 1 FROM dbo.[user] WHERE id = @p2) THEN 1 ELSE 0 END)
	`, empresaID, userID).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	var m EmpresaMember
	err := s.pool.QueryRowContext(ctx, `
		SET NOCOUNT ON;
		DECLARE @saved TABLE (user_id int, role varchar(50), is_active bit);
		MERGE dbo.empresa_usuario WITH (HOLDLOCK) AS target
		USING (SELECT @p1 AS empresa_id, @p2 AS user_id) AS source
		   ON target.empresa_id = source.empresa_id AND target.user_id = source.user_id
		WHEN MATCHED THEN UPDATE SET
		    role = COALESCE(NULLIF(@p3, ''), target.role),
		    is_active = COALESCE(@p4, target.is_active)
		WHEN NOT MATCHED THEN INSERT (empresa_id, user_id, role, is_active)
		    VALUES (@p1, @p2, COALESCE(NULLIF(@p3, ''), @p5), COALESCE(@p4, 1))
		OUTPUT INSERTED.user_id, INSERTED.role, INSERTED.is_active INTO @saved;
		SELECT saved.user_id, u.username, saved.role, saved.is_active
		FROM @saved saved JOIN dbo.[user] u ON u.id = saved.user_id;
	`, empresaID, userID, role, isActive, DefaultEmpresaMemberRole).Scan(&m.UserID, &m.Username, &m.Role, &m.IsActive)
	return &m, err
}

func (s *SQLServerStore) RemoveEmpresaMember(ctx context.Context, empresaID, userID int) (bool, error) {
	return affected(s.pool.ExecContext(ctx, `DELETE FROM dbo.empresa_usuario WHERE empresa_id = @p1 AND user_id = @p2`, empresaID, userID))
}
