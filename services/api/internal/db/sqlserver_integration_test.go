package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestSQLServerPersistence(t *testing.T) {
	dsn := os.Getenv("DESD_TEST_SQLSERVER_URI")
	if dsn == "" {
		t.Skip("DESD_TEST_SQLSERVER_URI is required for the SQL Server integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	store, err := NewSQLServer(ctx, dsn)
	check(err)
	defer store.Close()

	now := time.Now()
	suffix := fmt.Sprint(now.UnixNano())
	user, err := store.CreateUser(ctx, "integration-"+suffix, "integration-password", RoleUser, true)
	check(err)
	defer store.DeleteUser(ctx, user.ID)

	ipText := fmt.Sprintf("2001:db8::%x:%x:%x:%x", uint16(now.UnixNano()>>48), uint16(now.UnixNano()>>32), uint16(now.UnixNano()>>16), uint16(now.UnixNano()))
	ip, err := store.CreateAllowedIP(ctx, ipText, false)
	check(err)
	defer store.DeleteAllowedIP(ctx, ip.ID)
	if ip.IsActive {
		t.Fatal("created IP unexpectedly active")
	}
	enabled := true
	ip, err = store.UpdateAllowedIP(ctx, ip.ID, nil, &enabled)
	check(err)
	if !ip.IsActive {
		t.Fatal("updated IP is inactive")
	}
	allowed, err := store.IsIPAllowed(ctx, ipText)
	check(err)
	if !allowed {
		t.Fatal("active IP was not allowed")
	}

	taskID := "integration-" + suffix
	resultID, err := store.CreateTask(ctx, taskID, user.ID, 0, 1, "cude")
	check(err)
	defer store.DeleteTask(ctx, taskID)
	_, err = store.InsertResultFile(ctx, resultID, taskID, ResultFile{Filename: "Álbum.pdf", Pages: 2, SizeBytes: 2048})
	check(err)
	check(store.UpdateResultFilesDir(ctx, taskID, "/documentos/"))

	// Seed the result items a Python worker will write once it supports SQL Server.
	items := []string{
		`{"nombre_archivo":"Álbum.pdf","pagina":1,"nombre_clase":"rotado","confianza":"95.2%"}`,
		`{"nombre_archivo":"Álbum.pdf","pagina":2,"nombre_clase":"rotado","confianza":"79%","extra":"sí"}`,
	}
	for _, item := range items {
		_, err = store.pool.ExecContext(ctx, `
			INSERT INTO dbo.result_item (result_id, empresa_id, task_id, data)
			VALUES (@p1, (SELECT empresa_id FROM dbo.result WHERE id = @p1), @p2, @p3)
		`, resultID, taskID, item)
		check(err)
	}
	_, err = store.pool.ExecContext(ctx, `UPDATE dbo.result_status SET total_items_processed = 2 WHERE result_id = @p1`, resultID)
	check(err)
	status, err := store.FinalizeIngestion(ctx, resultID, 1, 2)
	check(err)
	if status != "COMPLETED" {
		t.Fatalf("status = %q, want COMPLETED", status)
	}

	reopened, err := NewSQLServer(ctx, dsn)
	check(err)
	defer reopened.Close()
	task, err := reopened.GetTaskByCollectionID(ctx, taskID)
	check(err)
	if task == nil || task.Username != user.Username || task.Status == nil || task.Status.TotalItemsProcessed != 2 {
		t.Fatalf("reopening database did not preserve task and status: %+v", task)
	}

	first, err := reopened.FirstResultItem(ctx, taskID)
	check(err)
	var expected, actual map[string]any
	check(json.Unmarshal([]byte(items[0]), &expected))
	expected["file_path"] = "/documentos/Álbum.pdf"
	check(json.Unmarshal(first, &actual))
	if !reflect.DeepEqual(actual, expected) {
		t.Fatalf("first result = %v, want %v", actual, expected)
	}
	files, err := reopened.ListResultFileMetadata(ctx, resultID)
	check(err)
	if len(files) != 1 || files[0].FilePath != "/documentos/Álbum.pdf" {
		t.Fatalf("unexpected file metadata: %+v", files)
	}
	keys, err := reopened.ResultItemKeys(ctx, taskID)
	check(err)
	slices.Sort(keys)
	if want := []string{"confianza", "extra", "nombre_archivo", "nombre_clase", "pagina"}; !slices.Equal(keys, want) {
		t.Fatalf("result keys = %v, want %v", keys, want)
	}
	stop := errors.New("stop reading")
	calls := 0
	err = reopened.ForEachResultItem(ctx, taskID, func([]byte) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("stopping result iteration returned %v after %d calls", err, calls)
	}

	start := time.Now().Add(-time.Minute)
	end := time.Now().Add(time.Minute)
	report, err := reopened.ListFileReportRows(ctx, []int{user.ID, user.ID + 1}, "completed", &start, &end)
	check(err)
	if len(report) != 1 || report[0].TaskID != taskID || report[0].FilePath != "/documentos/Álbum.pdf" ||
		report[0].AlertsCount != 1 || report[0].Pages != 2 || report[0].SizeBytes != 2048 {
		t.Fatalf("unexpected report for registered file: %+v", report)
	}

	_, err = store.pool.ExecContext(ctx, `DELETE FROM dbo.result_file WHERE result_id = @p1`, resultID)
	check(err)
	report, err = reopened.ListFileReportRows(ctx, []int{user.ID}, "", nil, nil)
	check(err)
	if len(report) != 1 || report[0].Filename != "álbum.pdf" || report[0].AlertsCount != 1 || report[0].Pages != 2 {
		t.Fatalf("unexpected fallback report for historical task: %+v", report)
	}

	check(reopened.DeleteTask(ctx, taskID))
	listed, err := reopened.ListTasks(ctx, []int{user.ID}, "", "", "")
	check(err)
	report, err = reopened.ListFileReportRows(ctx, []int{user.ID}, "", nil, nil)
	check(err)
	if len(listed) != 0 || len(report) != 0 {
		t.Fatalf("deleted task still visible: %+v %+v", listed, report)
	}
	_, err = store.pool.ExecContext(ctx, `
		DELETE FROM dbo.result_status WHERE result_id = @p1;
		DELETE FROM dbo.result WHERE id = @p1;`, resultID)
	check(err)
}
