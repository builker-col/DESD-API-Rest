package db

import (
	"database/sql"
	"encoding/json"
)

type resultExportRow interface {
	Scan(...any) error
}

// scanResultExport añade la ruta del archivo al JSON original del resultado.
func scanResultExport(row resultExportRow) ([]byte, error) {
	var raw []byte
	var filePath sql.NullString
	if err := row.Scan(&raw, &filePath); err != nil {
		return nil, err
	}
	if filePath.String == "" {
		return raw, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return raw, nil
	}
	fields["file_path"], _ = json.Marshal(filePath.String)
	return json.Marshal(fields)
}
