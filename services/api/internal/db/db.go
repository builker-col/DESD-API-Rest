package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const (
	RoleAdmin     = "admin"
	RoleEncargado = "encargado"
	RoleUser      = "user"
)

func IsValidRole(role string) bool {
	switch role {
	case RoleAdmin, RoleEncargado, RoleUser:
		return true
	default:
		return false
	}
}

type User struct {
	ID              int       `json:"id"`
	Username        string    `json:"username"`
	Password        string    `json:"-"`
	Role            string    `json:"role"`
	IsAdmin         bool      `json:"is_admin"`
	IsActive        bool      `json:"is_active"`
	AssignedUserIDs []int     `json:"assigned_user_ids,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (u *User) EffectiveRole() string {
	if u == nil {
		return RoleUser
	}
	if u.IsAdmin || u.Role == RoleAdmin {
		return RoleAdmin
	}
	if u.Role == RoleEncargado {
		return RoleEncargado
	}
	return RoleUser
}

func (u *User) IsRoleAdmin() bool {
	return u.EffectiveRole() == RoleAdmin
}

func (u *User) IsRoleEncargado() bool {
	return u.EffectiveRole() == RoleEncargado
}

type ResultStatus struct {
	ID                  int     `json:"id"`
	ResultID            int     `json:"result_id"`
	Status              string  `json:"status"`
	TotalFiles          *int    `json:"total_files"`
	TotalFilesProcessed *int    `json:"total_files_processed"`
	TotalItemsExpected  *int    `json:"total_items_expected,omitempty"`
	TotalItemsProcessed int     `json:"total_items_processed"`
	Models              *string `json:"models"`
	CurrentFile         *string `json:"current_file"`
	// SamplePercent y TotalPages solo existen en lotes procesados por muestra.
	SamplePercent *int      `json:"sample_percent,omitempty"`
	TotalPages    *int      `json:"total_pages,omitempty"`
	LastUpdated   time.Time `json:"last_updated"`
}

type Result struct {
	ID           int           `json:"id"`
	CollectionID string        `json:"collection_id"`
	UserID       int           `json:"user_id"`
	Username     string        `json:"username,omitempty"`
	CreatedAt    time.Time     `json:"created_at"`
	UpdatedAt    time.Time     `json:"updated_at"`
	Status       *ResultStatus `json:"status"`
}

type AllowedIP struct {
	ID        int       `json:"id"`
	IP        string    `json:"ip"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type ResultFile struct {
	ID          int       `json:"id"`
	ResultID    int       `json:"result_id"`
	TaskID      string    `json:"task_id"`
	Filename    string    `json:"filename"`
	FilePath    string    `json:"file_path"`
	Source      string    `json:"source"`
	Pages       int       `json:"pages"`
	SizeBytes   int64     `json:"size_bytes"`
	CreatedAt   time.Time `json:"created_at"`
	FileFormat  *string   `json:"file_format,omitempty"`
	DPIX        *float64  `json:"dpi_x,omitempty"`
	DPIY        *float64  `json:"dpi_y,omitempty"`
	HasOCR      *bool     `json:"has_ocr,omitempty"`
	Compression *string   `json:"compression,omitempty"`
	DupRevisado bool      `json:"dup_revisado"`
	Carpeta     *string   `json:"carpeta,omitempty"`
	APIVersion  *string   `json:"api_version,omitempty"`
	// TotalPages y SampledPages (p. ej. "2;7;9") solo existen en lotes por muestra.
	TotalPages   *int    `json:"total_pages,omitempty"`
	SampledPages *string `json:"sampled_pages,omitempty"`
}

const (
	ExportKindWorker    = "worker"
	ExportKindDuplicate = "duplicate"
)

type ResultPageExport struct {
	ResultFileID     int
	TaskID           string
	Filename         string
	FilePath         string
	Pagina           int
	EsRotado         bool
	ConfRotacion     *float64
	EsInclinado      bool
	ConfInclinacion  *float64
	TieneCorte       bool
	ConfCorte        *float64
	EsIlegible       bool
	ConfLegibilidad  *float64
	EsBlanco         bool
	EsBlancoDudoso   bool
	ConfBlanco       *float64
	Fallo            bool
	TiempoInferencia *float64
}

type ResultDuplicateExport struct {
	TaskID    string
	Filename  string
	FilePath  string
	Pagina1   *int
	Pagina2   *int
	Similitud *float64
}

// ExtractCarpeta obtiene el nombre de la carpeta padre inmediata (número de caja)
// a partir de file_path. Normaliza separadores, salta un segmento .zip intermedio
// y trunca a 50 caracteres para ajustarse a result_file.carpeta.
func ExtractCarpeta(filePath string) *string {
	norm := strings.TrimSpace(strings.ReplaceAll(filePath, `\`, "/"))
	norm = strings.TrimRight(norm, "/")
	if norm == "" {
		return nil
	}
	lastSlash := strings.LastIndex(norm, "/")
	if lastSlash <= 0 {
		return nil
	}
	dir := strings.TrimRight(norm[:lastSlash], "/")
	if dir == "" {
		return nil
	}
	seg := dir
	if idx := strings.LastIndex(dir, "/"); idx >= 0 {
		seg = dir[idx+1:]
	}
	if strings.HasSuffix(strings.ToLower(seg), ".zip") {
		if idx := strings.LastIndex(dir, "/"); idx > 0 {
			parent := strings.TrimRight(dir[:idx], "/")
			seg = parent
			if pIdx := strings.LastIndex(parent, "/"); pIdx >= 0 {
				seg = parent[pIdx+1:]
			}
		} else {
			seg = strings.TrimSuffix(seg, seg[len(seg)-4:])
		}
	}
	seg = strings.TrimSpace(seg)
	if seg == "" || strings.HasSuffix(seg, ":") {
		return nil
	}
	runes := []rune(seg)
	if len(runes) > 50 {
		seg = string(runes[:50])
	}
	return &seg
}

type FileReportRow struct {
	UserID      int
	Username    string
	UserRole    string
	TaskID      string
	Filename    string
	FilePath    string
	Source      string
	Models      string
	Status      string
	Pages       int
	SizeBytes   int64
	AlertsCount int
	ProcessedAt time.Time
	// SamplePercent y TotalPages son nil cuando el lote se procesó completo.
	SamplePercent *int
	TotalPages    *int
}

type Store struct {
	pool *pgxpool.Pool

	ipCache
}

func New(ctx context.Context, connStr string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(connStr)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 16
	cfg.MinConns = 2

	var pool *pgxpool.Pool
	for attempt := 1; attempt <= 30; attempt++ {
		pool, err = pgxpool.NewWithConfig(ctx, cfg)
		if err == nil {
			if pingErr := pool.Ping(ctx); pingErr == nil {
				s := &Store{pool: pool}
				if schemaErr := s.ensureSchema(ctx); schemaErr != nil {
					pool.Close()
					return nil, schemaErr
				}
				return s, nil
			} else {
				pool.Close()
				err = pingErr
			}
		}
		fmt.Printf("[api] Esperando PostgreSQL (intento %d/30): %v\n", attempt, err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return nil, fmt.Errorf("no se pudo conectar a PostgreSQL: %w", err)
}

func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

func (s *Store) ensureSchema(ctx context.Context) error {
	if err := s.migrate(ctx); err != nil {
		return err
	}

	var userCount int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM "user"`).Scan(&userCount); err == nil && userCount == 0 {
		hash, err := bcrypt.GenerateFromPassword([]byte("admin"), 10)
		if err == nil {
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO "user" (username, password, role, is_admin, is_active, created_at, updated_at)
				VALUES ('admin', $1, 'admin', TRUE, TRUE, NOW(), NOW())
				ON CONFLICT (username) DO NOTHING
			`, string(hash))
			fmt.Println("[api] Usuario inicial 'admin' creado automáticamente.")
		}
	}

	for _, ip := range defaultAllowedIPs {
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO allowed_ips (ip, is_active, created_at, updated_at)
			VALUES ($1, TRUE, NOW(), NOW())
			ON CONFLICT (ip) DO NOTHING
		`, ip)
	}

	return nil
}

func (s *Store) IsIPAllowed(ctx context.Context, rawIP string) (bool, error) {
	return s.ipCache.IsIPAllowed(ctx, rawIP, s.activeIPs)
}

func (s *Store) activeIPs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT ip FROM allowed_ips WHERE is_active = TRUE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanIPs(rows)
}

// --- Users & Roles ---

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
		FROM "user" WHERE username = $1 LIMIT 1
	`, username).Scan(&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = u.EffectiveRole()
	u.IsAdmin = u.Role == RoleAdmin
	if u.IsRoleEncargado() {
		if ids, err := s.GetAssignedUserIDs(ctx, u.ID); err == nil {
			u.AssignedUserIDs = ids
		}
	}
	return &u, nil
}

func (s *Store) GetUserByID(ctx context.Context, id int) (*User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
		FROM "user" WHERE id = $1 LIMIT 1
	`, id).Scan(&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u.Role = u.EffectiveRole()
	u.IsAdmin = u.Role == RoleAdmin
	if u.IsRoleEncargado() {
		if ids, err := s.GetAssignedUserIDs(ctx, u.ID); err == nil {
			u.AssignedUserIDs = ids
		}
	}
	return &u, nil
}

