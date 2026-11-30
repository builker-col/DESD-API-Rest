package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func (s *SQLServerStore) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := s.pool.QueryRowContext(ctx, `
		SELECT TOP (1) id, username, password, role, is_admin, is_active, created_at, updated_at
		FROM dbo.[user] WHERE username = @p1
	`, username).Scan(&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt)
	if err == sql.ErrNoRows {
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

func (s *SQLServerStore) GetUserByID(ctx context.Context, id int) (*User, error) {
	var u User
	err := s.pool.QueryRowContext(ctx, `
		SELECT TOP (1) id, username, password, role, is_admin, is_active, created_at, updated_at
		FROM dbo.[user] WHERE id = @p1
	`, id).Scan(&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt)
	if err == sql.ErrNoRows {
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

func (s *SQLServerStore) ResolveUserID(ctx context.Context, username string) (int, error) {
	u, err := s.GetUserByUsername(ctx, username)
	if err != nil {
		return 0, err
	}
	if u != nil {
		return u.ID, nil
	}
	var id int
	err = s.pool.QueryRowContext(ctx, `SELECT TOP (1) id FROM dbo.[user] ORDER BY id ASC`).Scan(&id)
	return id, err
}

func (s *SQLServerStore) ListUsers(ctx context.Context, roleFilter string) ([]User, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if roleFilter != "" {
		rows, err = s.pool.QueryContext(ctx, `
			SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
			FROM dbo.[user] WHERE role = @p1 ORDER BY id ASC
		`, roleFilter)
	} else {
		rows, err = s.pool.QueryContext(ctx, `
			SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
			FROM dbo.[user] ORDER BY id ASC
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
		aRows, err := s.pool.QueryContext(ctx, `
			SELECT encargado_id, user_id
			FROM dbo.encargado_users
			WHERE encargado_id IN (SELECT id FROM OPENJSON(@p1) WITH (id int '$'))
			ORDER BY user_id ASC
		`, sqlServerIDList(encIDs))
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

func (s *SQLServerStore) CreateUser(ctx context.Context, username, rawPassword, role string, isActive bool) (*User, error) {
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
	now := time.Now().UTC()
	var u User
	err = s.pool.QueryRowContext(ctx, `
		INSERT INTO dbo.[user] (username, password, role, is_admin, is_active, created_at, updated_at)
		OUTPUT INSERTED.id, INSERTED.username, INSERTED.password, INSERTED.role, INSERTED.is_admin, INSERTED.is_active, INSERTED.created_at, INSERTED.updated_at
		VALUES (@p1, @p2, @p3, @p4, @p5, @p6, @p6)
	`, username, string(hash), role, isAdmin, isActive, now).Scan(
		&u.ID, &u.Username, &u.Password, &u.Role, &u.IsAdmin, &u.IsActive, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *SQLServerStore) UpdateUser(ctx context.Context, id int, username, rawPassword, role *string, isActive *bool) (*User, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var existing User
	err = tx.QueryRowContext(ctx, `
		SELECT id, username, password, role, is_admin, is_active, created_at, updated_at
		FROM dbo.[user] WITH (UPDLOCK) WHERE id = @p1
	`, id).Scan(&existing.ID, &existing.Username, &existing.Password, &existing.Role, &existing.IsAdmin,
		&existing.IsActive, &existing.CreatedAt, &existing.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prevRole := existing.EffectiveRole()
	existing.Role = prevRole
	existing.IsAdmin = prevRole == RoleAdmin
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
	existing.UpdatedAt = time.Now().UTC()

	err = tx.QueryRowContext(ctx, `
		UPDATE dbo.[user]
		SET username = @p1, password = @p2, role = @p3, is_admin = @p4, is_active = @p5, updated_at = @p6
		OUTPUT INSERTED.id, INSERTED.username, INSERTED.password, INSERTED.role, INSERTED.is_admin, INSERTED.is_active, INSERTED.created_at, INSERTED.updated_at
		WHERE id = @p7
	`, existing.Username, existing.Password, existing.Role, existing.IsAdmin, existing.IsActive, existing.UpdatedAt, id).Scan(
		&existing.ID, &existing.Username, &existing.Password, &existing.Role, &existing.IsAdmin, &existing.IsActive, &existing.CreatedAt, &existing.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if prevRole == RoleEncargado && existing.Role != RoleEncargado {
		if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.encargado_users WHERE encargado_id = @p1`, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if existing.IsRoleEncargado() {
		existing.AssignedUserIDs, _ = s.GetAssignedUserIDs(ctx, id)
	}
	return &existing, nil
}

func (s *SQLServerStore) UpdateUserPassword(ctx context.Context, id int, rawPassword string) (bool, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(rawPassword), 10)
	if err != nil {
		return false, err
	}
	tag, err := s.pool.ExecContext(ctx, `
		UPDATE dbo.[user]
		SET password = @p1, updated_at = @p2
		WHERE id = @p3
	`, string(hash), time.Now().UTC(), id)
	return affected(tag, err)
}

func (s *SQLServerStore) DeleteUser(ctx context.Context, id int) (bool, error) {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	// SQL Server prohibits two cascading foreign keys from the same parent.
	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.encargado_users WHERE encargado_id = @p1 OR user_id = @p1`, id); err != nil {
		return false, err
	}
	deleted, err := affected(tx.ExecContext(ctx, `DELETE FROM dbo.[user] WHERE id = @p1`, id))
	if err != nil {
		return false, err
	}
	return deleted, tx.Commit()
}

// --- Encargado <-> Users Assignments ---

func (s *SQLServerStore) GetAssignedUserIDs(ctx context.Context, encargadoID int) ([]int, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT user_id FROM dbo.encargado_users WHERE encargado_id = @p1 ORDER BY user_id ASC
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

func (s *SQLServerStore) ListAssignedUsers(ctx context.Context, encargadoID int) ([]User, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT u.id, u.username, u.password, u.role, u.is_admin, u.is_active, u.created_at, u.updated_at
		FROM dbo.encargado_users eu
		JOIN dbo.[user] u ON u.id = eu.user_id
		WHERE eu.encargado_id = @p1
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

func (s *SQLServerStore) SetAssignedUsers(ctx context.Context, encargadoID int, userIDs []int) ([]User, error) {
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

	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if len(unique) > 0 {
		var existingCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM dbo.[user] WHERE id IN (SELECT id FROM OPENJSON(@p1) WITH (id int '$'))`, sqlServerIDList(unique)).Scan(&existingCount); err != nil {
			return nil, err
		}
		if existingCount != len(unique) {
			return nil, fmt.Errorf("one or more assigned user_ids do not exist")
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.encargado_users WITH (HOLDLOCK) WHERE encargado_id = @p1`, encargadoID); err != nil {
		return nil, err
	}
	for _, uid := range unique {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO dbo.encargado_users (encargado_id, user_id, created_at)
			VALUES (@p1, @p2, SYSUTCDATETIME())
		`, encargadoID, uid); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.ListAssignedUsers(ctx, encargadoID)
}

func (s *SQLServerStore) AssignUserToEncargado(ctx context.Context, encargadoID, userID int) error {
	if encargadoID == userID {
		return fmt.Errorf("encargado cannot be assigned to themselves")
	}
	_, err := s.pool.ExecContext(ctx, `
		INSERT INTO dbo.encargado_users (encargado_id, user_id, created_at)
		SELECT @p1, @p2, SYSUTCDATETIME()
		WHERE NOT EXISTS (
			SELECT 1 FROM dbo.encargado_users WITH (UPDLOCK, HOLDLOCK)
			WHERE encargado_id = @p1 AND user_id = @p2
		)
	`, encargadoID, userID)
	return err
}

func (s *SQLServerStore) UnassignUserFromEncargado(ctx context.Context, encargadoID, userID int) (bool, error) {
	tag, err := s.pool.ExecContext(ctx, `
		DELETE FROM dbo.encargado_users WHERE encargado_id = @p1 AND user_id = @p2
	`, encargadoID, userID)
	return affected(tag, err)
}

func (s *SQLServerStore) IsUserAssignedToEncargado(ctx context.Context, encargadoID, userID int) (bool, error) {
	var exists bool
	err := s.pool.QueryRowContext(ctx, `
		SELECT CONVERT(bit, CASE WHEN EXISTS (SELECT 1 FROM dbo.encargado_users WHERE encargado_id = @p1 AND user_id = @p2) THEN 1 ELSE 0 END)
	`, encargadoID, userID).Scan(&exists)
	return exists, err
}

func (s *SQLServerStore) CanUserAccessOwner(ctx context.Context, viewer *User, ownerUserID int) (bool, error) {
	return canAccessOwner(ctx, viewer, ownerUserID, s.IsUserAssignedToEncargado)
}

// --- Allowed IPs ---

func (s *SQLServerStore) ListAllowedIPs(ctx context.Context) ([]AllowedIP, error) {
	rows, err := s.pool.QueryContext(ctx, `SELECT id, ip, is_active, created_at, updated_at FROM dbo.allowed_ips ORDER BY id ASC`)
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

func (s *SQLServerStore) GetAllowedIP(ctx context.Context, id int) (*AllowedIP, error) {
	var a AllowedIP
	err := s.pool.QueryRowContext(ctx, `SELECT id, ip, is_active, created_at, updated_at FROM dbo.allowed_ips WHERE id = @p1`, id).
		Scan(&a.ID, &a.IP, &a.IsActive, &a.CreatedAt, &a.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &a, err
}

func (s *SQLServerStore) CreateAllowedIP(ctx context.Context, ip string, isActive bool) (*AllowedIP, error) {
	now := time.Now().UTC()
	var a AllowedIP
	err := s.pool.QueryRowContext(ctx, `
		INSERT INTO dbo.allowed_ips (ip, is_active, created_at, updated_at)
		OUTPUT INSERTED.id, INSERTED.ip, INSERTED.is_active, INSERTED.created_at, INSERTED.updated_at
		VALUES (@p1, @p2, @p3, @p3)
	`, ip, isActive, now).Scan(&a.ID, &a.IP, &a.IsActive, &a.CreatedAt, &a.UpdatedAt)
	if err == nil {
		s.InvalidateIPCache()
	}
	return &a, err
}

func (s *SQLServerStore) UpdateAllowedIP(ctx context.Context, id int, ip *string, isActive *bool) (*AllowedIP, error) {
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
	existing.UpdatedAt = time.Now().UTC()
	err = s.pool.QueryRowContext(ctx, `
		UPDATE dbo.allowed_ips SET ip = @p1, is_active = @p2, updated_at = @p3
		OUTPUT INSERTED.id, INSERTED.ip, INSERTED.is_active, INSERTED.created_at, INSERTED.updated_at
		WHERE id = @p4
	`, existing.IP, existing.IsActive, existing.UpdatedAt, id).Scan(&existing.ID, &existing.IP, &existing.IsActive, &existing.CreatedAt, &existing.UpdatedAt)
	if err == nil {
		s.InvalidateIPCache()
	}
	return existing, err
}

func (s *SQLServerStore) DeleteAllowedIP(ctx context.Context, id int) (bool, error) {
	tag, err := s.pool.ExecContext(ctx, `DELETE FROM dbo.allowed_ips WHERE id = @p1`, id)
	if err == nil {
		s.InvalidateIPCache()
	}
	return affected(tag, err)
}
