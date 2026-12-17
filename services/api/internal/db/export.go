package db

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

func (s *Store) DetectExportKind(ctx context.Context, taskID string) (string, error) {
	var one int
	err := s.pool.QueryRow(ctx, `
		SELECT 1
		FROM result_page rp
		JOIN result_file rf ON rf.id = rp.result_file_id
		WHERE rf.task_id = $1
		LIMIT 1
	`, taskID).Scan(&one)
	if err == nil {
		return ExportKindWorker, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}

	err = s.pool.QueryRow(ctx, `
		SELECT 1
		FROM result_file rf
		LEFT JOIN result_duplicate rd ON rd.result_file_id = rf.id
		WHERE rf.task_id = $1
		  AND (rf.dup_revisado OR rd.result_file_id IS NOT NULL)
		LIMIT 1
	`, taskID).Scan(&one)
	if err == nil {
		return ExportKindDuplicate, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return "", err
}

func (s *Store) ForEachResultPage(ctx context.Context, taskID string, visit func(ResultPageExport) error) error {
	rows, err := s.pool.Query(ctx, `
		SELECT rf.id, rf.task_id, rf.filename, rf.file_path, rp.pagina,
		       rp.es_rotado, rp.conf_rotacion::double precision,
		       rp.es_inclinado, rp.conf_inclinacion::double precision,
		       rp.tiene_corte, rp.conf_corte::double precision,
		       rp.es_ilegible, rp.conf_legibilidad::double precision,
		       rp.es_blanco, rp.es_blanco_dudoso, rp.conf_blanco::double precision,
		       rp.fallo, rp.tiempo_inferencia::double precision
		FROM result_page rp
		JOIN result_file rf ON rf.id = rp.result_file_id
		WHERE rf.task_id = $1
		ORDER BY rf.id, rp.pagina
	`, taskID)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		item, err := scanResultPageExport(rows)
		if err != nil {
			return err
		}
		if err := visit(item); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) ForEachResultDuplicate(ctx context.Context, taskID string, visit func(ResultDuplicateExport) error) error {
	rows, err := s.pool.Query(ctx, `
		SELECT rf.task_id, rf.filename, rf.file_path,
		       rd.pagina1, rd.pagina2, rd.similitud::double precision
		FROM result_file rf
		LEFT JOIN result_duplicate rd ON rd.result_file_id = rf.id
		WHERE rf.task_id = $1
		  AND (rf.dup_revisado OR rd.result_file_id IS NOT NULL)
		ORDER BY rf.id, rd.pagina1, rd.pagina2
	`, taskID)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		item, err := scanResultDuplicateExport(rows)
		if err != nil {
			return err
		}
		if err := visit(item); err != nil {
			return err
		}
	}
	return rows.Err()
}
