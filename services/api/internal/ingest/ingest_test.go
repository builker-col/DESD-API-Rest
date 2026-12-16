package ingest

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"desd-api/internal/config"
)

func TestFilesStreamingRemoveAfterIngest(t *testing.T) {
	sharedDir := t.TempDir()
	stagedDir := t.TempDir()

	removable := filepath.Join(stagedDir, "1_bad.txt")
	keepable := filepath.Join(stagedDir, "2_bad.txt")
	if err := os.WriteFile(removable, []byte("unsupported"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keepable, []byte("unsupported"), 0o600); err != nil {
		t.Fatal(err)
	}

	var errCount int
	summary := FilesStreaming(
		context.Background(),
		config.Config{SharedDataDir: sharedDir, IngestWorkers: 1},
		nil,
		Batch{ResultID: 1, TaskID: "test_cleanup", Source: "api"},
		[]string{"rode"},
		false,
		[]StagedInput{
			{Index: 1, Path: removable, Filename: "bad.txt", SizeBytes: 11, RemoveAfterIngest: true},
			{Index: 2, Path: keepable, Filename: "bad.txt", SizeBytes: 11, RemoveAfterIngest: false},
		},
		func(StagedInput, error) { errCount++ },
	)

	if summary.ValidFiles != 0 || summary.Pages != 0 || summary.Incomplete || len(summary.Failed) != 2 || errCount != 2 {
		t.Fatalf("got %+v errs=%d", summary, errCount)
	}
	if _, err := os.Stat(removable); !os.IsNotExist(err) {
		t.Fatalf("expected removable staged input to be deleted, stat err=%v", err)
	}
	if _, err := os.Stat(keepable); err != nil {
		t.Fatalf("expected keepable input to remain, stat err=%v", err)
	}
}

func TestRemoveUnpublished(t *testing.T) {
	dir := t.TempDir()
	names := []string{"1_a_page_1.jpg", "1_a_page_2.jpg", "__m_1_a_page_3_4_00001.jpg", "11_a_page_1.jpg"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	removeUnpublished(dir, "1_a_page", map[string]bool{filepath.Join(dir, names[0]): true})

	for i, wantKept := range []bool{true, false, false, true} {
		_, err := os.Stat(filepath.Join(dir, names[i]))
		if (err == nil) != wantKept {
			t.Errorf("%s: conservado=%v, esperado %v", names[i], err == nil, wantKept)
		}
	}
}

func TestDuplicateDocDirSeparatesSameName(t *testing.T) {
	first := duplicateDocDir("/shared-data/task", 7, "factura.pdf")
	second := duplicateDocDir("/shared-data/task", 8, "factura.pdf")

	if first == second {
		t.Fatalf("dos archivos comparten carpeta: %s", first)
	}
	// El servicio duplicate toma el nombre de la última carpeta y el id de la anterior.
	if filepath.Base(first) != "factura.pdf" || filepath.Base(filepath.Dir(first)) != "7" {
		t.Fatalf("estructura inesperada: %s", first)
	}
}
