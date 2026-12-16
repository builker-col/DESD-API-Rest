package janitor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSweep(t *testing.T) {
	dir := t.TempDir()
	states := map[string]string{"done": "COMPLETED", "failed": "FAILED", "running": "RUNNING", "pending": "PENDING", "gone": ""}
	names := []string{"__upload_1", "__zip_1", "dberror"}
	for name := range states {
		names = append(names, name)
	}
	for _, name := range names {
		if err := os.Mkdir(filepath.Join(dir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	status := func(_ context.Context, id string) (string, error) {
		if id == "dberror" {
			return "", errors.New("sin conexión")
		}
		return states[id], nil
	}
	exists := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}

	Sweep(context.Background(), dir, status, time.Now())
	if !exists("done") {
		t.Fatal("no debe borrar nada reciente")
	}

	Sweep(context.Background(), dir, status, time.Now().Add(48*time.Hour))
	for _, name := range []string{"__upload_1", "__zip_1", "done", "failed", "gone"} {
		if exists(name) {
			t.Errorf("%s debía borrarse", name)
		}
	}
	for _, name := range []string{"running", "pending", "dberror"} {
		if !exists(name) {
			t.Errorf("%s debía conservarse", name)
		}
	}
}
