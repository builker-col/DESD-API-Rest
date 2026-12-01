package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

const postgresResultExport = `
		SELECT item.data, prediction.nombre_archivo, prediction.pagina::text, prediction.modelo,
		       prediction.nombre_clase, prediction.confianza_pct::text, prediction.tiempo_inferencia::text,
		       duplicate.filename, duplicate.pagina1::text, duplicate.pagina2::text,
		       duplicate.similitud::text, duplicate.message
		FROM result_item item
		LEFT JOIN result_prediction prediction ON prediction.result_item_id = item.id
		LEFT JOIN result_duplicate duplicate ON duplicate.result_item_id = item.id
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
