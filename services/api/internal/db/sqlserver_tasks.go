package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func (s *SQLServerStore) TaskExists(ctx context.Context, taskID string) (bool, error) {
	var id int
	err := s.pool.QueryRowContext(ctx, `SELECT TOP (1) id FROM dbo.result WHERE collection_id = @p1`, taskID).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *SQLServerStore) AllocateUniqueTaskID(ctx context.Context, requested string) (string, error) {
	return allocateTaskID(ctx, requested, s.TaskExists)
}

func (s *SQLServerStore) CreateTask(ctx context.Context, taskID string, userID int, totalFiles int, modelsCSV string) (int, error) {
	now := time.Now().UTC()
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var resultID int
	err = tx.QueryRowContext(ctx, `
		INSERT INTO dbo.result (collection_id, user_id, created_at, updated_at)
		OUTPUT INSERTED.id
		VALUES (@p1, @p2, @p3, @p3)
	`, taskID, userID, now).Scan(&resultID)
	if err != nil {
		return 0, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO dbo.result_status (
			result_id, status, total_files, total_files_processed,
			total_items_expected, total_items_processed, models, last_updated
		)
		VALUES (@p1, 'UPLOADING', @p2, 0, NULL, 0, @p3, @p4)
	`, resultID, totalFiles, modelsCSV, now)
	if err != nil {
		return 0, err
	}

	return resultID, tx.Commit()
}

func (s *SQLServerStore) FinalizeIngestion(ctx context.Context, resultID int, totalFiles int, expectedItems int) (string, error) {
	var status string
	err := s.pool.QueryRowContext(ctx, `
		UPDATE dbo.result_status
		SET total_files = @p1,
		    total_items_expected = @p2,
		    status = CASE
		        WHEN @p2 > 0 AND COALESCE(total_items_processed, 0) >= @p2
		            THEN 'COMPLETED'
		        WHEN COALESCE(total_items_processed, 0) > 0
		            THEN 'RUNNING'
		        ELSE 'PENDING'
		    END,
		    last_updated = @p3
		OUTPUT INSERTED.status
		WHERE result_id = @p4
	`, totalFiles, expectedItems, time.Now().UTC(), resultID).Scan(&status)
	return status, err
}

func (s *SQLServerStore) SetTaskStatus(ctx context.Context, resultID int, status string, totalFiles int) error {
	_, err := s.pool.ExecContext(ctx, `
		UPDATE dbo.result_status
		SET status = @p1, total_files = @p2, last_updated = @p3
		WHERE result_id = @p4
	`, status, totalFiles, time.Now().UTC(), resultID)
	return err
}

func (s *SQLServerStore) GetTaskStatusString(ctx context.Context, taskID string) (string, error) {
	var status string
	err := s.pool.QueryRowContext(ctx, `
		SELECT TOP (1) rs.status
		FROM dbo.result_status rs
		JOIN dbo.result r ON r.id = rs.result_id
		WHERE r.collection_id = @p1
	`, taskID).Scan(&status)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return status, err
}

func (s *SQLServerStore) GetTaskByCollectionID(ctx context.Context, taskID string) (*Result, error) {
	r, err := scanTask(s.pool.QueryRowContext(ctx, `
		SELECT TOP (1) r.id, r.collection_id, r.user_id, u.username, r.created_at, r.updated_at,
		       rs.id, rs.result_id, rs.status, rs.total_files, rs.total_files_processed,
		       rs.total_items_expected, rs.total_items_processed, rs.models, rs.current_file, rs.last_updated
		FROM dbo.result r
		LEFT JOIN dbo.[user] u ON u.id = r.user_id
		LEFT JOIN dbo.result_status rs ON rs.result_id = r.id
		WHERE r.collection_id = @p1
	`, taskID))
	if err == sql.ErrNoRows {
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
func (s *SQLServerStore) ListTasks(ctx context.Context, allowedUserIDs []int, statusFilter, orderType, orderBy string) ([]Result, error) {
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

	where, args := sqlServerTaskFilters(allowedUserIDs, statusFilter)

	query := `
		SELECT r.id, r.collection_id, r.user_id, u.username, r.created_at, r.updated_at,
		       rs.id, rs.result_id, rs.status, rs.total_files, rs.total_files_processed,
		       rs.total_items_expected, rs.total_items_processed, rs.models, rs.current_file, rs.last_updated
		FROM dbo.result r
		LEFT JOIN dbo.[user] u ON u.id = r.user_id
		LEFT JOIN dbo.result_status rs ON rs.result_id = r.id
	`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY %s %s", col, dir)

	rows, err := s.pool.QueryContext(ctx, query, args...)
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

func (s *SQLServerStore) DeleteTask(ctx context.Context, taskID string) error {
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var resID int
	err = tx.QueryRowContext(ctx, `SELECT id FROM dbo.result WITH (UPDLOCK) WHERE collection_id = @p1`, taskID).Scan(&resID)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	// Items might be stored without result_id. Files and linked items cascade.
	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.result_item WHERE task_id = @p1`, taskID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM dbo.result_status WHERE result_id = @p1`, resID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM dbo.result WHERE id = @p1`, resID)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// --- Result Files & Excel Reporting ---

func (s *SQLServerStore) InsertResultFiles(ctx context.Context, resultID int, taskID string, files []ResultFile) error {
	if len(files) == 0 {
		return nil
	}
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	for _, f := range files {
		src := f.Source
		if src == "" {
			src = "api"
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO dbo.result_file (result_id, task_id, filename, file_path, source, pages, size_bytes, created_at,
			                         file_format, dpi_x, dpi_y, has_ocr, compression)
			VALUES (@p1, @p2, @p3, @p4, @p5, @p6, @p7, @p8, @p9, @p10, @p11, @p12, @p13)
		`, resultID, taskID, f.Filename, f.FilePath, src, f.Pages, f.SizeBytes, now,
			f.FileFormat, f.DPIX, f.DPIY, f.HasOCR, f.Compression)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLServerStore) UpdateResultFilesDir(ctx context.Context, taskID, dirPath string) error {
	if dirPath == "" {
		return nil
	}
	dirPath = strings.TrimRight(dirPath, "/\\")
	_, err := s.pool.ExecContext(ctx, `
		UPDATE dbo.result_file
		SET file_path = CONCAT(@p1, N'/', filename)
		WHERE task_id = @p2
	`, dirPath, taskID)
	return err
}

func sqlServerIDList(ids []int) string {
	// Encoding a slice of ints cannot fail. One parameter avoids SQL Server's
	// parameter limit when a user can access many other accounts.
	encoded, _ := json.Marshal(ids)
	return string(encoded)
}

func sqlServerTaskFilters(allowedUserIDs []int, statusFilter string) ([]string, []any) {
	var where []string
	var args []any
	if len(allowedUserIDs) == 1 {
		where = append(where, "r.user_id = @p1")
		args = append(args, allowedUserIDs[0])
	} else if len(allowedUserIDs) > 1 {
		where = append(where, "r.user_id IN (SELECT id FROM OPENJSON(@p1) WITH (id int '$'))")
		args = append(args, sqlServerIDList(allowedUserIDs))
	}
	status := strings.ToUpper(statusFilter)
	switch status {
	case "UPLOADING", "PENDING", "RUNNING", "COMPLETED", "FAILED":
		where = append(where, fmt.Sprintf("rs.status = @p%d", len(args)+1))
		args = append(args, status)
	}
	return where, args
}
