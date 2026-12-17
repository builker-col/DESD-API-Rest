package db

import (
	"context"
	"database/sql"
	"errors"
)

func (s *SQLServerStore) DetectExportKind(ctx context.Context, taskID string) (string, error) {
	var one int
	err := s.pool.QueryRowContext(ctx, `
		SELECT TOP (1) 1
		FROM dbo.result_page rp
		JOIN dbo.result_file rf ON rf.id = rp.result_file_id
		WHERE rf.task_id = @p1
	`, taskID).Scan(&one)
	if err == nil {
		return ExportKindWorker, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}

	err = s.pool.QueryRowContext(ctx, `
		SELECT TOP (1) 1
		FROM dbo.result_file rf
		LEFT JOIN dbo.result_duplicate rd ON rd.result_file_id = rf.id
		WHERE rf.task_id = @p1
		  AND (rf.dup_revisado = 1 OR rd.result_file_id IS NOT NULL)
	`, taskID).Scan(&one)
	if err == nil {
		return ExportKindDuplicate, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return "", err
}

func (s *SQLServerStore) ForEachResultPage(ctx context.Context, taskID string, visit func(ResultPageExport) error) error {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT rf.id, rf.task_id, rf.filename, rf.file_path, rp.pagina,
		       rp.es_rotado, CAST(rp.conf_rotacion AS float),
		       rp.es_inclinado, CAST(rp.conf_inclinacion AS float),
		       rp.tiene_corte, CAST(rp.conf_corte AS float),
		       rp.es_ilegible, CAST(rp.conf_legibilidad AS float),
		       rp.es_blanco, rp.es_blanco_dudoso, CAST(rp.conf_blanco AS float),
		       rp.fallo, CAST(rp.tiempo_inferencia AS float)
		FROM dbo.result_page rp
		JOIN dbo.result_file rf ON rf.id = rp.result_file_id
		WHERE rf.task_id = @p1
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

func (s *SQLServerStore) ForEachResultDuplicate(ctx context.Context, taskID string, visit func(ResultDuplicateExport) error) error {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT rf.task_id, rf.filename, rf.file_path,
		       rd.pagina1, rd.pagina2, CAST(rd.similitud AS float)
		FROM dbo.result_file rf
		LEFT JOIN dbo.result_duplicate rd ON rd.result_file_id = rf.id
		WHERE rf.task_id = @p1
		  AND (rf.dup_revisado = 1 OR rd.result_file_id IS NOT NULL)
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
