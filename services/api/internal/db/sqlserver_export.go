package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const sqlServerResultExport = `
		SELECT %s item.data, prediction.nombre_archivo, prediction.pagina, prediction.modelo,
		       prediction.nombre_clase, prediction.confianza_pct, prediction.tiempo_inferencia,
		       duplicate.filename, duplicate.pagina1, duplicate.pagina2, duplicate.similitud, duplicate.message,
		       files.file_path
		FROM dbo.result_item item
		LEFT JOIN dbo.result_prediction prediction ON prediction.result_item_id = item.id
		LEFT JOIN dbo.result_duplicate duplicate ON duplicate.result_item_id = item.id
		LEFT JOIN (
			SELECT LOWER(filename) COLLATE Latin1_General_100_BIN2 AS filename,
			       CASE WHEN MIN(file_path COLLATE Latin1_General_100_BIN2) = MAX(file_path COLLATE Latin1_General_100_BIN2)
			            THEN MIN(file_path COLLATE Latin1_General_100_BIN2) END AS file_path
			FROM dbo.result_file WHERE task_id = @p1
			GROUP BY LOWER(filename) COLLATE Latin1_General_100_BIN2
		) files ON files.filename = LOWER(COALESCE(prediction.nombre_archivo, duplicate.filename,
		                                           JSON_VALUE(item.data, '$.nombre_archivo'),
		                                           JSON_VALUE(item.data, '$.filename'))) COLLATE Latin1_General_100_BIN2
		WHERE item.task_id = @p1
		ORDER BY item.id
	`

func (s *SQLServerStore) HasResultItems(ctx context.Context, taskID string) (bool, error) {
	var one int
	err := s.pool.QueryRowContext(ctx, `SELECT TOP (1) 1 FROM dbo.result_item WHERE task_id = @p1`, taskID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *SQLServerStore) FirstResultItem(ctx context.Context, taskID string) ([]byte, error) {
	raw, err := scanResultExport(s.pool.QueryRowContext(ctx, fmt.Sprintf(sqlServerResultExport, "TOP (1)"), taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}

func (s *SQLServerStore) ResultItemKeys(ctx context.Context, taskID string) ([]string, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT DISTINCT keys.[key]
		FROM dbo.result_item item
		CROSS APPLY OPENJSON(item.data) AS keys
		WHERE item.task_id = @p1
	`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *SQLServerStore) ForEachResultItem(ctx context.Context, taskID string, visit func([]byte) error) error {
	rows, err := s.pool.QueryContext(ctx, fmt.Sprintf(sqlServerResultExport, ""), taskID)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		raw, err := scanResultExport(rows)
		if err != nil {
			return err
		}
		if err := visit(raw); err != nil {
			return err
		}
	}
	return rows.Err()
}