func (s *Store) ResolveUserID(ctx context.Context, username string) (int, error) {
	u, err := s.GetUserByUsername(ctx, username)
	if err != nil {
		return 0, err
	}
	if u != nil {
		return u.ID, nil
	}
	var id int
	err = s.pool.QueryRow(ctx, `SELECT id FROM "user" ORDER BY id ASC LIMIT 1`).Scan(&id)
	return id, err
}

func (s *Store) ListUsers(ctx context.Context, roleFilter string) ([]User, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if roleFilter != "" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
			FROM "user" WHERE role = $1 ORDER BY id ASC
		`, roleFilter)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
			FROM "user" ORDER BY id ASC
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]User, 0)
	encargadoIdx := make(map[int]int)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		u.Role = u.EffectiveRole()
		u.IsAdmin = u.Role == RoleAdmin
		if u.IsRoleEncargado() {
			encargadoIdx[u.ID] = len(users)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if len(encargadoIdx) > 0 {
		encIDs := make([]int, 0, len(encargadoIdx))
		for id := range encargadoIdx {
			encIDs = append(encIDs, id)
		}
		aRows, err := s.pool.Query(ctx, `
			SELECT encargado_id, user_id
			FROM encargado_users
			WHERE encargado_id = ANY($1)
			ORDER BY user_id ASC
		`, encIDs)
		if err == nil {
			defer aRows.Close()
			for aRows.Next() {
				var encID, uid int
				if err := aRows.Scan(&encID, &uid); err == nil {
					if idx, ok := encargadoIdx[encID]; ok {
						users[idx].AssignedUserIDs = append(users[idx].AssignedUserIDs, uid)
					}
				}
			}
		}
	}

	return users, nil
}

func (s *Store) CreateUser(ctx context.Context, username, rawPassword, role string, isActive bool) (*User, error) {
	if role == "" {
		role = RoleUser
	}
	if !IsValidRole(role) {
		return nil, fmt.Errorf("invalid role: %s", role)
	}
	isAdmin := role == RoleAdmin

	hash, err := bcrypt.GenerateFromPassword([]byte(rawPassword), 10)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	var u User
	err = s.pool.QueryRow(ctx, `
		INSERT INTO "user" (username, password, role, is_admin, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		RETURNING id, username, password, role, is_admin, is_active, created_at, updated_at
	`, username, string(hash), role, isAdmin, isActive, now).Scan(
		&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) UpdateUser(ctx context.Context, id int, username, rawPassword, role *string, isActive *bool) (*User, error) {
	existing, err := s.GetUserByID(ctx, id)
	if err != nil || existing == nil {
		return nil, err
	}
	prevRole := existing.EffectiveRole()
	if username != nil {
		existing.Username = *username
	}
	if rawPassword != nil && *rawPassword != "" {
		hash, err := bcrypt.GenerateFromPassword([]byte(*rawPassword), 10)
		if err != nil {
			return nil, err
		}
		existing.Password = string(hash)
	}
	if role != nil {
		if !IsValidRole(*role) {
			return nil, fmt.Errorf("invalid role: %s", *role)
		}
		existing.Role = *role
		existing.IsAdmin = *role == RoleAdmin
	}
	if isActive != nil {
		existing.IsActive = *isActive
	}
	existing.UpdatedAt = time.Now()

	err = s.pool.QueryRow(ctx, `
		UPDATE "user"
		SET username = $1, password = $2, role = $3, is_admin = $4, is_active = $5, updated_at = $6
		WHERE id = $7
		RETURNING id, username, password, role, is_admin, is_active, created_at, updated_at
	`, existing.Username, existing.Password, existing.Role, existing.IsAdmin, existing.IsActive, existing.UpdatedAt, id).Scan(
		&existing.ID, &existing.Username, &existing.Password, &existing.Role, &existing.IsAdmin, &existing.IsActive, &existing.CreatedAt, &existing.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if prevRole == RoleEncargado && existing.Role != RoleEncargado {
		_, _ = s.pool.Exec(ctx, `DELETE FROM encargado_users WHERE encargado_id = $1`, id)
		existing.AssignedUserIDs = nil
	} else if existing.IsRoleEncargado() {
		if ids, err := s.GetAssignedUserIDs(ctx, id); err == nil {
			existing.AssignedUserIDs = ids
		}
	}
	return existing, nil
}

func (s *Store) UpdateUserPassword(ctx context.Context, id int, rawPassword string) (bool, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(rawPassword), 10)
	if err != nil {
		return false, err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE "user"
		SET password = $1, updated_at = $2
		WHERE id = $3
	`, string(hash), time.Now(), id)
	return tag.RowsAffected() > 0, err
}

