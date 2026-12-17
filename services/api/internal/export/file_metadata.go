package export

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"unicode"

	"desd-api/internal/db"
)

func WriteFileMetadataCSV(w io.Writer, taskID string, files []db.ResultFile) error {
	csvWriter := csv.NewWriter(w)
	if err := csvWriter.Write([]string{"task_id", "nombre_archivo", "formato", "dpi_x", "dpi_y", "tiene_ocr", "compresion", "file_path", "version_api", "paginas_totales", "paginas_muestra"}); err != nil {
		return err
	}
	taskID = spreadsheetText(taskID)
	for _, f := range files {
		ocr := ""
		if f.HasOCR != nil {
			ocr = "no"
			if *f.HasOCR {
				ocr = "si"
			}
		}
		if err := csvWriter.Write([]string{
			taskID, spreadsheetText(f.Filename), metadataText(f.FileFormat),
			metadataDPI(f.DPIX), metadataDPI(f.DPIY), ocr, metadataText(f.Compression),
			spreadsheetText(f.FilePath), metadataText(f.APIVersion),
			metadataInt(f.TotalPages), metadataText(f.SampledPages),
		}); err != nil {
			return err
		}
	}
	csvWriter.Flush()
	return csvWriter.Error()
}

func metadataText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func metadataInt(value *int) string {
	if value == nil {
		return ""
	}
	return strconv.Itoa(*value)
}

func metadataDPI(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}

func spreadsheetText(value string) string {
	// CSV quoting alone does not prevent spreadsheets from evaluating formulas.
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") ||
		strings.HasPrefix(value, "\n") || (trimmed != "" && strings.ContainsRune("=+-@", rune(trimmed[0]))) {
		return "'" + value
	}
	return value
}
