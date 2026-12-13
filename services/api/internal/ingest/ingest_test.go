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
	validFiles, totalPages := FilesStreaming(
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

	if validFiles != 0 || totalPages != 0 || errCount != 2 {
		t.Fatalf("got valid=%d pages=%d errs=%d", validFiles, totalPages, errCount)
	}
	if _, err := os.Stat(removable); !os.IsNotExist(err) {
		t.Fatalf("expected removable staged input to be deleted, stat err=%v", err)
	}
	if _, err := os.Stat(keepable); err != nil {
		t.Fatalf("expected keepable input to remain, stat err=%v", err)
	}
}