func (s *Store) DeleteUser(ctx context.Context, id int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, id)
	return tag.RowsAffected() > 0, err
}

// --- Encargado <-> Users Assignments ---

func (s *Store) GetAssignedUserIDs(ctx context.Context, encargadoID int) ([]int, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id FROM encargado_users WHERE encargado_id = $1 ORDER BY user_id ASC
	`, encargadoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]int, 0)
	for rows.Next() {
		var uid int
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		ids = append(ids, uid)
	}
	return ids, rows.Err()
}

func (s *Store) ListAssignedUsers(ctx context.Context, encargadoID int) ([]User, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id, u.username, u.password, u.role, u.is_admin, u.is_active, u.created_at, u.updated_at
		FROM encargado_users eu
		JOIN "user" u ON u.id = eu.user_id
		WHERE eu.encargado_id = $1
		ORDER BY u.id ASC
	`, encargadoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make([]User, 0)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		u.Role = u.EffectiveRole()
		u.IsAdmin = u.Role == RoleAdmin
		users = append(users, u)
	}
	return users, rows.Err()
}

func (s *Store) SetAssignedUsers(ctx context.Context, encargadoID int, userIDs []int) ([]User, error) {
	seen := make(map[int]bool, len(userIDs))
	unique := make([]int, 0, len(userIDs))
	for _, uid := range userIDs {
		if uid == encargadoID {
			return nil, fmt.Errorf("encargado cannot be assigned to themselves")
		}
		if uid <= 0 {
			return nil, fmt.Errorf("invalid user_id: %d", uid)
		}
		if !seen[uid] {
			seen[uid] = true
			unique = append(unique, uid)
		}
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if len(unique) > 0 {
		var existingCount int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM "user" WHERE id = ANY($1)`, unique).Scan(&existingCount); err != nil {
			return nil, err
		}
		if existingCount != len(unique) {
			return nil, fmt.Errorf("one or more assigned user_ids do not exist")
		}
	}

	if _, err := tx.Exec(ctx, `DELETE FROM encargado_users WHERE encargado_id = $1`, encargadoID); err != nil {
		return nil, err
	}
	for _, uid := range unique {
		if _, err := tx.Exec(ctx, `
			INSERT INTO encargado_users (encargado_id, user_id, created_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (encargado_id, user_id) DO NOTHING
		`, encargadoID, uid); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.ListAssignedUsers(ctx, encargadoID)
}

func (s *Store) AssignUserToEncargado(ctx context.Context, encargadoID, userID int) error {
	if encargadoID == userID {
		return fmt.Errorf("encargado cannot be assigned to themselves")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO encargado_users (encargado_id, user_id, created_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (encargado_id, user_id) DO NOTHING
	`, encargadoID, userID)
	return err
}

func (s *Store) UnassignUserFromEncargado(ctx context.Context, encargadoID, userID int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM encargado_users WHERE encargado_id = $1 AND user_id = $2
	`, encargadoID, userID)
	return tag.RowsAffected() > 0, err
}

func (s *Store) IsUserAssignedToEncargado(ctx context.Context, encargadoID, userID int) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM encargado_users WHERE encargado_id = $1 AND user_id = $2)
	`, encargadoID, userID).Scan(&exists)
	return exists, err
}

func (s *Store) CanUserAccessOwner(ctx context.Context, viewer *User, ownerUserID int) (bool, error) {
	return canAccessOwner(ctx, viewer, ownerUserID, s.IsUserAssignedToEncargado)
}

// --- Allowed IPs ---

func (s *Store) ListAllowedIPs(ctx context.Context) ([]AllowedIP, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, ip, is_active, created_at, updated_at FROM allowed_ips ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]AllowedIP, 0)
	for rows.Next() {
		var a AllowedIP
		if err := rows.Scan(&a.ID, &a.IP, &a.IsActive, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAllowedIP(ctx context.Context, id int) (*AllowedIP, error) {
	var a AllowedIP
	err := s.pool.QueryRow(ctx, `SELECT id, ip, is_active, created_at, updated_at FROM allowed_ips WHERE id = $1`, id).
		Scan(&a.ID, &a.IP, &a.IsActive, &a.CreatedAt, &a.UpdatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &a, err
}

func (s *Store) CreateAllowedIP(ctx context.Context, ip string, isActive bool) (*AllowedIP, error) {
	now := time.Now()
	var a AllowedIP
	err := s.pool.QueryRow(ctx, `
		INSERT INTO allowed_ips (ip, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $3)
		RETURNING id, ip, is_active, created_at, updated_at
	`, ip, isActive, now).Scan(&a.ID, &a.IP, &a.IsActive, &a.CreatedAt, &a.UpdatedAt)
	if err == nil {
		s.InvalidateIPCache()
	}
	return &a, err
}

func (s *Store) UpdateAllowedIP(ctx context.Context, id int, ip *string, isActive *bool) (*AllowedIP, error) {
	existing, err := s.GetAllowedIP(ctx, id)
	if err != nil || existing == nil {
		return nil, err
	}
	if ip != nil {
		existing.IP = *ip
	}
	if isActive != nil {
		existing.IsActive = *isActive
	}
	existing.UpdatedAt = time.Now()
	err = s.pool.QueryRow(ctx, `
		UPDATE allowed_ips SET ip = $1, is_active = $2, updated_at = $3
		WHERE id = $4
		RETURNING id, ip, is_active, created_at, updated_at
	`, existing.IP, existing.IsActive, existing.UpdatedAt, id).Scan(&existing.ID, &existing.IP, &existing.IsActive, &existing.CreatedAt, &existing.UpdatedAt)
	if err == nil {
		s.InvalidateIPCache()
	}
	return existing, err
}

func (s *Store) DeleteAllowedIP(ctx context.Context, id int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM allowed_ips WHERE id = $1`, id)
	if err == nil {
		s.InvalidateIPCache()
	}
	return tag.RowsAffected() > 0, err
}

// --- Tasks ---

func (s *Store) TaskExists(ctx context.Context, taskID string) (bool, error) {
	var id int
	err := s.pool.QueryRow(ctx, `SELECT id FROM result WHERE collection_id = $1 LIMIT 1`, taskID).Scan(&id)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) AllocateUniqueTaskID(ctx context.Context, requested string) (string, error) {
	return allocateTaskID(ctx, requested, s.TaskExists)
}

// CreateTask registra una tarea en el proyecto empresaID; con empresaID <= 0 lo
// resuelve a partir de las membresías del usuario.
func (s *Store) CreateTask(ctx context.Context, taskID string, userID, empresaID int, totalFiles int, modelsCSV string) (int, error) {
	now := time.Now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	empresaID, err = s.resolveEmpresa(ctx, tx, userID, empresaID)
	if err != nil {
		return 0, err
	}
	allowed, err := pgModelsIn(ctx, tx, empresaID)
	if err != nil {
		return 0, err
	}
	if err := checkModels(allowed, modelsCSV); err != nil {
		return 0, err
	}

	var resultID int
	err = tx.QueryRow(ctx, `
		INSERT INTO result (collection_id, user_id, empresa_id, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $4)
		RETURNING id
	`, taskID, userID, empresaID, now).Scan(&resultID)
	if err != nil {
		return 0, err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO result_status (
			result_id, empresa_id, status, total_files, total_files_processed,
			total_items_expected, total_items_processed, models, last_updated
		)
		VALUES ($1, $2, 'UPLOADING'::resultstatusenum, $3, 0, NULL, 0, $4, $5)
	`, resultID, empresaID, totalFiles, modelsCSV, now)
	if err != nil {
		return 0, err
	}

	return resultID, tx.Commit(ctx)
}

// SetTaskSampling registra que el lote solo procesa una muestra de sus páginas.
func (s *Store) SetTaskSampling(ctx context.Context, resultID, percent int, seed int64, totalPages int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE result_status SET sample_percent = $1, sample_seed = $2, total_pages = $3
		WHERE result_id = $4
	`, percent, seed, totalPages, resultID)
	return err
}

func (s *Store) FinalizeIngestion(ctx context.Context, resultID int, totalFiles int, expectedItems int) (string, error) {
	var status string
	err := s.pool.QueryRow(ctx, `
		UPDATE result_status
		SET total_files = $1,
		    total_items_expected = $2,
		    status = CASE
		        WHEN $2 > 0 AND COALESCE(total_items_processed, 0) >= $2
		            THEN 'COMPLETED'::resultstatusenum
		        WHEN COALESCE(total_items_processed, 0) > 0
		            THEN 'RUNNING'::resultstatusenum
		        ELSE 'PENDING'::resultstatusenum
		    END,
		    last_updated = $3
		WHERE result_id = $4
		RETURNING status::text
	`, totalFiles, expectedItems, time.Now(), resultID).Scan(&status)
	return status, err
}

func (s *Store) SetTaskStatus(ctx context.Context, resultID int, status string, totalFiles int) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE result_status
		SET status = $1::resultstatusenum, total_files = $2, last_updated = $3
		WHERE result_id = $4
	`, status, totalFiles, time.Now(), resultID)
	return err
}

func (s *Store) GetTaskStatusString(ctx context.Context, taskID string) (string, error) {
	var status string
	err := s.pool.QueryRow(ctx, `
		SELECT rs.status::text
		FROM result_status rs
		JOIN result r ON r.id = rs.result_id
		WHERE r.collection_id = $1 AND r.deleted_at IS NULL
		LIMIT 1
	`, taskID).Scan(&status)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	return status, err
}

func (s *Store) GetTaskByCollectionID(ctx context.Context, taskID string) (*Result, error) {
	r, err := scanTask(s.pool.QueryRow(ctx, `
		SELECT r.id, r.collection_id, r.user_id, u.username, r.created_at, r.updated_at,
		       rs.id, rs.result_id, rs.status::text, rs.total_files, rs.total_files_processed,
		       rs.total_items_expected, rs.total_items_processed, rs.models, rs.current_file, rs.last_updated, rs.sample_percent, rs.total_pages
		FROM result r
		LEFT JOIN "user" u ON u.id = r.user_id
		LEFT JOIN result_status rs ON rs.result_id = r.id
		WHERE r.collection_id = $1 AND r.deleted_at IS NULL
		LIMIT 1
	`, taskID))
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListTasks lista tareas filtrando por allowedUserIDs:
//   - nil: sin filtro de usuario (admin viendo todas las tareas)
//   - slice vacío (no nil): retorna lista vacía
//   - 1 o más IDs: filtra por r.user_id IN (...)
func (s *Store) ListTasks(ctx context.Context, allowedUserIDs []int, statusFilter, orderType, orderBy string) ([]Result, error) {
	if allowedUserIDs != nil && len(allowedUserIDs) == 0 {
		return []Result{}, nil
	}

	col := "r.created_at"
	switch orderType {
	case "id":
		col = "r.id"
	case "collection_id":
		col = "r.collection_id"
	case "updated_at":
		col = "r.updated_at"
	}
	dir := "DESC"
	if strings.ToLower(orderBy) == "asc" {
		dir = "ASC"
	}

	where := []string{"r.deleted_at IS NULL"}
	var args []any
	argIdx := 1
	if len(allowedUserIDs) == 1 {
		where = append(where, fmt.Sprintf("r.user_id = $%d", argIdx))
		args = append(args, allowedUserIDs[0])
		argIdx++
	} else if len(allowedUserIDs) > 1 {
		where = append(where, fmt.Sprintf("r.user_id = ANY($%d)", argIdx))
		args = append(args, allowedUserIDs)
		argIdx++
	}
	if statusFilter != "" {
		switch strings.ToUpper(statusFilter) {
		case "UPLOADING", "PENDING", "RUNNING", "COMPLETED", "FAILED":
			where = append(where, fmt.Sprintf("rs.status = $%d::resultstatusenum", argIdx))
			args = append(args, strings.ToUpper(statusFilter))
			argIdx++
		}
	}

	query := `
		SELECT r.id, r.collection_id, r.user_id, u.username, r.created_at, r.updated_at,
		       rs.id, rs.result_id, rs.status::text, rs.total_files, rs.total_files_processed,
		       rs.total_items_expected, rs.total_items_processed, rs.models, rs.current_file, rs.last_updated, rs.sample_percent, rs.total_pages
		FROM result r
		LEFT JOIN "user" u ON u.id = r.user_id
		LEFT JOIN result_status rs ON rs.result_id = r.id
	`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY %s %s", col, dir)

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]Result, 0)
	for rows.Next() {
		r, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteTask marca el lote como borrado y conserva su traza. El collection_id
// sigue reservado.
func (s *Store) DeleteTask(ctx context.Context, taskID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE result SET deleted_at = $1, updated_at = $1
		WHERE collection_id = $2 AND deleted_at IS NULL
	`, time.Now().UTC(), taskID)
	return err
}

// --- Result Files & Excel Reporting ---

func (s *Store) UpdateResultFilesDir(ctx context.Context, taskID, dirPath string) error {
	if dirPath == "" {
		return nil
	}
	dirPath = strings.TrimRight(dirPath, "/\\")
	carpeta := ExtractCarpeta(dirPath + "/_")
	_, err := s.pool.Exec(ctx, `
		UPDATE result_file
		SET file_path = $1 || '/' || filename,
		    carpeta = COALESCE(carpeta, $3)
		WHERE task_id = $2
	`, dirPath, taskID, carpeta)
	return err
}

func (s *Store) ListFileReportRows(
	ctx context.Context,
	allowedUserIDs []int,
	statusFilter string,
	fromTime, toTime *time.Time,
) ([]FileReportRow, error) {
	if allowedUserIDs != nil && len(allowedUserIDs) == 0 {
		return []FileReportRow{}, nil
	}

	where := []string{"r.deleted_at IS NULL"}
	var args []any
	argIdx := 1

	if len(allowedUserIDs) == 1 {
		where = append(where, fmt.Sprintf("r.user_id = $%d", argIdx))
		args = append(args, allowedUserIDs[0])
		argIdx++
	} else if len(allowedUserIDs) > 1 {
		where = append(where, fmt.Sprintf("r.user_id = ANY($%d)", argIdx))
		args = append(args, allowedUserIDs)
		argIdx++
	}

	if statusFilter != "" {
		switch strings.ToUpper(statusFilter) {
		case "UPLOADING", "PENDING", "RUNNING", "COMPLETED", "FAILED":
			where = append(where, fmt.Sprintf("rs.status = $%d::resultstatusenum", argIdx))
			args = append(args, strings.ToUpper(statusFilter))
			argIdx++
		}
	}

	if fromTime != nil {
		where = append(where, fmt.Sprintf("r.created_at >= $%d", argIdx))
		args = append(args, *fromTime)
		argIdx++
	}
	if toTime != nil {
		where = append(where, fmt.Sprintf("r.created_at <= $%d", argIdx))
		args = append(args, *toTime)
		argIdx++
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = " WHERE " + strings.Join(where, " AND ")
	}

	// Consulta archivos registrados en result_file agregando alertas desde result_page y result_duplicate.
	query := `
		WITH filtered_tasks AS (
			SELECT r.id AS result_id,
			       r.collection_id AS task_id,
			       r.user_id,
			       COALESCE(u.username, '') AS username,
			       COALESCE(u.role, 'user') AS user_role,
			       COALESCE(rs.models, '') AS models,
			       COALESCE(rs.status::text, 'PENDING') AS status,
			       r.created_at AS task_created_at,
			       rs.sample_percent
			FROM result r
			LEFT JOIN "user" u ON u.id = r.user_id
			LEFT JOIN result_status rs ON rs.result_id = r.id
			` + whereClause + `
		),
		page_alerts AS (
			SELECT rp.result_file_id,
			       SUM(
			           (CASE WHEN rp.es_rotado AND rp.conf_rotacion >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.es_inclinado AND rp.conf_inclinacion >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.tiene_corte AND rp.conf_corte >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.es_ilegible AND rp.conf_legibilidad >= 80.0 THEN 1 ELSE 0 END) +
			           (CASE WHEN rp.es_blanco OR rp.es_blanco_dudoso THEN 1 ELSE 0 END)
			       )::int AS alerts_count
			FROM result_page rp
			JOIN result_file rf ON rf.id = rp.result_file_id
			JOIN filtered_tasks ft ON ft.result_id = rf.result_id
			GROUP BY rp.result_file_id
		),
		dup_alerts AS (
			SELECT rd.result_file_id, COUNT(*)::int AS alerts_count
			FROM result_duplicate rd
			JOIN result_file rf ON rf.id = rd.result_file_id
			JOIN filtered_tasks ft ON ft.result_id = rf.result_id
			GROUP BY rd.result_file_id
		)
		SELECT ft.user_id,
		       ft.username,
		       ft.user_role,
		       ft.task_id,
		       rf.filename,
		       rf.file_path,
		       rf.source,
		       ft.models,
		       ft.status,
		       rf.pages,
		       rf.size_bytes,
		       COALESCE(pa.alerts_count, 0) + COALESCE(da.alerts_count, 0) AS alerts_count,
		       rf.created_at AS processed_at,
		       ft.sample_percent,
		       rf.total_pages
		FROM filtered_tasks ft
		JOIN result_file rf ON rf.result_id = ft.result_id
		LEFT JOIN page_alerts pa ON pa.result_file_id = rf.id
		LEFT JOIN dup_alerts da ON da.result_file_id = rf.id
		ORDER BY processed_at DESC, task_id ASC, filename ASC
	`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanFileReportRows(rows)
}
