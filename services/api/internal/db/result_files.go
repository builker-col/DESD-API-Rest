package db

import (
	"context"
	"time"

	"desd-api/internal/version"
)

func (s *Store) ListResultFileMetadata(ctx context.Context, resultID int) ([]ResultFile, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, filename, file_path, file_format, dpi_x, dpi_y, has_ocr, compression, dup_revisado, carpeta, api_version, total_pages, sampled_pages
		FROM result_file WHERE result_id = $1 ORDER BY id
	`, resultID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanResultFileMetadata(rows)
}

func (s *SQLServerStore) ListResultFileMetadata(ctx context.Context, resultID int) ([]ResultFile, error) {
	rows, err := s.pool.QueryContext(ctx, `
		SELECT id, filename, file_path, file_format, dpi_x, dpi_y, has_ocr, compression, dup_revisado, carpeta, api_version, total_pages, sampled_pages
		FROM dbo.result_file WHERE result_id = @p1 ORDER BY id
	`, resultID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanResultFileMetadata(rows)
}

func scanResultFileMetadata(rows interface {
	Next() bool
	Scan(...any) error
	Err() error
}) ([]ResultFile, error) {
	var files []ResultFile
	for rows.Next() {
		var f ResultFile
		if err := rows.Scan(&f.ID, &f.Filename, &f.FilePath, &f.FileFormat, &f.DPIX, &f.DPIY, &f.HasOCR, &f.Compression, &f.DupRevisado, &f.Carpeta, &f.APIVersion, &f.TotalPages, &f.SampledPages); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

// InsertResultFile registra un archivo antes de publicar sus páginas, para que
// los workers puedan referenciarlo.
func (s *Store) InsertResultFile(ctx context.Context, resultID int, taskID string, f ResultFile) (int, error) {
	var id int
	err := s.pool.QueryRow(ctx, `
		INSERT INTO result_file (result_id, task_id, filename, file_path, source, pages, size_bytes, created_at,
		                         file_format, dpi_x, dpi_y, has_ocr, compression, carpeta, api_version, total_pages, sampled_pages, empresa_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17,
		        (SELECT empresa_id FROM result WHERE id = $1))
		RETURNING id
	`, resultFileArgs(resultID, taskID, f, time.Now())...).Scan(&id)
	return id, err
}

func (s *SQLServerStore) InsertResultFile(ctx context.Context, resultID int, taskID string, f ResultFile) (int, error) {
	var id int
	err := s.pool.QueryRowContext(ctx, `
		INSERT INTO dbo.result_file (result_id, task_id, filename, file_path, source, pages, size_bytes, created_at,
		                             file_format, dpi_x, dpi_y, has_ocr, compression, carpeta, api_version, total_pages, sampled_pages, empresa_id)
		OUTPUT INSERTED.id
		SELECT @p1, @p2, @p3, @p4, @p5, @p6, @p7, @p8, @p9, @p10, @p11, @p12, @p13, @p14, @p15, @p16, @p17, r.empresa_id
		FROM dbo.result r WHERE r.id = @p1
	`, resultFileArgs(resultID, taskID, f, time.Now().UTC())...).Scan(&id)
	return id, err
}

func resultFileArgs(resultID int, taskID string, f ResultFile, createdAt time.Time) []any {
	source := f.Source
	if source == "" {
		source = "api"
	}
	carpeta := f.Carpeta
	if carpeta == nil {
		carpeta = ExtractCarpeta(f.FilePath)
	}
	return []any{resultID, taskID, f.Filename, f.FilePath, source, f.Pages, f.SizeBytes, createdAt,
		f.FileFormat, f.DPIX, f.DPIY, f.HasOCR, f.Compression, carpeta, version.API, f.TotalPages, f.SampledPages}
}

func (s *Store) SetResultFilePages(ctx context.Context, fileID, pages int) error {
	_, err := s.pool.Exec(ctx, `UPDATE result_file SET pages = $1, total_pages = COALESCE(total_pages, $1) WHERE id = $2`, pages, fileID)
	return err
}

func (s *SQLServerStore) SetResultFilePages(ctx context.Context, fileID, pages int) error {
	_, err := s.pool.ExecContext(ctx, `UPDATE dbo.result_file SET pages = @p1, total_pages = COALESCE(total_pages, @p1) WHERE id = @p2`, pages, fileID)
	return err
}

// DeleteResultFile retira un archivo del que no se publicó ninguna página.
func (s *Store) DeleteResultFile(ctx context.Context, fileID int) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM result_file WHERE id = $1`, fileID)
	return err
}

func (s *SQLServerStore) DeleteResultFile(ctx context.Context, fileID int) error {
	_, err := s.pool.ExecContext(ctx, `DELETE FROM dbo.result_file WHERE id = @p1`, fileID)
	return err
}
