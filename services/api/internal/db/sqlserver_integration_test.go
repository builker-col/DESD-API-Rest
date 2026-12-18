package db

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	resultID, err := store.CreateTask(ctx, taskID, user.ID, 0, 1, "rode")
	check(err)
	defer store.DeleteTask(ctx, taskID)
	check(store.SetTaskSampling(ctx, resultID, 25, 7, 8))
	fileTotal, sampled := 8, "2;5"
	fileID, err := store.InsertResultFile(ctx, resultID, taskID, ResultFile{
		Filename:  "Álbum.pdf",
		FilePath:  "C:/DIGPYSSKPGN01/PGNDDHH/I2318/Álbum.pdf",
		Pages:     2,
		SizeBytes: 2048,
		// Muestra de 2 de las 8 páginas del archivo.
		TotalPages:   &fileTotal,
		SampledPages: &sampled,
	})
	check(err)
	// Fijar las páginas procesadas no cambia el total de un lote por muestra.
	check(store.SetResultFilePages(ctx, fileID, 2))
	check(store.UpdateResultFilesDir(ctx, taskID, "/documentos/"))

	// Seed result_page rows as written by the Python worker.
	_, err = store.pool.ExecContext(ctx, `
		INSERT INTO dbo.result_page (result_file_id, pagina, es_rotado, conf_rotacion, tiempo_inferencia)
		VALUES (@p1, 1, 1, 95.20, 0.2500), (@p1, 2, 1, 79.00, 0.2000)
	`, fileID)
	check(err)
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
	if st := task.Status; st.SamplePercent == nil || *st.SamplePercent != 25 || st.TotalPages == nil || *st.TotalPages != 8 {
		t.Fatalf("sampling not preserved: %+v", st)
	}

	kind, err := reopened.DetectExportKind(ctx, taskID)
	check(err)
	if kind != ExportKindWorker {
		t.Fatalf("export kind = %q, want %q", kind, ExportKindWorker)
	}

	var pages []ResultPageExport
	check(reopened.ForEachResultPage(ctx, taskID, func(p ResultPageExport) error {
		pages = append(pages, p)
		return nil
	}))
	if len(pages) != 2 || pages[0].Pagina != 1 || !pages[0].EsRotado || pages[0].ConfRotacion == nil || *pages[0].ConfRotacion != 95.2 {
		t.Fatalf("unexpected exported pages: %+v", pages)
	}

	files, err := reopened.ListResultFileMetadata(ctx, resultID)
	check(err)
	if len(files) != 1 || files[0].FilePath != "/documentos/Álbum.pdf" || files[0].Carpeta == nil || *files[0].Carpeta != "I2318" {
		t.Fatalf("unexpected file metadata: %+v", files)
	}
	if f := files[0]; f.TotalPages == nil || *f.TotalPages != 8 || f.SampledPages == nil || *f.SampledPages != "2;5" {
		t.Fatalf("unexpected sampled pages: %+v", f)
	}

	stop := errors.New("stop reading")
	calls := 0
	err = reopened.ForEachResultPage(ctx, taskID, func(ResultPageExport) error {
		calls++
		return stop
	})
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatalf("stopping page iteration returned %v after %d calls", err, calls)
	}

	start := time.Now().Add(-time.Minute)
	end := time.Now().Add(time.Minute)
	report, err := reopened.ListFileReportRows(ctx, []int{user.ID, user.ID + 1}, "completed", &start, &end)
	check(err)
	if len(report) != 1 || report[0].TaskID != taskID || report[0].FilePath != "/documentos/Álbum.pdf" ||
		report[0].AlertsCount != 1 || report[0].Pages != 2 || report[0].SizeBytes != 2048 {
		t.Fatalf("unexpected report for registered file: %+v", report)
	}
	if r := report[0]; r.SamplePercent == nil || *r.SamplePercent != 25 || r.TotalPages == nil || *r.TotalPages != 8 {
		t.Fatalf("unexpected sampling in report: %+v", r)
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
