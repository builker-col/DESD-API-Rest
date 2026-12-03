package db

import "context"

func (s *Store) ListResultFileMetadata(ctx context.Context, resultID int) ([]ResultFile, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT filename, file_path, file_format, dpi_x, dpi_y, has_ocr, compression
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
		SELECT filename, file_path, file_format, dpi_x, dpi_y, has_ocr, compression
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
		if err := rows.Scan(&f.Filename, &f.FilePath, &f.FileFormat, &f.DPIX, &f.DPIY, &f.HasOCR, &f.Compression); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}
