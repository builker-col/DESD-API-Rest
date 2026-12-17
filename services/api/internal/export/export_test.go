package export

import (
	"bytes"
	"context"
	"encoding/csv"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"desd-api/internal/db"
)

type csvTestStore struct {
	kind       string
	pages      []db.ResultPageExport
	duplicates []db.ResultDuplicateExport
}

func (s csvTestStore) DetectExportKind(context.Context, string) (string, error) {
	return s.kind, nil
}

func (s csvTestStore) ForEachResultPage(_ context.Context, _ string, visit func(db.ResultPageExport) error) error {
	for _, p := range s.pages {
		if err := visit(p); err != nil {
			return err
		}
	}
	return nil
}

func (s csvTestStore) ForEachResultDuplicate(_ context.Context, _ string, visit func(db.ResultDuplicateExport) error) error {
	for _, d := range s.duplicates {
		if err := visit(d); err != nil {
			return err
		}
	}
	return nil
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }

func TestResultsCSVFilePath(t *testing.T) {
	const task = "lote"
	const path = "/documentos/a,b.pdf"
	worker := csvTestStore{
		kind: db.ExportKindWorker,
		pages: []db.ResultPageExport{
			{
				TaskID:           task,
				Filename:         "anterior.pdf",
				Pagina:           1,
				EsRotado:         true,
				ConfRotacion:     floatPtr(79),
				TiempoInferencia: floatPtr(0.12),
			},
			{
				TaskID:           task,
				Filename:         "a,b.pdf",
				FilePath:         path,
				Pagina:           2,
				EsRotado:         true,
				ConfRotacion:     floatPtr(96),
				EsBlanco:         true,
				ConfBlanco:       floatPtr(65.5),
				TiempoInferencia: floatPtr(0.35),
			},
		},
	}
	duplicate := csvTestStore{
		kind: db.ExportKindDuplicate,
		duplicates: []db.ResultDuplicateExport{
			{TaskID: task, Filename: "a,b.pdf", FilePath: path},
			{TaskID: task, Filename: "c.pdf", FilePath: "/documentos/c.pdf", Pagina1: intPtr(1), Pagina2: intPtr(4), Similitud: floatPtr(0.98765)},
		},
	}

	for _, tc := range []struct {
		name, format string
		store        csvTestStore
		want         [][]string
	}{
		{"worker", "normal", worker, [][]string{
			{"task_id", "nombre_archivo", "pagina", "confianza", "nombre_clase", "modelo", "tiempo_inferencia", "file_path"},
			{task, "anterior.pdf", "1", "79.00%", "rotado", "rode", "0.12", ""},
			{task, "a,b.pdf", "2", "96.00%", "rotado", "rode", "0.35", path},
			{task, "a,b.pdf", "2", "65.50%", "en blanco", "blanco", "0.35", path},
		}},
		{"no_tecnico", "no_tecnico", worker, [][]string{
			{"task_id", "nombre_archivo", "pagina", "nombre_clase", "confianza", "file_path"},
			{task, "a,b.pdf", "2", "rotado", "muy probable", path},
			{task, "a,b.pdf", "2", "en blanco", "quizás con error", path},
		}},
		{"duplicate", "normal", duplicate, [][]string{
			{"task_id", "filename", "pagina1", "pagina2", "similitud", "message", "file_path"},
			{task, "a,b.pdf", "", "", "", noDuplicatesMessage, path},
			{task, "c.pdf", "1", "4", "0.98765", "", "/documentos/c.pdf"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "resultados.csv")
			ok, err := ToFile(t.Context(), tc.store, task, tc.format, dest)
			if err != nil || !ok {
				t.Fatalf("ToFile = %v, %v", ok, err)
			}
			data, err := os.ReadFile(dest)
			if err != nil {
				t.Fatal(err)
			}
			assertCSVRecords(t, data, tc.want)
		})
	}
}

func TestFileMetadataCSVFilePath(t *testing.T) {
	var out bytes.Buffer
	apiVersion := "1.1.0"
	totalPages, sampled := 10, "3;7"
	files := []db.ResultFile{
		{Filename: "a.pdf", FilePath: `C:\documentos\a.pdf`, APIVersion: &apiVersion},
		{Filename: "b.pdf", FilePath: "+archivo.zip/b.pdf", TotalPages: &totalPages, SampledPages: &sampled},
	}
	if err := WriteFileMetadataCSV(&out, "lote", files); err != nil {
		t.Fatal(err)
	}
	assertCSVRecords(t, out.Bytes(), [][]string{
		{"task_id", "nombre_archivo", "formato", "dpi_x", "dpi_y", "tiene_ocr", "compresion", "file_path", "version_api", "paginas_totales", "paginas_muestra"},
		{"lote", "a.pdf", "", "", "", "", "", `C:\documentos\a.pdf`, "1.1.0", "", ""},
		{"lote", "b.pdf", "", "", "", "", "", "'+archivo.zip/b.pdf", "", "10", "3;7"},
	})
}

func assertCSVRecords(t *testing.T, data []byte, want [][]string) {
	t.Helper()
	got, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CSV records = %q, want %q", got, want)
	}
}
