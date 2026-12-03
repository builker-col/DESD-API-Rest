package db

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
)

type resultExportRow interface {
	Scan(...any) error
}

func scanResultExport(row resultExportRow) ([]byte, error) {
	var raw []byte
	var filename, model, class, page, confidence, inferenceTime sql.NullString
	var duplicateFile, firstPage, secondPage, similarity, message, filePath sql.NullString

	if err := row.Scan(&raw, &filename, &page, &model, &class, &confidence, &inferenceTime,
		&duplicateFile, &firstPage, &secondPage, &similarity, &message, &filePath); err != nil {
		return nil, err
	}
	if !filename.Valid && !duplicateFile.Valid && !filePath.Valid {
		return raw, nil
	}

	// Column presence, extra keys and numeric spellings are part of the legacy CSV.
	// Keep the original cell when the relational representation would change it.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return raw, nil
	}
	if filePath.String != "" {
		fields["file_path"], _ = json.Marshal(filePath.String)
	}
	for _, field := range []struct {
		key   string
		value sql.NullString
	}{
		{"nombre_archivo", filename}, {"modelo", model}, {"nombre_clase", class},
		{"filename", duplicateFile}, {"message", message},
	} {
		if !field.value.Valid {
			continue
		}
		if bytes.HasPrefix(fields[field.key], []byte{'"'}) {
			fields[field.key], _ = json.Marshal(field.value.String)
		}
	}

	for _, field := range []struct {
		key   string
		value sql.NullString
	}{
		{"pagina", page}, {"tiempo_inferencia", inferenceTime}, {"pagina1", firstPage},
		{"pagina2", secondPage}, {"similitud", similarity},
	} {
		if field.value.Valid && bytes.Equal(fields[field.key], []byte(field.value.String)) {
			fields[field.key] = json.RawMessage(field.value.String)
		}
	}
	if confidence.Valid {
		if value, err := strconv.ParseFloat(confidence.String, 64); err == nil {
			canonical, _ := json.Marshal(fmt.Sprintf("%.2f%%", value))
			if bytes.Equal(fields["confianza"], canonical) {
				fields["confianza"] = canonical
			}
		}
	}
	return json.Marshal(fields)
}
