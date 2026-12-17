package export

import (
	"bytes"
	"context"
	"testing"

	"desd-api/internal/db"
)

type sampleStore struct{ pages []db.ResultPageExport }

func (sampleStore) DetectExportKind(context.Context, string) (string, error) {
	return db.ExportKindWorker, nil
}

func (s sampleStore) ForEachResultPage(_ context.Context, _ string, visit func(db.ResultPageExport) error) error {
	for _, p := range s.pages {
		if err := visit(p); err != nil {
			return err
		}
	}
	return nil
}

func (sampleStore) ForEachResultDuplicate(context.Context, string, func(db.ResultDuplicateExport) error) error {
	return nil
}

func TestStreamCSVListsUnprocessedPages(t *testing.T) {
	conf := 90.0
	page := func(file int, name string, n int) db.ResultPageExport {
		return db.ResultPageExport{ResultFileID: file, TaskID: "lote", Filename: name, FilePath: name, Pagina: n, ConfRotacion: &conf}
	}
	store := sampleStore{[]db.ResultPageExport{page(1, "a.pdf", 2), page(3, "c.pdf", 1)}}
	two, three := 2, 3
	files := []db.ResultFile{
		{ID: 1, Filename: "a.pdf", FilePath: "a.pdf", TotalPages: &three},
		{ID: 2, Filename: "b.pdf", FilePath: "b.pdf", TotalPages: &two},
		{ID: 3, Filename: "c.pdf", FilePath: "c.pdf", TotalPages: &two},
	}
	blank := func(name, n string) []string { return []string{"lote", name, n, "", "", "", "", name} }
	done := func(name, n string) []string {
		return []string{"lote", name, n, "90.00%", "no rotado", "rode", "", name}
	}

	var out bytes.Buffer
	if err := StreamCSV(t.Context(), store, &out, "lote", "normal", workerNormalOrder, files...); err != nil {
		t.Fatal(err)
	}
	assertCSVRecords(t, out.Bytes(), [][]string{
		workerNormalOrder,
		blank("a.pdf", "1"), done("a.pdf", "2"), blank("a.pdf", "3"),
		blank("b.pdf", "1"), blank("b.pdf", "2"),
		done("c.pdf", "1"), blank("c.pdf", "2"),
	})
}
