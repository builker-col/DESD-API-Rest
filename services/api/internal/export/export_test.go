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
	items []string
	keys  []string
}

func (s csvTestStore) HasResultItems(context.Context, string) (bool, error) {
	return len(s.items) > 0, nil
}

func (s csvTestStore) FirstResultItem(context.Context, string) ([]byte, error) {
	return []byte(s.items[0]), nil
}

func (s csvTestStore) ResultItemKeys(context.Context, string) ([]string, error) {
	return s.keys, nil
}

func (s csvTestStore) ForEachResultItem(_ context.Context, _ string, visit func([]byte) error) error {
	for _, item := range s.items {
		if err := visit([]byte(item)); err != nil {
			return err
		}
	}
	return nil
}

func TestResultsCSVFilePath(t *testing.T) {
	const task = "lote"
	const path = "/documentos/a,b.pdf"
	worker := csvTestStore{items: []string{
		`{"task_id":"lote","nombre_archivo":"anterior.pdf","pagina":1,"nombre_clase":"rotado","confianza":"79%"}`,
		`{"task_id":"lote","nombre_archivo":"a,b.pdf","pagina":2,"nombre_clase":"rotado","confianza":"96%","file_path":"/documentos/a,b.pdf"}`,
	}}
	duplicate := csvTestStore{
		items: []string{`{"task_id":"lote","filename":"a,b.pdf","message":"Sin duplicados","file_path":"/documentos/a,b.pdf"}`},
		keys:  []string{"task_id", "filename", "message", "file_path"},
	}
	for _, tc := range []struct {
		name, format string
		store        csvTestStore
		want         [][]string
	}{
		{"worker", "normal", worker, [][]string{
			{"task_id", "nombre_archivo", "pagina", "confianza", "nombre_clase", "file_path"},
			{task, "anterior.pdf", "1", "79%", "rotado", ""},
			{task, "a,b.pdf", "2", "96%", "rotado", path},
		}},
		{"no_tecnico", "no_tecnico", worker, [][]string{
			{"task_id", "nombre_archivo", "pagina", "nombre_clase", "confianza", "file_path"},
			{task, "a,b.pdf", "2", "rotado", "muy probable", path},
		}},
		{"duplicate", "normal", duplicate, [][]string{
			{"task_id", "filename", "message", "file_path"},
			{task, "a,b.pdf", "Sin duplicados", path},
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
	files := []db.ResultFile{
		{Filename: "a.pdf", FilePath: `C:\documentos\a.pdf`},
		{Filename: "b.pdf", FilePath: "+archivo.zip/b.pdf"},
	}
	if err := WriteFileMetadataCSV(&out, "lote", files); err != nil {
		t.Fatal(err)
	}
	assertCSVRecords(t, out.Bytes(), [][]string{
		{"task_id", "nombre_archivo", "formato", "dpi_x", "dpi_y", "tiene_ocr", "compresion", "file_path"},
		{"lote", "a.pdf", "", "", "", "", "", `C:\documentos\a.pdf`},
		{"lote", "b.pdf", "", "", "", "", "", "'+archivo.zip/b.pdf"},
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
