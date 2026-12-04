package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// La ruta sale del archivo enlazado; los resultados sin enlace se asocian por
// nombre cuando no es ambiguo.
const postgresResultExport = `
		SELECT item.data, COALESCE(linked.file_path, files.file_path)
		FROM result_item item
		LEFT JOIN result_file linked ON linked.id = item.result_file_id
		LEFT JOIN (
			SELECT LOWER(filename) AS filename,
			       CASE WHEN MIN(file_path) = MAX(file_path) THEN MIN(file_path) END AS file_path
			FROM result_file WHERE task_id = $1
			GROUP BY LOWER(filename)
		) files ON item.result_file_id IS NULL
		       AND files.filename = LOWER(COALESCE(item.data->>'nombre_archivo', item.data->>'filename'))
		WHERE item.task_id = $1
		ORDER BY item.id
	`

func (s *Store) HasResultItems(ctx context.Context, taskID string) (bool, error) {
	var one int
	err := s.pool.QueryRow(ctx, `SELECT 1 FROM result_item WHERE task_id = $1 LIMIT 1`, taskID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) FirstResultItem(ctx context.Context, taskID string) ([]byte, error) {
	raw, err := scanResultExport(s.pool.QueryRow(ctx, postgresResultExport+" LIMIT 1", taskID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return raw, err
}

func (s *Store) ResultItemKeys(ctx context.Context, taskID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT jsonb_object_keys(data) AS k
		FROM result_item WHERE task_id = $1
	`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err == nil {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func (s *Store) ForEachResultItem(ctx context.Context, taskID string, visit func([]byte) error) error {
	rows, err := s.pool.Query(ctx, postgresResultExport, taskID)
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
